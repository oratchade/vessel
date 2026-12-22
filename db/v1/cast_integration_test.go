//go:build integration

package v1_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
	cdt "tounilab.com/vessel/pkg/query/condition"
)

type castRow struct {
	Text    string    `db:"text"`
	Integer int64     `db:"integer"`
	BigInt  int64     `db:"bigint"`
	Float   float64   `db:"float"`
	Boolean bool      `db:"boolean"`
	Instant time.Time `db:"instant"`
	Offset  time.Time `db:"offset"`
	ID      string    `db:"id"`
	Later   time.Time `db:"later"`
	Earlier time.Time `db:"earlier"`
}

// Every cast in the portable set runs on every database that has a target for
// it and reads back the value it was given; the others are refused before the
// query runs.
func TestCastAcrossDatabases(t *testing.T) {
	instant := time.Date(2026, 12, 20, 10, 0, 0, 500_000_000, time.UTC)
	casts := []struct {
		alias string
		value any
		typ   cdt.SQLType
	}{
		{"text", "abc", cdt.TypeText},
		{"integer", 42, cdt.TypeInteger},
		{"bigint", int64(1) << 40, cdt.TypeBigInt},
		{"float", 2.5, cdt.TypeFloat},
		{"boolean", true, cdt.TypeBoolean},
		{"instant", instant, cdt.TypeTimestamp},
		// Text carrying an offset becomes its instant, not its wall clock.
		{"offset", "2026-12-20 11:00:00.5+01:00", cdt.TypeTimestamp},
		{"id", roundTripUUID, cdt.TypeUUID},
	}
	for _, testDB := range fluentMatrixDatabases() {
		t.Run(testDB.name, func(t *testing.T) {
			db := connectFluentMatrixDB(t, testDB)
			defer db.Close()
			ctx := context.Background()
			table := "vessel_cast_probe"
			_, _ = db.Exec(ctx, "DROP TABLE IF EXISTS "+table)
			_, err := db.Exec(ctx, "CREATE TABLE "+table+" (n INTEGER)")
			require.NoError(t, err)
			t.Cleanup(func() { _, _ = db.Exec(context.Background(), "DROP TABLE "+table) })
			_, err = db.Exec(ctx, "INSERT INTO "+table+" (n) VALUES (1)")
			require.NoError(t, err)

			sel := v1.NewFluentDB(db).Select(table)
			refused := map[string]bool{}
			for _, c := range casts {
				expr := cdt.Cast(cdt.Param(c.value), c.typ)
				if c.typ == cdt.TypeUUID {
					expr = cdt.Cast(cdt.UUID(roundTripUUID), c.typ)
				}
				probe, _, err := v1.NewFluentDB(db).Select(table).ColumnExpr(expr, c.alias).SelectQuery()
				if errors.Is(err, cdt.ErrUnsupportedFeature) {
					refused[c.alias] = true
					continue
				}
				require.NoError(t, err, "%s: %s", c.alias, probe)
				sel = sel.ColumnExpr(expr, c.alias)
			}
			sel = sel.ColumnExpr(cdt.AddInterval(cdt.Param(instant), time.Hour), "later").
				ColumnExpr(cdt.AddInterval(cdt.Param("2026-12-20 11:00:00.5+01:00"), -time.Hour), "earlier")
			rows, err := sel.GetRaw(ctx)
			require.NoError(t, err)
			got, err := v1.ScanRowsTo[castRow](ctx, rows)
			require.NoError(t, err)
			require.Len(t, got, 1)

			want := castRow{"abc", 42, 1 << 40, 2.5, true, instant, instant, roundTripUUID, instant.Add(time.Hour), instant.Add(-time.Hour)}
			assert.True(t, want.Later.Equal(got[0].Later), "later: %v", got[0].Later)
			assert.True(t, want.Earlier.Equal(got[0].Earlier), "earlier: %v", got[0].Earlier)
			if refused["boolean"] {
				want.Boolean = false
			}
			assert.Equal(t, want.Text, got[0].Text)
			assert.Equal(t, want.Integer, got[0].Integer)
			assert.Equal(t, want.BigInt, got[0].BigInt)
			assert.InDelta(t, want.Float, got[0].Float, 0)
			assert.Equal(t, want.Boolean, got[0].Boolean)
			assert.True(t, want.Instant.Equal(got[0].Instant), "instant: %v", got[0].Instant)
			assert.True(t, instant.Equal(got[0].Offset), "offset: %v", got[0].Offset)
			assert.Equal(t, want.ID, got[0].ID)
			t.Logf("refused: %v", refused)

			// The database compares the cast instant, not its text: 11:00+01:00
			// is before 10:30+00:00.
			before, err := v1.NewFluentDB(db).Select(table, "n").
				Where(cdt.Compare(
					cdt.Cast(cdt.Param("2026-12-20 11:00:00.5+01:00"), cdt.TypeTimestamp), "<",
					cdt.Cast(cdt.Param("2026-12-20 10:30:00+00:00"), cdt.TypeTimestamp),
				)).
				Get(ctx)
			require.NoError(t, err)
			assert.Len(t, before, 1, "compared as wall clock or text")
		})
	}
}

// An integer cast stays the database's own: truncating a fraction first would
// refuse a boolean on PostgreSQL and take an id above 2^53 through a float.
func TestIntegerCastsStayExactAcrossDatabases(t *testing.T) {
	const big = int64(9007199254740993)
	for _, testDB := range fluentMatrixDatabases() {
		t.Run(testDB.name, func(t *testing.T) {
			db := connectFluentMatrixDB(t, testDB)
			defer db.Close()
			ctx := context.Background()
			table, boolean, yes := "vessel_integer_cast_probe", "BOOLEAN", "TRUE"
			if testDB.name == "MSSQL" {
				boolean, yes = "BIT", "1"
			}
			_, _ = db.Exec(ctx, "DROP TABLE IF EXISTS "+table)
			_, err := db.Exec(ctx, "CREATE TABLE "+table+" (code VARCHAR(40), done "+boolean+")")
			require.NoError(t, err)
			t.Cleanup(func() { _, _ = db.Exec(context.Background(), "DROP TABLE "+table) })
			_, err = db.Exec(ctx, "INSERT INTO "+table+" (code, done) VALUES ('9007199254740993', "+yes+")")
			require.NoError(t, err)

			rows, err := v1.NewFluentDB(db).Select(table).
				ColumnExpr(cdt.Cast(cdt.Col("code"), cdt.TypeBigInt), "code").
				ColumnExpr(cdt.Cast(cdt.Col("done"), cdt.TypeInteger), "done").
				GetRaw(ctx)
			require.NoError(t, err)
			got, err := v1.ScanRowsTo[struct {
				Code int64 `db:"code"`
				Done int64 `db:"done"`
			}](ctx, rows)
			require.NoError(t, err)
			require.Len(t, got, 1)
			assert.Equal(t, big, got[0].Code)
			assert.Equal(t, int64(1), got[0].Done)
		})
	}
}
