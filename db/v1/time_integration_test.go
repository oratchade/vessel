//go:build integration

package v1_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
	cdt "tounilab.com/vessel/pkg/query/condition"
)

// timestampColumnType is each database's column for an instant.
var timestampColumnType = map[string]string{
	"postgres":  "TIMESTAMPTZ",
	"mysql":     "DATETIME(6)",
	"sqlserver": "DATETIME2",
	"sqlite":    "DATETIME",
}

type timeRow struct {
	ID int64     `db:"id"`
	At time.Time `db:"at"`
}

// createTimeTable makes a table with an id and an instant column, dropped
// when the test ends.
func createTimeTable(t *testing.T, db v1.DB, driver, table string) {
	t.Helper()
	ctx := context.Background()
	_, _ = db.Exec(ctx, "DROP TABLE IF EXISTS "+table)
	_, err := db.Exec(ctx, "CREATE TABLE "+table+" (id INTEGER NOT NULL, at "+timestampColumnType[driver]+" NOT NULL)")
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = db.Exec(context.Background(), "DROP TABLE "+table) })
}

// A time.Time in any zone is stored as its instant: it reads back equal, and
// the database's own clock agrees with it, on every database.
func TestTimesKeepTheirInstant(t *testing.T) {
	paris, err := time.LoadLocation("Europe/Paris")
	require.NoError(t, err)
	at := time.Date(2026, 12, 20, 11, 0, 0, 500_000_000, paris)
	for _, testDB := range fluentMatrixDatabases() {
		t.Run(testDB.name, func(t *testing.T) {
			db := connectFluentMatrixDB(t, testDB)
			defer db.Close()
			ctx := context.Background()
			createTimeTable(t, db, testDB.driver, "vessel_time_instant")

			_, err := db.Insert(ctx, "vessel_time_instant", map[string]any{"id": 1, "at": at}, nil)
			require.NoError(t, err)
			rows, err := db.QueryRaw(ctx, "SELECT id, at FROM vessel_time_instant")
			require.NoError(t, err)
			got, err := v1.ScanRowsTo[timeRow](ctx, rows)
			require.NoError(t, err)
			require.Len(t, got, 1)
			require.True(t, at.Equal(got[0].At), "wrote %v, read %v", at, got[0].At)
		})
	}
}

// Every session runs in UTC whatever the server or the host is set to, so the
// database's clock read through vessel is the instant Go has.
func TestSessionsRunInUTC(t *testing.T) {
	clock := map[string]string{
		"postgres":  "SELECT now() AS at, current_setting('TimeZone') AS zone",
		"mysql":     "SELECT UTC_TIMESTAMP(6) AS at, @@session.time_zone AS zone",
		"sqlserver": "SELECT SYSUTCDATETIME() AS at, '+00:00' AS zone",
	}
	for _, testDB := range fluentMatrixDatabases() {
		query, ok := clock[testDB.driver]
		if !ok {
			continue // SQLite has no session zone; its DSN pins UTC
		}
		t.Run(testDB.name, func(t *testing.T) {
			db := connectFluentMatrixDB(t, testDB)
			defer db.Close()
			ctx := context.Background()
			rows, err := db.QueryRaw(ctx, query)
			require.NoError(t, err)
			got, err := v1.ScanRowsTo[struct {
				At   time.Time `db:"at"`
				Zone string    `db:"zone"`
			}](ctx, rows)
			require.NoError(t, err)
			require.Len(t, got, 1)
			require.Contains(t, []string{"UTC", "+00:00"}, got[0].Zone)
			require.WithinDuration(t, time.Now(), got[0].At, 5*time.Second)
		})
	}
}

