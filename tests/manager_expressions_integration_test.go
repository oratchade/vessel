//go:build integration

//nolint:testpackage
package tests

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
	manager "tounilab.com/vessel/manager/v1"
	"tounilab.com/vessel/manager/v1/config"
	cdt "tounilab.com/vessel/pkg/query/condition"
	"tounilab.com/vessel/pkg/query/options"
)

const managerExprTable = "manager_expressions"

// startExpressionManager starts a manager on a table of three rows.
func startExpressionManager(
	t *testing.T, testDB TestDB, configure ...func(*config.ConfigEntry),
) (*manager.DBManager, v1.DB) {
	t.Helper()
	dm, raw := startIntegrationManager(t, testDB, configure...)
	ctx := context.Background()
	columns := map[string]string{
		"postgres":  "id INTEGER PRIMARY KEY, name VARCHAR(100), n INTEGER, doc JSONB, at TIMESTAMPTZ",
		"mysql":     "id INTEGER PRIMARY KEY, name VARCHAR(100), n INTEGER, doc JSON, at DATETIME(6)",
		"sqlite":    "id INTEGER PRIMARY KEY, name VARCHAR(100), n INTEGER, doc TEXT, at DATETIME",
		"sqlserver": "id INTEGER PRIMARY KEY, name NVARCHAR(100), n INTEGER, doc NVARCHAR(MAX), at DATETIME2",
	}[testDB.driver]
	_, _ = raw.Exec(ctx, "DROP TABLE IF EXISTS "+managerExprTable)
	_, err := raw.Exec(ctx, "CREATE TABLE "+managerExprTable+" ("+columns+")")
	require.NoError(t, err)
	_, err = raw.Inserts(ctx, managerExprTable, []map[string]any{
		{"id": 1, "name": "Été", "n": 1}, {"id": 2, "name": "hiver", "n": 2}, {"id": 3, "name": "ÉTÉ", "n": nil},
	}, nil)
	require.NoError(t, err)
	return dm, raw
}

// cells returns one string per row, its columns joined by "|".
func cells(t *testing.T, rows []map[string]any, err error, columns ...string) []string {
	t.Helper()
	require.NoError(t, err)
	out := make([]string, len(rows))
	for i, row := range rows {
		values := make([]string, len(columns))
		for j, column := range columns {
			if b, isBytes := row[column].([]byte); isBytes {
				row[column] = string(b)
			}
			values[j] = fmt.Sprint(row[column])
		}
		out[i] = strings.Join(values, "|")
	}
	return out
}

func received(t *testing.T, ch <-chan *manager.QueryResponse, err error) *manager.QueryResponse {
	t.Helper()
	require.NoError(t, err)
	select {
	case resp := <-ch:
		require.NoError(t, resp.Error)
		return resp
	case <-time.After(5 * time.Second):
		t.Fatal("no response from the manager")
		return nil
	}
}

func byID(op string, id int) cdt.Condition { return cdt.Compare(cdt.Col("id"), op, id) }

func orderedBy(exprs ...cdt.Expression) *options.QueryOptions {
	opts := &options.QueryOptions{}
	for _, expr := range exprs {
		opts.OrderBy = append(opts.OrderBy, options.OrderBy{Expr: expr})
	}
	return opts
}

