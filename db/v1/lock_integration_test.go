//go:build integration

package v1_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
	"tounilab.com/vessel/db/v1/dberror"
	cdt "tounilab.com/vessel/pkg/query/condition"
)

// onLockingDatabases runs fn on the databases with row locks, over a queue of
// four jobs whose index on status holds every column a query for ids needs.
func onLockingDatabases(t *testing.T, fn func(t *testing.T, db v1.DB, driver string)) {
	t.Helper()
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		if driver == "sqlite" {
			t.Skip("no row locks")
		}
		fillTable(t, db, "vessel_jobs", "id INTEGER PRIMARY KEY, status VARCHAR(20) NOT NULL, total INTEGER NOT NULL",
			"(1, 'queued', 10)", "(2, 'queued', 20)", "(3, 'queued', 30)", "(4, 'queued', 40)")
		_, err := db.Exec(context.Background(), "CREATE INDEX vessel_jobs_status ON vessel_jobs (status)")
		require.NoError(t, err)
		fn(t, db, driver)
	})
}

// begin starts a transaction that is rolled back, and so releases its locks,
// when the test ends.
func begin(t *testing.T, db v1.DB) v1.Tx {
	t.Helper()
	tx, err := db.Begin(context.Background())
	require.NoError(t, err)
	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	return tx
}

// waits reports whether run was still waiting for a lock after a while; any
// other failure ends the test.
func waits(t *testing.T, db v1.DB, run func(ctx context.Context, tx v1.Tx) error) bool {
	t.Helper()
	tx, err := db.Begin(context.Background())
	require.NoError(t, err)
	defer func() { _ = tx.Rollback(context.Background()) }()
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	err = run(ctx, tx)
	if ctx.Err() != nil {
		require.Error(t, err)
		return true
	}
	require.NoError(t, err)
	return false
}

func jobs(tx v1.Tx, id int) *v1.SelectBuilder {
	return v1.NewFluentDB(tx).Select("vessel_jobs", "id").Where(cdt.Compare(cdt.Col("id"), "=", id))
}

func TestLockModes(t *testing.T) {
	onLockingDatabases(t, func(t *testing.T, db v1.DB, driver string) {
		update := func(s *v1.SelectBuilder) *v1.SelectBuilder { return s.ForUpdate() }
		share := func(s *v1.SelectBuilder) *v1.SelectBuilder { return s.ForShare() }
		plain := func(s *v1.SelectBuilder) *v1.SelectBuilder { return s }
		for _, tc := range []struct {
			name         string
			held, wanted func(*v1.SelectBuilder) *v1.SelectBuilder
			id           int
			waits        bool
		}{
			{"update then update", update, update, 1, true},
			{"update then share", update, share, 1, true},
			{"share then update", share, update, 1, true},
			{"share then share", share, share, 1, false},
			{"update then plain read", update, plain, 1, false},
			{"update then another row", update, update, 2, false},
		} {
			if driver == "sqlserver" && tc.name == "update then plain read" {
				continue // waits or not, as ForUpdate says
			}
			holder := begin(t, db)
			assert.Equal(t, []string{"1"}, read(t, tc.held(jobs(holder, 1)), "id"), tc.name)
			assert.Equal(t, tc.waits, waits(t, db, func(ctx context.Context, tx v1.Tx) error {
				_, err := tc.wanted(jobs(tx, tc.id)).Get(ctx)
				return err
			}), tc.name)
			require.NoError(t, holder.Rollback(context.Background()))
		}
	})
}

// The row is held whichever index found it: MSSQL would lock only the entry of
// an index that holds every column the query needs.
func TestLockHoldsTheRowBehindAnIndex(t *testing.T) {
	onLockingDatabases(t, func(t *testing.T, db v1.DB, driver string) {
		first := func(tx v1.Tx) *v1.SelectBuilder {
			return v1.NewFluentDB(tx).Select("vessel_jobs", "id").
				Where(cdt.Compare(cdt.Col("status"), "=", "queued")).OrderByAsc("id").Limit(1)
		}
		for _, lock := range []func(*v1.SelectBuilder) *v1.SelectBuilder{
			func(s *v1.SelectBuilder) *v1.SelectBuilder { return s.ForUpdate() },
			func(s *v1.SelectBuilder) *v1.SelectBuilder {
				if driver == "mysql" { // as ForShare says: read past the index
					s.Column("total")
				}
				return s.ForShare()
			},
		} {
			holder := begin(t, db)
			assert.Equal(t, []string{"1"}, read(t, lock(first(holder)), "id"))
			assert.True(t, waits(t, db, func(ctx context.Context, tx v1.Tx) error {
				_, err := v1.NewFluentDB(tx).Update("vessel_jobs").Set("total", 0).
					Where(cdt.Compare(cdt.Col("id"), "=", 1)).Exec(ctx)
				return err
			}))
			require.NoError(t, holder.Rollback(context.Background()))
		}
		// And a row held by its key is not handed out through the index.
		read(t, jobs(begin(t, db), 1).ForUpdate(), "id")
		assert.Equal(t, []string{"2"}, read(t, first(begin(t, db)).ForUpdate().SkipLocked(), "id"))
	})
}

