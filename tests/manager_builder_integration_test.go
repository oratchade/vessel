//go:build integration

//nolint:testpackage
package tests

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
	"tounilab.com/vessel/pkg/query/condition"
)

// The builders run on a manager as they do on one database, mutations that
// return rows included.
func TestIntegration_ManagerRunsTheBuilders(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration tests in short mode")
	}
	type account struct {
		ID      int `db:"id"`
		Balance int `db:"balance"`
	}
	for _, testDB := range getFilteredDatabases() {
		t.Run(testDB.name, func(t *testing.T) {
			dm, raw := startIntegrationManager(t, testDB)
			ctx := context.Background()
			fdb, direct := v1.NewFluentDB(dm), v1.NewFluentDB(raw)
			first := condition.NewExpr().Column("id").Op("=").Value(1)
			returns := testDB.name != "MySQL" && testDB.name != "SQLite"

			insert := func(f *v1.FluentDB) *v1.InsertBuilder {
				return f.Insert().Into(managerTxTable).Values(map[string]any{"id": 1, "balance": 10}).Returning("id", "balance")
			}
			rows, err := insert(fdb).ExecReturning(ctx)
			if returns {
				require.NoError(t, err)
				got, err := v1.ScanRowsTo[account](ctx, rows)
				require.NoError(t, err)
				assert.Equal(t, []account{{1, 10}}, got)
			} else {
				require.ErrorIs(t, err, condition.ErrUnsupportedFeature)
				_, err = fdb.Insert().Into(managerTxTable).Values(map[string]any{"id": 1, "balance": 10}).Exec(ctx)
				require.NoError(t, err)
			}

			update := func(f *v1.FluentDB) *v1.UpdateBuilder {
				return f.Update(managerTxTable).Set("balance", 20).Where(first)
			}
			if returns {
				rows, err := update(fdb).Returning("balance").ExecReturning(ctx)
				require.NoError(t, err)
				got, err := v1.ScanRowsTo[account](ctx, rows)
				require.NoError(t, err)
				assert.Equal(t, []account{{Balance: 20}}, got)
			}

			for name, statement := range map[string]func(f *v1.FluentDB) (string, []any, error){
				"select": func(f *v1.FluentDB) (string, []any, error) {
					return f.Select(managerTxTable, "id").Where(first).SelectQuery()
				},
				"update": func(f *v1.FluentDB) (string, []any, error) { return update(f).UpdateQuery() },
				"delete": func(f *v1.FluentDB) (string, []any, error) {
					return f.Delete().From(managerTxTable).Where(first).DeleteQuery()
				},
				"insert": func(f *v1.FluentDB) (string, []any, error) {
					return f.Insert().Into(managerTxTable).Set("id", 2).InsertQuery()
				},
				"inserts": func(f *v1.FluentDB) (string, []any, error) {
					return f.Insert().Into(managerTxTable).ValuesBulk([]map[string]any{{"id": 2}, {"id": 3}}).InsertsQuery()
				},
				"upsert": func(f *v1.FluentDB) (string, []any, error) {
					return f.Insert().Into(managerTxTable).Set("id", 2).OnConflict("id").DoNothing().UpsertQuery()
				},
				"upserts": func(f *v1.FluentDB) (string, []any, error) {
					return f.Insert().Into(managerTxTable).ValuesBulk([]map[string]any{{"id": 2}, {"id": 3}}).
						OnConflict("id").DoNothing().UpsertsQuery()
				},
			} {
				wantSQL, wantArgs, wantErr := statement(direct)
				sql, args, err := statement(fdb)
				assert.Equal(t, wantSQL, sql, name)
				assert.Equal(t, wantArgs, args, name)
				assert.Equal(t, wantErr == nil, err == nil, name)
			}
		})
	}
}
