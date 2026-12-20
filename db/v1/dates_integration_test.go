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

type partsRow struct {
	Year   int64     `db:"year"`
	Month  int64     `db:"month"`
	Day    int64     `db:"day"`
	Hour   int64     `db:"hour"`
	Minute int64     `db:"minute"`
	Second int64     `db:"second"`
	ISODow int64     `db:"isodow"`
	Epoch  float64   `db:"epoch"`
	ToMin  time.Time `db:"to_minute"`
	ToHour time.Time `db:"to_hour"`
	ToDay  time.Time `db:"to_day"`
	ToMon  time.Time `db:"to_month"`
	ToYear time.Time `db:"to_year"`
}

// Extract and Truncate read the same parts and starts of a stored time on all
// four databases, the ISO day of week whatever MSSQL's DATEFIRST says.
func TestDatePartsAcrossDatabases(t *testing.T) {
	at := time.Date(2026, 12, 20, 23, 30, 15, 123_456_000, time.UTC) // a Sunday
	stamp := map[string]string{
		"SQLite": "TEXT", "MySQL": "DATETIME(6)", "PostgreSQL": "TIMESTAMPTZ", "MSSQL": "DATETIME2",
	}
	for _, testDB := range fluentMatrixDatabases() {
		t.Run(testDB.name, func(t *testing.T) {
			db := connectFluentMatrixDB(t, testDB)
			defer db.Close()
			ctx := context.Background()
			table := "vessel_date_probe"
			_, _ = db.Exec(ctx, "DROP TABLE IF EXISTS "+table)
			_, err := db.Exec(ctx, "CREATE TABLE "+table+" (id INTEGER, t "+stamp[testDB.name]+")")
			require.NoError(t, err)
			t.Cleanup(func() { _, _ = db.Exec(context.Background(), "DROP TABLE "+table) })
			_, err = v1.NewFluentDB(db).Insert().Into(table).Values(map[string]any{"id": 1, "t": at}).Exec(ctx)
			require.NoError(t, err)

			sel := v1.NewFluentDB(db).Select(table)
			for alias, part := range map[string]cdt.DatePart{
				"year": cdt.PartYear, "month": cdt.PartMonth, "day": cdt.PartDay, "hour": cdt.PartHour,
				"minute": cdt.PartMinute, "second": cdt.PartSecond, "isodow": cdt.PartISODayOfWeek, "epoch": cdt.PartEpoch,
			} {
				sel = sel.ColumnExpr(cdt.Extract(part, cdt.Col("t")), alias)
			}
			for alias, unit := range map[string]cdt.TimeUnit{
				"to_minute": cdt.UnitMinute, "to_hour": cdt.UnitHour, "to_day": cdt.UnitDay,
				"to_month": cdt.UnitMonth, "to_year": cdt.UnitYear,
			} {
				sel = sel.ColumnExpr(cdt.Truncate(unit, cdt.Col("t")), alias)
			}
			query, args, err := sel.SelectQuery()
			require.NoError(t, err)
			if testDB.name == "MSSQL" {
				query = "SET DATEFIRST 1; " + query // Monday first: DATEPART(WEEKDAY) moves, ISO must not
			}
			rows, err := db.QueryRaw(ctx, query, args...)
			require.NoError(t, err)
			got, err := v1.ScanRowsTo[partsRow](ctx, rows)
			require.NoError(t, err)
			require.Len(t, got, 1)
			g := got[0]
			assert.Equal(t, []int64{2026, 12, 20, 23, 30, 15, 7}, []int64{g.Year, g.Month, g.Day, g.Hour, g.Minute, g.Second, g.ISODow})
			// To the microsecond where the database keeps them; SQLite keeps milliseconds.
			want, delta := float64(at.UnixMicro())/1e6, 1e-6
			if testDB.name == "SQLite" {
				want = float64(at.UnixMilli()) / 1e3
			}
			assert.InDelta(t, want, g.Epoch, delta)
			for name, pair := range map[string][2]time.Time{
				"minute": {time.Date(2026, 12, 20, 23, 30, 0, 0, time.UTC), g.ToMin},
				"hour":   {time.Date(2026, 12, 20, 23, 0, 0, 0, time.UTC), g.ToHour},
				"day":    {time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC), g.ToDay},
				"month":  {time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), g.ToMon},
				"year":   {time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), g.ToYear},
			} {
				assert.True(t, pair[0].Equal(pair[1]), "%s: want %s, got %s", name, pair[0], pair[1])
			}

			// A truncated time still compares with stored times.
			rows, err = v1.NewFluentDB(db).Select(table, "id").
				Where(cdt.Compare(cdt.Truncate(cdt.UnitDay, cdt.Col("t")), "<", cdt.Col("t"))).GetRaw(ctx)
			require.NoError(t, err)
			ids, err := v1.ScanRowsTo[struct {
				ID int64 `db:"id"`
			}](ctx, rows)
			require.NoError(t, err)
			assert.Len(t, ids, 1)
		})
	}
}