func TestNoWait(t *testing.T) {
	onLockingDatabases(t, func(t *testing.T, db v1.DB, _ string) {
		read(t, jobs(begin(t, db), 1).ForUpdate(), "id")
		_, err := jobs(begin(t, db), 1).ForUpdate().NoWait().Get(context.Background())
		require.ErrorIs(t, err, dberror.ErrLockNotAvailable)
		rows, err := jobs(begin(t, db), 1).ForShare().NoWait().GetRaw(context.Background())
		if err == nil {
			_, err = v1.ScanRowsTo[struct {
				ID int `db:"id"`
			}](context.Background(), rows)
		}
		require.ErrorIs(t, err, dberror.ErrLockNotAvailable)
	})
}

// Each worker takes one job, in one statement, and never the same.
func TestTakeTheNextJob(t *testing.T) {
	onLockingDatabases(t, func(t *testing.T, db v1.DB, driver string) {
		ctx := context.Background()
		next := func(tx v1.Tx) cdt.Query {
			return v1.NewFluentDB(tx).Select("vessel_jobs", "id").
				Where(cdt.Compare(cdt.Col("status"), "=", "queued")).OrderByAsc("id").Limit(1).
				ForUpdate().SkipLocked().Subquery()
		}
		first, second := begin(t, db), begin(t, db)
		if driver == "postgres" { // the plan that ran the query once for each row
			for _, method := range []string{"hashjoin", "mergejoin", "material", "hashagg", "sort", "memoize"} {
				_, err := second.Exec(ctx, "SET LOCAL enable_"+method+" = off")
				require.NoError(t, err)
			}
		}
		listed := cdt.In("id", next(second))
		if driver == "mysql" { // for In, its UPDATE would look at the locked row
			listed = cdt.Compare(cdt.Col("id"), "=", next(second))
		}
		for i, take := range []struct {
			tx    v1.Tx
			where cdt.Condition
		}{
			{first, cdt.Compare(cdt.Col("id"), "=", next(first))},
			{second, listed},
		} {
			result, err := v1.NewFluentDB(take.tx).Update("vessel_jobs").Set("status", "running").
				Where(take.where).Exec(ctx)
			require.NoError(t, err)
			assert.EqualValues(t, 1, result.RowsAffected, i)
		}
		require.NoError(t, first.Commit(ctx))
		require.NoError(t, second.Commit(ctx))
		assert.Equal(t, []string{"1|running", "2|running", "3|queued", "4|queued"},
			read(t, v1.NewFluentDB(db).Select("vessel_jobs").OrderByAsc("id"), "id", "status"))
	})
}

// A join locks the main table only, unless told otherwise.
func TestLockInAJoin(t *testing.T) {
	onLockingDatabases(t, func(t *testing.T, db v1.DB, _ string) {
		fillTable(t, db, "vessel_owners", "id INTEGER PRIMARY KEY, job_id INTEGER NOT NULL", "(7, 1)")
		joined := func(tx v1.Tx) *v1.SelectBuilder {
			return v1.NewFluentDB(tx).Select("vessel_jobs", "j.id").As("j").
				InnerJoinOn("vessel_owners", "o", same("o.job_id", "j.id"))
		}
		lockOwner := func(ctx context.Context, tx v1.Tx) error {
			_, err := v1.NewFluentDB(tx).Select("vessel_owners", "id").ForUpdate().Get(ctx)
			return err
		}
		lockJob := func(ctx context.Context, tx v1.Tx) error {
			_, err := jobs(tx, 1).ForUpdate().Get(ctx)
			return err
		}
		for _, tc := range []struct {
			tables     []string
			job, owner bool
		}{
			{nil, true, false}, {[]string{"o"}, false, true}, {[]string{"j", "o"}, true, true},
		} {
			holder := begin(t, db)
			assert.Equal(t, []string{"1"}, read(t, joined(holder).ForUpdate(tc.tables...), "id"))
			assert.Equal(t, tc.job, waits(t, db, lockJob), "job, locking %v", tc.tables)
			assert.Equal(t, tc.owner, waits(t, db, lockOwner), "owner, locking %v", tc.tables)
			require.NoError(t, holder.Rollback(context.Background()))
		}
	})
}

