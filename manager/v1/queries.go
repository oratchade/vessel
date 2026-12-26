package v1

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"

	db "tounilab.com/vessel/db/v1"
	"tounilab.com/vessel/pkg/query/condition"
	"tounilab.com/vessel/pkg/query/options"
)

// A DBManager runs the builders: db.NewFluentDB(dm).
var (
	_ db.DBActions         = (*DBManager)(nil)
	_ db.ReturningExecutor = (*DBManager)(nil)
)

// statement builds a statement for the entries that would run it, or for
// fallback's when there are none. It refuses databases of different kinds: a
// statement is built before the entry that runs it is chosen.
func statement(
	operation string, entries, fallback map[string]*DBEntry, build func(db.DB) (string, []any, error),
) (string, []any, error) {
	if len(entries) == 0 {
		entries = fallback
	}
	var first db.DB
	for _, entry := range entries {
		if first == nil {
			first = entry.db
		}
		if reflect.TypeOf(entry.db) != reflect.TypeOf(first) {
			return "", nil, fmt.Errorf("%s: %w", operation, errSeveralKinds)
		}
	}
	if first == nil {
		return "", nil, fmt.Errorf("%s: no database entries available", operation)
	}
	query, args, err := build(first)
	if err != nil {
		return "", nil, fmt.Errorf("%s: %w", operation, err)
	}
	return query, args, nil
}

var errSeveralKinds = errors.New("the manager's databases are of several kinds, which need different statements")

// GetQuery returns the statement Get runs, and its arguments.
func (dm *DBManager) GetQuery(
	table string, columns []condition.Expression, joins []condition.Join,
	conditions condition.Condition, opts *options.QueryOptions,
) (string, []any, error) {
	return statement("GetQuery", dm.readOnlyEntries, dm.readWriteEntries, func(d db.DB) (string, []any, error) {
		return d.GetQuery(table, columns, joins, conditions, opts)
	})
}

// GetByIDQuery returns the statement GetByID runs, and its arguments.
func (dm *DBManager) GetByIDQuery(
	table string, id any, joins []condition.Join, opts *options.QueryOptions,
) (string, []any, error) {
	return statement("GetByIDQuery", dm.readOnlyEntries, dm.readWriteEntries, func(d db.DB) (string, []any, error) {
		return d.GetByIDQuery(table, id, joins, opts)
	})
}

// InsertQuery returns the statement Insert runs, and its arguments.
func (dm *DBManager) InsertQuery(
	table string, data map[string]any, opts *options.QueryOptions,
) (string, []any, error) {
	return statement("InsertQuery", dm.readWriteEntries, nil, func(d db.DB) (string, []any, error) {
		return d.InsertQuery(table, data, opts)
	})
}

// InsertsQuery returns the statement Inserts runs, and its arguments.
func (dm *DBManager) InsertsQuery(
	table string, data []map[string]any, opts *options.QueryOptions,
) (string, []any, error) {
	return statement("InsertsQuery", dm.readWriteEntries, nil, func(d db.DB) (string, []any, error) {
		return d.InsertsQuery(table, data, opts)
	})
}

// UpdateQuery returns the statement Update runs, and its arguments.
func (dm *DBManager) UpdateQuery(
	table string, data map[string]any, joins []condition.Join,
	conditions condition.Condition, opts *options.QueryOptions,
) (string, []any, error) {
	return statement("UpdateQuery", dm.readWriteEntries, nil, func(d db.DB) (string, []any, error) {
		return d.UpdateQuery(table, data, joins, conditions, opts)
	})
}

// DeleteQuery returns the statement Delete runs, and its arguments.
func (dm *DBManager) DeleteQuery(
	table string, joins []condition.Join, conditions condition.Condition, opts *options.QueryOptions,
) (string, []any, error) {
	return statement("DeleteQuery", dm.readWriteEntries, nil, func(d db.DB) (string, []any, error) {
		return d.DeleteQuery(table, joins, conditions, opts)
	})
}

// UpsertQuery returns the statement Upsert runs, and its arguments.
func (dm *DBManager) UpsertQuery(
	table string, data map[string]any, upsert *options.UpsertOptions, opts *options.QueryOptions,
) (string, []any, error) {
	return statement("UpsertQuery", dm.readWriteEntries, nil, func(d db.DB) (string, []any, error) {
		return d.UpsertQuery(table, data, upsert, opts)
	})
}

// UpsertsQuery returns the statement Upserts runs, and its arguments.
func (dm *DBManager) UpsertsQuery(
	table string, data []map[string]any, upsert *options.UpsertOptions, opts *options.QueryOptions,
) (string, []any, error) {
	return statement("UpsertsQuery", dm.readWriteEntries, nil, func(d db.DB) (string, []any, error) {
		return d.UpsertsQuery(table, data, upsert, opts)
	})
}

// QueryRawFor is QueryRaw with the statement by holds for the manager's databases.
// Without one it returns an error wrapping dberror.ErrUnsupportedDialect, and sends
// nothing.
func (dm *DBManager) QueryRawFor(ctx context.Context, by db.RawBy, args ...any) (*db.RowsAdapter, error) {
	// A read can go to any entry, so all of them must share the statement.
	all := map[string]*DBEntry{}
	maps.Copy(all, dm.readWriteEntries)
	maps.Copy(all, dm.readOnlyEntries)
	query, err := rawFor("QueryRawFor", all, by)
	if err != nil {
		return nil, err
	}
	return dm.QueryRaw(ctx, query, args...)
}

// ExecFor is Exec with the statement by holds for the manager's read-write
// databases. Without one it returns an error wrapping
// dberror.ErrUnsupportedDialect, and sends nothing.
func (dm *DBManager) ExecFor(ctx context.Context, by db.RawBy, args ...any) (*db.ExecResult, error) {
	query, err := rawFor("ExecFor", dm.readWriteEntries, by)
	if err != nil {
		return nil, err
	}
	return dm.Exec(ctx, query, args...)
}

func rawFor(operation string, entries map[string]*DBEntry, by db.RawBy) (string, error) {
	var dialect string
	for _, entry := range entries {
		current := entry.db.Dialect()
		if dialect != "" && current != dialect {
			return "", fmt.Errorf("%s: %w", operation, errSeveralKinds)
		}
		dialect = current
	}
	if len(entries) == 0 {
		return "", fmt.Errorf("%s: no database entries available", operation)
	}
	query, err := by.For(dialect)
	if err != nil {
		return "", fmt.Errorf("%s: %w", operation, err)
	}
	return query, nil
}

// Explain returns the plan of query on the database a read would go to.
func (dm *DBManager) Explain(ctx context.Context, query string, args ...any) (*db.RowsAdapter, error) {
	if err := dm.ensureRunning(); err != nil {
		return nil, fmt.Errorf("Explain: %w", err)
	}
	entry := dm.readEntry(ctx)
	if entry == nil {
		return nil, fmt.Errorf("Explain: no database entries available")
	}
	rows, err := entry.db.Explain(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("Explain: %w", err)
	}
	return rows, nil
}
