//go:build test

package v1

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	db "tounilab.com/vessel/db/v1"
	"tounilab.com/vessel/db/v1/dberror"
	"tounilab.com/vessel/pkg/query/condition"
	"tounilab.com/vessel/pkg/query/options"
)

// A statement is built before the entry that runs it is chosen, so databases
// of several kinds have no one statement.
func TestBuildersRefuseAManagerOfSeveralKinds(t *testing.T) {
	where := condition.NewExpr().Column("id").Op("=").Value(1)
	build := func(dm *DBManager) error {
		_, _, err := db.NewFluentDB(dm).Update("users").Set("name", "Ada").Where(where).UpdateQuery()
		return err
	}
	kinds := map[string]*DBEntry{"a": {db: &batchDB{}}, "b": {db: &returningBatchDB{}}}
	require.ErrorIs(t, build(&DBManager{readWriteEntries: kinds}), errSeveralKinds)
	_, _, err := db.NewFluentDB(&DBManager{readWriteEntries: kinds}).Select("users", "id").SelectQuery()
	require.ErrorIs(t, err, errSeveralKinds, "reads fall back to the read-write entries")
	require.ErrorContains(t, build(&DBManager{}), "no database entries available")
}

// Nothing here is started or connected, so an error that names the statement was
// found before anything was sent.
func TestManagerRawForChecksEveryDatabaseItMayReach(t *testing.T) {
	ctx := context.Background()
	pg, lite := &DBEntry{db: &db.Postgres{}}, &DBEntry{db: &db.SQLITE{}}
	only := func(dialect string) db.RawBy { return db.RawBy{dialect: "SELECT 1"} }

	dm := &DBManager{readWriteEntries: map[string]*DBEntry{"a": pg}}
	_, err := dm.QueryRawFor(ctx, only(condition.DialectSQLite))
	require.ErrorIs(t, err, dberror.ErrUnsupportedDialect)
	_, err = dm.ExecFor(ctx, only(condition.DialectSQLite))
	require.ErrorIs(t, err, dberror.ErrUnsupportedDialect)

	// A read pinned to the primary goes to a read-write entry, whatever the replicas are.
	dm.readOnlyEntries = map[string]*DBEntry{"b": lite}
	_, err = dm.QueryRawFor(ctx, only(condition.DialectSQLite))
	require.ErrorIs(t, err, errSeveralKinds)

	_, err = (&DBManager{readOnlyEntries: map[string]*DBEntry{"b": lite}}).ExecFor(ctx, only(condition.DialectSQLite))
	require.ErrorContains(t, err, "no database entries available")
}

// deadlineDB keeps how long it was given.
type deadlineDB struct {
	db.DB
	left time.Duration
}

func (d *deadlineDB) DropDatabase(ctx context.Context, _ string, _ *options.DropDatabase) error {
	deadline, _ := ctx.Deadline()
	d.left = time.Until(deadline)
	return nil
}

func TestSchemaCallsHaveADeadline(t *testing.T) {
	d := &deadlineDB{}
	dm := &DBManager{readWriteEntries: map[string]*DBEntry{"a": {db: d}}}
	dm.lifecycle.store(lifecycleStarted)
	require.NoError(t, dm.DropDatabase(context.Background(), "x", nil))
	assert.InDelta(t, defaultTimeout, d.left, float64(time.Second))

	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	require.NoError(t, dm.DropDatabase(ctx, "x", nil))
	assert.InDelta(t, time.Hour, d.left, float64(time.Second), "the caller's own wins")
}