// PostgreSQL cannot lock the side of an outer join that may have no row.
func TestLockInAnOuterJoin(t *testing.T) {
	onLockingDatabases(t, func(t *testing.T, db v1.DB, driver string) {
		if driver != "postgres" {
			t.Skip("locks the rows there are")
		}
		fillTable(t, db, "vessel_owners", "id INTEGER PRIMARY KEY, job_id INTEGER NOT NULL", "(7, 1)")
		for _, tc := range []struct {
			joinType, table string
			refused         bool
		}{
			{"LEFT", "j", false},
			{"LEFT", "o", true},
			{"RIGHT", "j", true},
			{"RIGHT", "o", false},
			{"FULL", "j", true},
			{"FULL", "o", true},
		} {
			_, err := v1.NewFluentDB(begin(t, db)).Select("vessel_jobs", "j.id").As("j").
				Join(cdt.Join{Type: tc.joinType, Table: "vessel_owners", Alias: "o", On: same("o.job_id", "j.id")}).
				ForUpdate(tc.table).Get(context.Background())
			if tc.refused {
				require.ErrorIs(t, err, cdt.ErrUnsupportedFeature, "%s of a %s join", tc.table, tc.joinType)
			} else {
				require.NoError(t, err, "%s of a %s join", tc.table, tc.joinType)
			}
		}
	})
}

// Inside a query of the statement the lock holds too, and SQLite, which has no
// row locks, returns the same rows.
func TestNestedLock(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		fillTable(t, db, "vessel_jobs", "id INTEGER PRIMARY KEY, total INTEGER", "(1, 10)", "(2, 20)")
		for name, build := range map[string]func(fdb *v1.FluentDB, one cdt.Query) *v1.SelectBuilder{
			"with": func(fdb *v1.FluentDB, one cdt.Query) *v1.SelectBuilder {
				return fdb.Select("one", "id").With("one", one)
			},
			"exists": func(fdb *v1.FluentDB, one cdt.Query) *v1.SelectBuilder {
				return fdb.Select("vessel_jobs", "id").Where(cdt.Exists(one)).OrderByAsc("id").Limit(1)
			},
			"in": func(fdb *v1.FluentDB, one cdt.Query) *v1.SelectBuilder {
				return fdb.Select("vessel_jobs", "id").Where(cdt.In("id", one))
			},
		} {
			tx := begin(t, db)
			fdb := v1.NewFluentDB(tx)
			assert.Equal(t, []string{"1"}, read(t, build(fdb, jobs(tx, 1).ForUpdate().Subquery()), "id"), name)
			if driver != "sqlite" {
				assert.True(t, waits(t, db, func(ctx context.Context, tx v1.Tx) error {
					_, err := jobs(tx, 1).ForUpdate().Get(ctx)
					return err
				}), name)
			}
			require.NoError(t, tx.Rollback(context.Background()))
		}
	})
}

// A locked query cannot read a copy of the changed table, as MySQL needs when
// it may name a row around it: raw SQL, or an alias that differs only in case.
func TestLockedQueryThatMayNameARowAroundIt(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		for name, tc := range map[string]struct {
			alias  string
			points cdt.Expression
		}{
			"raw": {"r", cdt.RawExpr("points")}, "case": {"S", cdt.Col("s.points")},
		} {
			if name == "case" && driver != "mysql" {
				continue // the others do not tell S and s apart here
			}
			fillRoutes(t, db)
			tx := begin(t, db)
			fdb := v1.NewFluentDB(tx)
			route := fdb.Select("vessel_routes", tc.alias+".id").As(tc.alias).
				Where(cdt.Compare(tc.points, ">=", 5)).ForUpdate().Subquery()
			best := fdb.Select("vessel_stops", "s.points").As("s").Where(cdt.Exists(route)).
				OrderByAsc("s.points").Limit(1).Subquery()
			_, err := fdb.Update("vessel_routes").Set("total", best).
				Where(cdt.Compare(cdt.Col("id"), "<", 3)).Exec(context.Background())
			want := []string{"5", "5", "30", "40"}
			if driver == "mysql" {
				assert.ErrorIs(t, err, cdt.ErrUnsupportedFeature, name)
				want = []string{"10", "20", "30", "40"}
			} else {
				require.NoError(t, err, name)
			}
			assert.Equal(t, want, read(t, fdb.Select("vessel_routes", "total").OrderByAsc("id"), "total"), name)
			require.NoError(t, tx.Rollback(context.Background()))
		}
	})
}