// The lease pattern: an expiry written from the database's clock, another
// from Go's, both compared with the database's clock, on every database.
func TestLeaseWithNowAndAddInterval(t *testing.T) {
	for _, testDB := range fluentMatrixDatabases() {
		t.Run(testDB.name, func(t *testing.T) {
			db := connectFluentMatrixDB(t, testDB)
			defer db.Close()
			ctx := context.Background()
			table := "vessel_time_lease"
			createTimeTable(t, db, testDB.driver, table)

			for id, at := range map[int]any{
				1: cdt.AddInterval(cdt.Now(), time.Minute),
				2: time.Now().Add(-time.Minute),
				3: time.Now().Add(30 * time.Second),
			} {
				_, err := db.Insert(ctx, table, map[string]any{"id": id, "at": at}, nil)
				require.NoError(t, err)
			}

			ids := func(op string, than cdt.Expression) []int64 {
				t.Helper()
				rows, err := v1.NewFluentDB(db).Select(table, "id", "at").
					Where(cdt.Compare(cdt.Col("at"), op, than)).
					OrderByAsc("id").
					GetRaw(ctx)
				require.NoError(t, err)
				got, err := v1.ScanRowsTo[timeRow](ctx, rows)
				require.NoError(t, err)
				out := []int64{}
				for _, r := range got {
					out = append(out, r.ID)
					if r.ID == 1 {
						require.WithinDuration(t, time.Now().Add(time.Minute), r.At, 5*time.Second)
					}
				}
				return out
			}
			require.Equal(t, []int64{1, 3}, ids(">", cdt.Now()))
			require.Equal(t, []int64{2}, ids("<", cdt.Now()))
			require.Equal(t, []int64{1}, ids(">", cdt.AddInterval(cdt.Now(), 45*time.Second)))
			require.Equal(t, []int64{2, 3}, ids("<", cdt.AddInterval(cdt.Now(), 45*time.Second)))
			require.Equal(t, []int64{}, ids("<", cdt.AddInterval(cdt.Now(), -24*time.Hour)))

			rows, err := v1.NewFluentDB(db).Select(table).ColumnExpr(cdt.Now(), "at").OrderByAsc("id").Limit(1).GetRaw(ctx)
			require.NoError(t, err)
			now, err := v1.ScanRowsTo[timeRow](ctx, rows)
			require.NoError(t, err)
			require.Len(t, now, 1)
			require.WithinDuration(t, time.Now(), now[0].At, 5*time.Second)
		})
	}
}

// A civil date bound as a time.Time is midnight UTC, the instant sessions
// now run in: it lands on the same DATE everywhere. Midnight in a zone east
// of UTC is the day before in UTC, and would land there.
func TestDatesBoundAsUTCMidnight(t *testing.T) {
	day := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	for _, testDB := range fluentMatrixDatabases() {
		t.Run(testDB.name, func(t *testing.T) {
			db := connectFluentMatrixDB(t, testDB)
			defer db.Close()
			ctx := context.Background()
			table := "vessel_time_date"
			_, _ = db.Exec(ctx, "DROP TABLE IF EXISTS "+table)
			_, err := db.Exec(ctx, "CREATE TABLE "+table+" (id INTEGER NOT NULL, at DATE NOT NULL)")
			require.NoError(t, err)
			t.Cleanup(func() { _, _ = db.Exec(context.Background(), "DROP TABLE "+table) })

			_, err = db.Insert(ctx, table, map[string]any{"id": 1, "at": day}, nil)
			require.NoError(t, err)
			rows, err := db.QueryRaw(ctx, "SELECT id, at FROM "+table)
			require.NoError(t, err)
			got, err := v1.ScanRowsTo[timeRow](ctx, rows)
			require.NoError(t, err)
			require.Len(t, got, 1)
			y, m, d := got[0].At.UTC().Date()
			require.Equal(t, "2026-12-20", time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Format(time.DateOnly))
		})
	}
}

// A lease taken over with an UPDATE: the new expiry is computed from the
// database's clock in SET, and only an expired lease is taken, once.
func TestLeaseTakenOverByUpdate(t *testing.T) {
	for _, testDB := range fluentMatrixDatabases() {
		t.Run(testDB.name, func(t *testing.T) {
			db := connectFluentMatrixDB(t, testDB)
			defer db.Close()
			ctx := context.Background()
			table := "vessel_time_takeover"
			createTimeTable(t, db, testDB.driver, table)
			fdb := v1.NewFluentDB(db)
			for id, at := range map[int]any{
				1: cdt.AddInterval(cdt.Now(), -time.Minute),
				2: cdt.AddInterval(cdt.Now(), 10*time.Minute),
			} {
				_, err := fdb.Insert().Into(table).Set("id", id).Set("at", at).Exec(ctx)
				require.NoError(t, err)
			}

			take := func(id int) int64 {
				t.Helper()
				result, err := fdb.Update(table).
					Set("at", cdt.AddInterval(cdt.Now(), time.Hour)).
					Where(cdt.Compare(cdt.Col("id"), "=", id)).
					Where(cdt.Compare(cdt.Col("at"), "<", cdt.Now())).
					Exec(ctx)
				require.NoError(t, err)
				return result.RowsAffected
			}
			require.Equal(t, int64(1), take(1), "expired")
			require.Equal(t, int64(0), take(1), "just taken")
			require.Equal(t, int64(0), take(2), "still held")

			rows, err := fdb.Select(table).OrderByAsc("id").GetRaw(ctx)
			require.NoError(t, err)
			got, err := v1.ScanRowsTo[timeRow](ctx, rows)
			require.NoError(t, err)
			require.Len(t, got, 2)
			require.WithinDuration(t, time.Now().Add(time.Hour), got[0].At, 5*time.Second)
			require.WithinDuration(t, time.Now().Add(10*time.Minute), got[1].At, 5*time.Second)
		})
	}
}
