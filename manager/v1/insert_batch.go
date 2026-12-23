package v1

import (
	"context"
	"errors"
	"reflect"
	"sort"
	"strings"
	"time"

	db "tounilab.com/vessel/db/v1"
	"tounilab.com/vessel/internal/pkg/scope"
	"tounilab.com/vessel/internal/pkg/sqldialect"
	"tounilab.com/vessel/pkg/query/condition"
	"tounilab.com/vessel/pkg/query/options"
)

type insertBatch struct {
	table     string
	columns   string
	opts      *options.QueryOptions
	requests  []*Query
	rows      []map[string]any
	startedAt time.Time
}

// batchable reports whether a write can share one INSERT with those of other
// callers. One that reads the table it writes cannot: it would not see their
// rows, and MySQL refuses the statement for all of them.
func batchable(q *Query) bool {
	if q.Request != ReqInsert || (q.Data.Opts != nil && q.Data.Opts.Select != nil) {
		return false
	}
	reads := false
	// Any dialect finds the queries. A value this one cannot render goes alone.
	dialect := condition.WithScope(sqldialect.PostgresDialect{}, func(s *scope.Scope) {
		s.Target, s.TargetRead = q.Data.Table, func(bool) { reads = true }
		s.Raw = func(sql string) { reads = reads || strings.Contains(strings.ToUpper(sql), "SELECT") }
	})
	for _, value := range q.Data.Data {
		if expr, ok := value.(condition.Expression); ok {
			if _, _, err := expr.ToSQL(dialect, 1); err != nil {
				return false
			}
		}
	}
	return !reads
}

func (b *insertBatch) len() int {
	if b == nil {
		return 0
	}
	return len(b.requests)
}

func (b *insertBatch) empty() bool {
	return b == nil || len(b.requests) == 0
}

func (b *insertBatch) compatible(q *Query) bool {
	if b.empty() {
		return true
	}
	if q == nil || q.Data == nil {
		return false
	}
	return b.table == q.Data.Table &&
		b.columns == insertColumnsKey(q.Data.Data) &&
		reflect.DeepEqual(b.opts, q.Data.Opts)
}

func (b *insertBatch) add(q *Query) {
	if b.empty() {
		b.table = q.Data.Table
		b.columns = insertColumnsKey(q.Data.Data)
		b.opts = q.Data.Opts
		b.startedAt = time.Now()
	}
	b.requests = append(b.requests, q)
	b.rows = append(b.rows, q.Data.Data)
}

func (b *insertBatch) reset() {
	b.table = ""
	b.columns = ""
	b.opts = nil
	b.requests = nil
	b.rows = nil
	b.startedAt = time.Time{}
}

func (b *insertBatch) flush(ctx context.Context, de *DBEntry) {
	if b.empty() {
		return
	}

	result, err := de.db.Inserts(ctx, b.table, b.rows, b.opts)
	responses := b.responses(result, err)
	// A refused statement never ran, so each insert can still run on its own: it
	// may fit where all of them do not, and only the one at fault is refused.
	if len(b.requests) > 1 && errors.Is(err, condition.ErrUnsupportedFeature) {
		for i, row := range b.rows {
			result, err := de.db.Inserts(ctx, b.table, []map[string]any{row}, b.opts)
			responses[i] = &QueryResponse{ExecData: result, Error: err}
		}
	}
	for i, q := range b.requests {
		de.sendResponseWithTimeout(ctx, q, responses[i])
	}
	b.reset()
}

func (b *insertBatch) responses(result *db.ExecResult, err error) []*QueryResponse {
	responses := make([]*QueryResponse, len(b.requests))
	if err != nil {
		for i := range responses {
			responses[i] = &QueryResponse{Error: err}
		}
		return responses
	}

	rowsAffected := int64(0)
	if result != nil {
		rowsAffected = result.RowsAffected
	}
	for i := range responses {
		responseRowsAffected := rowsAffected
		if rowsAffected == int64(len(b.requests)) {
			responseRowsAffected = 1
		}
		responses[i] = &QueryResponse{
			ExecData: &db.ExecResult{RowsAffected: responseRowsAffected},
		}
	}
	return responses
}

func insertColumnsKey(data map[string]any) string {
	columns := make([]string, 0, len(data))
	for column := range data {
		columns = append(columns, column)
	}
	sort.Strings(columns)
	return strings.Join(columns, "\x00")
}