// MSSQL finds a With query whatever the case of its name, and a lock on one
// locks nothing.
func TestLockOnAWithQueryInAnotherCase(t *testing.T) {
	onLockingDatabases(t, func(t *testing.T, db v1.DB, driver string) {
		if driver != "sqlserver" {
			t.Skip("another case is another name")
		}
		fdb := v1.NewFluentDB(begin(t, db))
		_, err := fdb.Select("queue", "id").With("Queue", fdb.Select("vessel_jobs", "id").Subquery()).
			ForUpdate().Get(context.Background())
		require.ErrorIs(t, err, cdt.ErrUnsupportedFeature)
	})
}

// A lock taken outside a transaction would be gone before the next statement.
func TestLockNeedsATransaction(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, _ string) {
		fillTable(t, db, "vessel_jobs", "id INTEGER PRIMARY KEY", "(1)")
		ctx := context.Background()
		locked := func() *v1.SelectBuilder {
			return v1.NewFluentDB(db).Select("vessel_jobs", "id").OrderByAsc("id").ForUpdate()
		}
		_, err := locked().Get(ctx)
		require.ErrorContains(t, err, "need a transaction")
		_, err = locked().GetRaw(ctx)
		require.ErrorContains(t, err, "need a transaction")
		_, err = locked().One(ctx)
		require.ErrorContains(t, err, "need a transaction")
		tx := begin(t, db)
		row, err := locked().WithTx(tx).One(ctx)
		require.NoError(t, err)
		assert.EqualValues(t, 1, row["id"])
		require.NoError(t, tx.Rollback(ctx))

		// Inside another query too, but not in a statement that changes rows: the
		// lock then lasts as long as it is of use.
		fdb := v1.NewFluentDB(db)
		one := locked().Limit(1)
		for name, q := range map[string]*v1.SelectBuilder{
			"from":  fdb.SelectFrom(one.Subquery(), "j"),
			"with":  fdb.Select("j").With("j", one.Subquery()),
			"join":  fdb.Select("vessel_jobs", "vessel_jobs.id").JoinSubquery(one.Subquery(), "j", same("j.id", "vessel_jobs.id")),
			"in":    fdb.Select("vessel_jobs", "id").Where(cdt.In("id", one.Subquery())),
			"union": v1.UnionAll(one, fdb.Select("vessel_jobs", "id")),
		} {
			_, err := q.Get(ctx)
			require.ErrorContains(t, err, "need a transaction", name)
			_, _, err = q.Query() // to look at, or to run in a transaction
			require.NoError(t, err, name)
			tx := begin(t, db)
			_, err = q.WithTx(tx).Get(ctx)
			require.NoError(t, err, name)
			require.NoError(t, tx.Rollback(ctx))
		}
		result, err := fdb.Delete().From("vessel_jobs").Where(cdt.In("id", one.Subquery())).Exec(ctx)
		require.NoError(t, err)
		assert.EqualValues(t, 1, result.RowsAffected)
	})
}

func TestLockExactAlias(t *testing.T) {
	onLockingDatabases(t, func(t *testing.T, db v1.DB, driver string) {
		if driver != "postgres" {
			t.Skip("requires case-sensitive aliases")
		}
		holder := begin(t, db)
		query := v1.NewFluentDB(holder).Select("vessel_jobs", "j.id").As("J").
			InnerJoinOn("vessel_jobs", "j", cdt.Compare(cdt.Col("j.id"), "=", 2)).
			Where(cdt.Compare(cdt.Col("J.id"), "=", 1)).ForUpdate("j")
		assert.Equal(t, []string{"2"}, read(t, query, "id"))
		for _, id := range []int{1, 2} {
			assert.Equal(t, id == 2, waits(t, db, func(ctx context.Context, tx v1.Tx) error {
				_, err := jobs(tx, id).ForUpdate().Get(ctx)
				return err
			}), "job %d", id)
		}
	})
}