// The manager renders and runs expressions as a v1.DB does.
func TestIntegration_ManagerReadsExpressions(t *testing.T) {
	for _, testDB := range getFilteredDatabases() {
		t.Run(testDB.name, func(t *testing.T) {
			dm, raw := startExpressionManager(t, testDB)
			ctx := context.Background()
			lower := cdt.As(cdt.Lower(cdt.Col("name")), "season")
			isSummer := cdt.Compare(cdt.Lower(cdt.Col("name")), "=", "été")

			// Folding É needs the functions vessel registers on SQLite.
			rows, err := dm.Get(ctx, managerExprTable, []cdt.Expression{cdt.Col("id"), lower}, nil, isSummer,
				orderedBy(cdt.Col("id")))
			assert.Equal(t, []string{"1|été", "3|été"}, cells(t, rows, err, "id", "season"))

			adapter, err := dm.GetRaw(ctx, managerExprTable, []cdt.Expression{cdt.Col("id"), lower}, nil, nil,
				orderedBy(cdt.Flag(isSummer), cdt.Col("id")))
			require.NoError(t, err)
			type season struct {
				ID     int    `db:"id"`
				Season string `db:"season"`
			}
			seasons, err := v1.ScanRowsTo[season](ctx, adapter)
			require.NoError(t, err)
			assert.Equal(t, []season{{2, "hiver"}, {1, "été"}, {3, "été"}}, seasons)

			level := cdt.Case().When(cdt.Compare(cdt.Col("n"), ">", 1), "high").Else("low")
			total := cdt.Count(cdt.Col("*"))
			grouping := orderedBy(total)
			grouping.GroupBy = []cdt.Expression{level}
			selected := []cdt.Expression{cdt.As(level, "level"), cdt.As(total, "total")}
			rows, err = dm.Get(ctx, managerExprTable, selected, nil, nil, grouping)
			if testDB.driver == "mysql" {
				require.ErrorIs(t, err, cdt.ErrUnsupportedFeature)
				_, err = raw.Get(ctx, managerExprTable, selected, nil, nil, grouping)
				require.ErrorIs(t, err, cdt.ErrUnsupportedFeature)
			} else {
				assert.Equal(t, []string{"high|1", "low|2"}, cells(t, rows, err, "level", "total"))
			}

			best := v1.NewFluentDB(raw).Select(managerExprTable).
				ColumnExpr(cdt.Max(cdt.Col("n")), "").Subquery()
			ch, err := dm.GetAsync(ctx, managerExprTable, cdt.Cols("id"), nil, cdt.Compare(cdt.Col("n"), "=", best), nil)
			assert.Equal(t, []string{"2"}, cells(t, received(t, ch, err).Data, nil, "id"))
		})
	}
}

func TestIntegration_ManagerWritesExpressions(t *testing.T) {
	for _, testDB := range getFilteredDatabases() {
		t.Run(testDB.name, func(t *testing.T) {
			dm, raw := startExpressionManager(t, testDB)
			ctx := context.Background()
			stored := func() []string {
				t.Helper()
				rows, err := raw.Get(ctx, managerExprTable, []cdt.Expression{
					cdt.Col("id"), cdt.Col("n"), cdt.As(cdt.JSONText(cdt.Col("doc"), "a", 0), "a"),
				}, nil, nil, orderedBy(cdt.Col("id")))
				return cells(t, rows, err, "id", "n", "a")
			}
			doc := func(v string) cdt.Expression { return cdt.JSON(map[string]any{"a": []string{v}}) }

			_, err := dm.Update(ctx, managerExprTable, map[string]any{
				"n":   cdt.Case().When(cdt.IsNotNull("n"), cdt.Compare(cdt.Col("n"), "+", 10)).Else(cdt.Coalesce(cdt.Col("n"), 7)),
				"doc": doc("it's"),
			}, nil, cdt.Compare(cdt.Col("id"), "<>", 2), nil)
			require.NoError(t, err)
			ch, err := dm.UpdateAsync(ctx, managerExprTable, map[string]any{"at": cdt.Now()}, nil,
				cdt.Compare(cdt.Col("id"), "=", 1), nil)
			received(t, ch, err)
			_, err = dm.Insert(ctx, managerExprTable, map[string]any{"id": 4, "n": 4, "doc": doc("é")}, nil)
			require.NoError(t, err)
			_, err = dm.Inserts(ctx, managerExprTable, []map[string]any{
				{"id": 5, "n": 5, "doc": doc("x")}, {"id": 6, "n": cdt.Greatest(2, 6), "doc": nil},
			}, nil)
			require.NoError(t, err)
			require.NoError(t, dm.WithTransaction(ctx, managerTxEntry, func(tx v1.Tx) error {
				_, err := tx.Update(ctx, managerExprTable, map[string]any{"n": cdt.Compare(cdt.Col("n"), "*", 2)}, nil,
					cdt.Compare(cdt.Col("id"), "=", 5), nil)
				return err
			}))
			assert.Equal(t, []string{"1|11|it's", "2|2|<nil>", "3|7|it's", "4|4|é", "5|10|x", "6|6|<nil>"}, stored())

			// The database's clock is read in UTC.
			adapter, err := dm.GetRaw(ctx, managerExprTable, cdt.Cols("at"), nil, cdt.Compare(cdt.Col("id"), "=", 1), nil)
			require.NoError(t, err)
			type stamp struct {
				At time.Time `db:"at"`
			}
			stamps, err := v1.ScanRowsTo[stamp](ctx, adapter)
			require.NoError(t, err)
			require.Len(t, stamps, 1)
			assert.WithinDuration(t, time.Now(), stamps[0].At, time.Minute)

			// Longer than MySQL's default for a concatenated group.
			long := strings.Repeat("x", 1000)
			rows, err := dm.Get(ctx, managerExprTable, []cdt.Expression{
				cdt.As(cdt.StringAgg(cdt.Param(long), ","), "names"),
			}, nil, nil, nil)
			require.NoError(t, err)
			assert.Len(t, cells(t, rows, nil, "names")[0], 6*len(long)+5)
		})
	}
}

