//go:build integration

package v1_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
	cdt "tounilab.com/vessel/pkg/query/condition"
)

func TestSelectedParamKeepsItsType(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, _ string) {
		fillTable(t, db, "vessel_params", "id INTEGER PRIMARY KEY", "(1), (2)")
		rows, err := v1.NewFluentDB(db).Select("vessel_params", "id").
			ColumnExpr(cdt.Param(7), "level").ColumnExpr(cdt.Param("tag"), "kind").
			ColumnExpr(cdt.Param(1.5), "ratio").
			Where(cdt.In("id", v1.NewFluentDB(db).Select("vessel_params").ColumnExpr(cdt.Param(2), "").Subquery())).
			Get(context.Background())
		require.NoError(t, err)
		assert.Equal(t, []string{"2|7|tag|1.5"}, flatten(rows, "id", "level", "kind", "ratio"))
	})
}

// A parameter's type is that of the value the driver sends, whether Go holds it
// in a named type, behind a pointer or in a driver.Valuer.
func TestParamTypeSeesThroughGoTypes(t *testing.T) {
	type level int
	seven := 7
	onEveryDatabase(t, func(t *testing.T, db v1.DB, _ string) {
		fillTable(t, db, "vessel_params", "id INTEGER PRIMARY KEY, n INTEGER", "(1, NULL)")
		for name, value := range map[string]any{
			"named": level(7), "pointer": &seven, "valuer": sql.NullInt64{Int64: 7, Valid: true},
		} {
			rows, err := v1.NewFluentDB(db).Select("vessel_params").ColumnExpr(cdt.Param(value), "bare").
				ColumnExpr(cdt.Coalesce(cdt.Param(nil), value), "coalesced").
				ColumnExpr(cdt.Max(cdt.Param(value)), "largest").Get(context.Background())
			require.NoError(t, err, name)
			assert.Equal(t, []string{"7|7|7"}, flatten(rows, "bare", "coalesced", "largest"), name)
		}
	})
}

// sortKey is an Expression whose Go kind is a number.
type sortKey int

func (k sortKey) ToSQL(dialect cdt.SQLDialect, paramBase int) (string, []any, error) {
	return cdt.Col([]string{"id", "n"}[k]).ToSQL(dialect, paramBase)
}

// An Expression is rendered whatever Go type it has.
func TestExpressionOfANumericGoType(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, _ string) {
		fillTable(t, db, "vessel_params", "id INTEGER PRIMARY KEY, n INTEGER", "(1, 70)")
		assert.Equal(t, []string{"70|70|70"}, read(t, v1.NewFluentDB(db).Select("vessel_params").
			ColumnExpr(sortKey(1), "bare").ColumnExpr(cdt.Coalesce(sortKey(1), 0), "coalesced").
			ColumnExpr(cdt.Case().When(cdt.Compare(cdt.Col("id"), "=", 1), sortKey(1)).Else(0), "cased"),
			"bare", "coalesced", "cased"))
	})
}

// ownDay is a date of the caller's own type.
type ownDay struct{ time.Time }

func (d ownDay) Value() (driver.Value, error) { return d.Time, nil }

