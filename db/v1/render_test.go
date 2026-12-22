//go:build test

package v1_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
	"tounilab.com/vessel/internal/pkg/builder"
	"tounilab.com/vessel/internal/pkg/sqldialect"
	cdt "tounilab.com/vessel/pkg/query/condition"
	"tounilab.com/vessel/pkg/query/options"
)

// sqlOnly renders statements for one database without connecting to it.
type sqlOnly struct {
	v1.DBActions

	builder builder.QueryBuilder
}

func (s sqlOnly) GetQuery(
	table string, columns []cdt.Expression, joins []cdt.Join, cond cdt.Condition, opts *options.QueryOptions,
) (string, []any, error) {
	return s.builder.Select(table, columns, joins, opts, cond)
}

func (s sqlOnly) InsertQuery(
	table string, data map[string]any, opts *options.QueryOptions,
) (string, []any, error) {
	return s.builder.Insert(table, data, opts)
}

func (s sqlOnly) InsertsQuery(
	table string, data []map[string]any, opts *options.QueryOptions,
) (string, []any, error) {
	return s.builder.Inserts(table, data, opts)
}

func (s sqlOnly) UpsertQuery(
	table string, data map[string]any, up *options.UpsertOptions, opts *options.QueryOptions,
) (string, []any, error) {
	return s.builder.Upsert(table, data, up, opts)
}

func (s sqlOnly) UpsertsQuery(
	table string, data []map[string]any, up *options.UpsertOptions, opts *options.QueryOptions,
) (string, []any, error) {
	return s.builder.Upserts(table, data, up, opts)
}

func (s sqlOnly) UpdateQuery(
	table string, data map[string]any, joins []cdt.Join, cond cdt.Condition, opts *options.QueryOptions,
) (string, []any, error) {
	return s.builder.Update(table, data, joins, cond, opts)
}

func (s sqlOnly) DeleteQuery(
	table string, joins []cdt.Join, cond cdt.Condition, opts *options.QueryOptions,
) (string, []any, error) {
	return s.builder.Delete(table, joins, cond, opts)
}

func rendererFor(database string) *v1.FluentDB {
	return v1.NewFluentDB(sqlOnly{builder: rendererBuilder(database)})
}

func rendererBuilder(database string) builder.QueryBuilder {
	dialects := map[string]cdt.SQLDialect{
		"postgres": sqldialect.PostgresDialect{},
		"mysql":    sqldialect.MySQLDialect{},
		"sqlite":   sqldialect.SQLiteDialect{},
		"mssql":    sqldialect.MSSQLDialect{},
	}
	return builder.NewPostgresQueryBuilder(dialects[database])
}

type querier interface {
	Query() (string, []any, error)
}

// rendering is the SQL one database gets; empty means the statement is
// refused with ErrUnsupportedFeature.
type rendering struct {
	postgres, mysql, sqlite, mssql string
}

// expectSQL checks what build renders for each database, with the same
// arguments in the same order everywhere.
func expectSQL(
	t *testing.T, want rendering, args []any, build func(db *v1.FluentDB) querier,
) {
	t.Helper()
	for database, sql := range map[string]string{
		"postgres": want.postgres, "mysql": want.mysql, "sqlite": want.sqlite, "mssql": want.mssql,
	} {
		got, gotArgs, err := build(rendererFor(database)).Query()
		if sql == "" {
			require.ErrorIs(t, err, cdt.ErrUnsupportedFeature, database)
			continue
		}
		require.NoError(t, err, database)
		assert.Equal(t, sql, got, database)
		if len(args) == 0 {
			assert.Empty(t, gotArgs, database)
		} else {
			assert.Equal(t, args, gotArgs, database)
		}
	}
}