// batchesOfThree waits a minute for a third insert, so that an answer means the
// batch was full or not used.
func batchesOfThree(entry *config.ConfigEntry) {
	enabled, rows, delay := true, 3, time.Minute
	entry.WriteBatchingEnabled, entry.WriteBatchMaxRows, entry.WriteBatchMaxDelay = &enabled, &rows, &delay
}

// Inserts merged into one statement keep their expressions.
func TestIntegration_ManagerBatchesExpressions(t *testing.T) {
	for _, testDB := range getFilteredDatabases() {
		t.Run(testDB.name, func(t *testing.T) {
			dm, raw := startExpressionManager(t, testDB, batchesOfThree)
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			var pending []<-chan *manager.QueryResponse
			for id := 10; id < 13; id++ {
				ch, err := dm.InsertAsync(ctx, managerExprTable, map[string]any{
					"id": id, "n": cdt.Least(id, 11), "doc": cdt.JSON(map[string]any{"a": id}),
				}, nil)
				require.NoError(t, err)
				pending = append(pending, ch)
			}
			for _, ch := range pending {
				assert.EqualValues(t, 1, received(t, ch, nil).ExecData.RowsAffected)
			}

			rows, err := raw.Get(ctx, managerExprTable, []cdt.Expression{
				cdt.Col("id"), cdt.Col("n"), cdt.As(cdt.JSONText(cdt.Col("doc"), "a"), "a"),
			}, nil, cdt.Compare(cdt.Col("id"), ">", 3), orderedBy(cdt.Col("id")))
			assert.Equal(t, []string{"10|10|10", "11|11|11", "12|11|12"},
				cells(t, rows, err, "id", "n", "a"))
		})
	}
}

// Two inserts that each take their rows from a query are two statements.
func TestIntegration_ManagerInsertsFromAQueryWithBatching(t *testing.T) {
	for _, testDB := range getFilteredDatabases() {
		t.Run(testDB.name, func(t *testing.T) {
			dm, raw := startExpressionManager(t, testDB, batchesOfThree)
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			fdb := v1.NewFluentDB(raw)
			shifted := &options.QueryOptions{Select: &options.InsertSelect{
				Columns: []string{"id", "n"},
				Query: fdb.Select(managerExprTable).ColumnExpr(cdt.Compare(cdt.Max(cdt.Col("id")), "+", 10), "").
					ColumnExpr(cdt.Count(cdt.Col("*")), "").Subquery(),
			}}
			for range 2 {
				_, err := dm.Insert(ctx, managerExprTable, nil, shifted)
				require.NoError(t, err)
			}
			rows, err := raw.Get(ctx, managerExprTable, cdt.Cols("id", "n"), nil, nil, orderedBy(cdt.Col("id")))
			assert.Equal(t, []string{"1|1", "2|2", "3|<nil>", "13|3", "23|4"}, cells(t, rows, err, "id", "n"))
		})
	}
}