// InZone sees a stored instant's day in the zone, for a timestamptz and a
// timestamp column alike, on PostgreSQL; elsewhere it is refused before the
// query runs.
func TestInZoneAcrossDatabases(t *testing.T) {
	at := time.Date(2026, 12, 20, 23, 30, 0, 0, time.UTC) // Monday 00:30 in Paris
	for _, testDB := range fluentMatrixDatabases() {
		t.Run(testDB.name, func(t *testing.T) {
			db := connectFluentMatrixDB(t, testDB)
			defer db.Close()
			ctx := context.Background()
			local := cdt.InZone(cdt.Col("tz"), "Europe/Paris")
			if testDB.name != "PostgreSQL" {
				_, _, err := v1.NewFluentDB(db).Select("anything").ColumnExpr(local, "d").SelectQuery()
				require.True(t, errors.Is(err, cdt.ErrUnsupportedFeature), "got %v", err)
				return
			}
			table := "vessel_zone_probe"
			_, _ = db.Exec(ctx, "DROP TABLE IF EXISTS "+table)
			_, err := db.Exec(ctx, "CREATE TABLE "+table+" (tz TIMESTAMPTZ, plain TIMESTAMP)")
			require.NoError(t, err)
			t.Cleanup(func() { _, _ = db.Exec(context.Background(), "DROP TABLE "+table) })
			_, err = v1.NewFluentDB(db).Insert().Into(table).Values(map[string]any{"tz": at, "plain": at}).Exec(ctx)
			require.NoError(t, err)

			type zoneRow struct {
				Day      int64     `db:"day"`
				PlainDay int64     `db:"plain_day"`
				Start    time.Time `db:"start"`
			}
			rows, err := v1.NewFluentDB(db).Select(table).
				ColumnExpr(cdt.Extract(cdt.PartDay, local), "day").
				ColumnExpr(cdt.Extract(cdt.PartDay, cdt.InZone(cdt.Col("plain"), "Europe/Paris")), "plain_day").
				ColumnExpr(cdt.Truncate(cdt.UnitDay, local), "start").
				GetRaw(ctx)
			require.NoError(t, err)
			got, err := v1.ScanRowsTo[zoneRow](ctx, rows)
			require.NoError(t, err)
			require.Len(t, got, 1)
			assert.Equal(t, int64(21), got[0].Day)
			assert.Equal(t, int64(21), got[0].PlainDay)
			// The zone's wall clock, read back with a UTC label.
			assert.True(t, time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC).Equal(got[0].Start), "got %s", got[0].Start)
		})
	}
}

// MySQL's epoch keeps its microseconds whatever div_precision_increment says:
// at 0, a decimal division drops the fraction.
func TestMySQLEpochKeepsMicrosecondsAtAnyDivisionPrecision(t *testing.T) {
	at := time.Date(2026, 12, 20, 23, 30, 15, 123_456_000, time.UTC)
	for _, testDB := range fluentMatrixDatabases() {
		if testDB.name != "MySQL" {
			continue
		}
		cfg := testDB.cfg.(v1.MysqlConfig)
		cfg.MaxOpenConns, cfg.MaxIdleConns = 1, 1 // one connection, so the session setting holds
		testDB.cfg = cfg
		db := connectFluentMatrixDB(t, testDB)
		defer db.Close()
		ctx := context.Background()
		_, err := db.Exec(ctx, "SET div_precision_increment = 0")
		require.NoError(t, err)
		table := "vessel_epoch_probe"
		_, _ = db.Exec(ctx, "DROP TABLE IF EXISTS "+table)
		_, err = db.Exec(ctx, "CREATE TABLE "+table+" (n INTEGER)")
		require.NoError(t, err)
		t.Cleanup(func() { _, _ = db.Exec(context.Background(), "DROP TABLE "+table) })
		_, err = db.Exec(ctx, "INSERT INTO "+table+" (n) VALUES (1)")
		require.NoError(t, err)
		query, args, err := v1.NewFluentDB(db).Select(table).
			ColumnExpr(cdt.Extract(cdt.PartEpoch, cdt.Param(at)), "epoch").SelectQuery()
		require.NoError(t, err)
		rows, err := db.QueryRaw(ctx, query, args...)
		require.NoError(t, err)
		got, err := v1.ScanRowsTo[struct {
			Epoch float64 `db:"epoch"`
		}](ctx, rows)
		require.NoError(t, err)
		require.Len(t, got, 1)
		assert.InDelta(t, float64(at.UnixMicro())/1e6, got[0].Epoch, 1e-6)
	}
}