// The PostgreSQL driver sends a duration as an interval and a pgtype value as
// its own type, so PostgreSQL takes their type from what is around them.
func TestPostgresTypesAreNotCast(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		if driver != "postgres" {
			t.Skip("PostgreSQL types")
		}
		fillTable(t, db, "vessel_params", "id INTEGER PRIMARY KEY, grace INTERVAL, due DATE, at TIMESTAMP", "(1, NULL, NULL, NULL)")
		day := time.Date(2026, 3, 4, 0, 0, 0, 0, time.UTC)
		grace := 90 * time.Minute
		ptr := &grace
		for _, tc := range []struct {
			column string
			value  any
			want   string
		}{
			{"grace", grace, "01:30:00"},
			{"grace", &ptr, "01:30:00"},
			{"due", pgtype.Date{Time: day, Valid: true}, "2026-03-04"},
			{"due", ownDay{day}, "2026-03-04"},
			{"due", struct{ pgtype.Date }{pgtype.Date{Time: day, Valid: true}}, "2026-03-04"},
			{"at", pgtype.Timestamp{Time: day, Valid: true}, "2026-03-04 00:00:00"},
		} {
			column := tc.column
			fdb := v1.NewFluentDB(db)
			assert.Equal(t, []string{tc.want + "|" + tc.want}, read(t, fdb.Select("vessel_params").
				ColumnExpr(cdt.Cast(cdt.Coalesce(cdt.Col(column), tc.value), cdt.TypeText), "coalesced").
				ColumnExpr(cdt.Cast(cdt.Case().When(cdt.Compare(cdt.Col("id"), "=", 1), tc.value).
					Else(cdt.Col(column)), cdt.TypeText), "cased"), "coalesced", "cased"), column)
		}
		_, err := v1.NewFluentDB(db).Update("vessel_params").Set("grace", cdt.Coalesce(cdt.Col("grace"), &grace)).
			Where(cdt.Compare(cdt.Col("id"), "=", 1)).Exec(context.Background())
		require.NoError(t, err)
	})
}

// A time is one behind a pointer too.
func TestTimesInOtherTypes(t *testing.T) {
	day := sql.NullTime{Time: time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC), Valid: true}
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		instant := map[string]string{"postgres": "TIMESTAMPTZ", "sqlserver": "DATETIME2"}[driver]
		if instant == "" {
			instant = "DATETIME"
		}
		ptr := &day.Time
		for name, value := range map[string]any{
			"indirect": &ptr, "plain": day, "pointer": &day, "null": &sql.Null[time.Time]{V: day.Time, Valid: true},
		} {
			fillTable(t, db, "vessel_params", "id INTEGER PRIMARY KEY, at "+instant, "(1, NULL)")
			fdb := v1.NewFluentDB(db)
			isOne := cdt.Compare(cdt.Col("id"), "=", 1)
			_, err := fdb.Update("vessel_params").Set("at", cdt.Case().When(isOne, value).Else(nil)).Where(isOne).
				Exec(context.Background())
			require.NoError(t, err, name)
			assert.Equal(t, []string{"1"}, read(t, fdb.Select("vessel_params", "id").
				Where(cdt.Compare(cdt.Col("at"), "=", day.Time)), "id"), name)
		}
	})
}

// A UUID a query selects compares with a UUID column.
func TestSelectedUUIDKeepsItsType(t *testing.T) {
	const id = "0b0b8f2e-6f6e-4a57-9a0e-1d5b0b7f9f10"
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		uuid := map[string]string{"postgres": "UUID", "sqlserver": "UNIQUEIDENTIFIER"}[driver]
		if uuid == "" {
			uuid = "CHAR(36)"
		}
		fillTable(t, db, "vessel_params", "id "+uuid+", n INTEGER", "('"+id+"', 1)")
		fdb := v1.NewFluentDB(db)
		chosen := fdb.Select("vessel_params").ColumnExpr(cdt.UUID(id), "id").Subquery()
		assert.Equal(t, []string{"1"}, read(t, fdb.Select("vessel_params", "p.n").As("p").
			JoinSubquery(chosen, "c", same("c.id", "p.id")), "n"), "join")
		assert.Equal(t, []string{"1"}, read(t, fdb.Select("vessel_params", "n").Where(cdt.In("id", chosen)), "n"), "in")
		assert.Equal(t, []string{id}, read(t, fdb.Select("vessel_params").ColumnExpr(cdt.UUID(id), "id"), "id"), "result")
		for name, value := range map[string]cdt.Expression{
			"coalesce": cdt.Coalesce(nil, cdt.UUID(id)),
			"case":     cdt.Case().When(cdt.Compare(cdt.Col("n"), "=", 1), cdt.UUID(id)).Else(nil),
		} {
			t.Run(name, func(t *testing.T) {
				chosen := fdb.Select("vessel_params").ColumnExpr(value, "id").Subquery()
				assert.Equal(t, []string{"1"}, read(t, fdb.Select("vessel_params", "n").
					Where(cdt.In("id", chosen)), "n"))
			})
		}
	})
}