// An insert that reads the table it writes runs on its own: in one statement
// with others it would not see their rows, and MySQL would refuse them all.
func TestIntegration_ManagerDoesNotBatchAnInsertThatReadsTheTable(t *testing.T) {
	for _, testDB := range getFilteredDatabases() {
		t.Run(testDB.name, func(t *testing.T) {
			dm, raw := startExpressionManager(t, testDB, batchesOfThree)
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			highest := v1.NewFluentDB(raw).Select(managerExprTable).ColumnExpr(cdt.Max(cdt.Col("n")), "").Subquery()
			next := cdt.Compare(cdt.Coalesce(highest, 0), "+", 1)
			values := []any{50, next, next}
			want := []string{"10|50", "11|51", "12|52"}
			if testDB.name != "MySQL" { // which refuses this raw SQL in any INSERT
				raw := cdt.RawExpr("(SELECT MAX(n) + 1 FROM " + managerExprTable + ")")
				values, want = append(values, raw, raw), append(want, "13|53", "14|54")
			}
			var pending []<-chan *manager.QueryResponse
			for i, n := range values {
				ch, err := dm.InsertAsync(ctx, managerExprTable, map[string]any{"id": 10 + i, "n": n}, nil)
				require.NoError(t, err)
				pending = append(pending, ch)
			}
			for _, ch := range pending {
				assert.EqualValues(t, 1, received(t, ch, nil).ExecData.RowsAffected)
			}
			rows, err := raw.Get(ctx, managerExprTable, cdt.Cols("id", "n"), nil,
				cdt.Compare(cdt.Col("id"), ">", 3), orderedBy(cdt.Col("id")))
			assert.Equal(t, want, cells(t, rows, err, "id", "n"))
		})
	}
}

func TestIntegration_ManagerIsolatesUnsupportedInsert(t *testing.T) {
	for _, testDB := range getFilteredDatabases() {
		if testDB.driver == "postgres" {
			continue // InZone is supported here.
		}
		t.Run(testDB.name, func(t *testing.T) {
			dm, raw := startExpressionManager(t, testDB, batchesOfThree)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			var pending []<-chan *manager.QueryResponse
			for i, at := range []any{cdt.Now(), cdt.Now(), cdt.InZone(cdt.Now(), "Europe/Paris")} {
				ch, err := dm.InsertAsync(ctx, managerExprTable, map[string]any{"id": 10 + i, "at": at}, nil)
				require.NoError(t, err)
				pending = append(pending, ch)
			}
			for _, ch := range pending[:2] {
				received(t, ch, nil)
			}
			select {
			case resp := <-pending[2]:
				require.ErrorIs(t, resp.Error, cdt.ErrUnsupportedFeature)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			rows, err := raw.Get(ctx, managerExprTable, cdt.Cols("id"), nil, byID(">", 3), orderedBy(cdt.Col("id")))
			assert.Equal(t, []string{"10", "11"}, cells(t, rows, err, "id"))
		})
	}
}

// Each insert fits in a statement and the three together do not.
func TestIntegration_ManagerSplitsABatchThatIsTooLarge(t *testing.T) {
	limits := map[string]int{"sqlserver": 2098, "sqlite": 32766, "mysql": 65535, "postgres": 65535}
	for _, testDB := range getFilteredDatabases() {
		t.Run(testDB.name, func(t *testing.T) {
			dm, raw := startExpressionManager(t, testDB, func(entry *config.ConfigEntry) {
				batchesOfThree(entry)
				entry.WriteBatchMaxDelay = new(50 * time.Millisecond) // for what the full statement leaves
			})
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			for _, trailing := range []bool{false, true} {
				size, start := limits[testDB.driver]/3, 10
				if trailing {
					// The list fits, but the last column takes the batch over the limit.
					size, start = size-3, 20
				}
				numbers := make([][]any, size)
				for i := range numbers {
					numbers[i] = []any{i + 1}
				}
				lowest := v1.NewFluentDB(raw).SelectFrom(cdt.ValuesTable([]string{"n"}, numbers), "v").
					ColumnExpr(cdt.Min(cdt.Col("n")), "").Subquery()
				var pending []<-chan *manager.QueryResponse
				for id := start; id < start+3; id++ {
					values := map[string]any{"id": id, "n": lowest}
					if trailing {
						values["name"] = cdt.Coalesce("a", "b", "c")
					}
					ch, err := dm.InsertAsync(ctx, managerExprTable, values, nil)
					require.NoError(t, err)
					pending = append(pending, ch)
				}
				for _, ch := range pending {
					resp := received(t, ch, nil)
					assert.EqualValues(t, 1, resp.ExecData.RowsAffected)
				}
			}
			rows, err := raw.Get(ctx, managerExprTable, cdt.Cols("id", "n"), nil, byID(">", 3), orderedBy(cdt.Col("id")))
			assert.Equal(t, []string{"10|1", "11|1", "12|1", "20|1", "21|1", "22|1"}, cells(t, rows, err, "id", "n"))
		})
	}
}
