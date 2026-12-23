//go:build test

package v1

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	db "tounilab.com/vessel/db/v1"
	"tounilab.com/vessel/internal/pkg/primary"
	"tounilab.com/vessel/manager/v1/config"
	"tounilab.com/vessel/pkg/query/options"
)

func usersEntry(t *testing.T, name string, kind config.DBType) *DBEntry {
	t.Helper()
	ctx := context.Background()
	entry, err := newDBEntry(ctx, &config.ManagerConfig{}, &config.ConfigEntry{
		Name: name, Type: kind,
		SQLite: &db.SQLiteConfig{FilePath: t.TempDir() + "/" + name + ".db", MaxOpenConns: 1, MaxIdleConns: 1},
	}, &noOpLogger{})
	require.NoError(t, err)
	_, err = entry.db.Exec(ctx, "CREATE TABLE users (id INTEGER, name TEXT)")
	require.NoError(t, err)
	return entry
}

// InsertAndFetch reads the row where it wrote it: a replica may not have it yet.
func TestInsertAndFetchReadsTheDatabaseItWroteTo(t *testing.T) {
	ctx := context.Background()
	reads, err := NewAtomicWrapCounter(1)
	require.NoError(t, err)
	writes, err := NewAtomicWrapCounter(1)
	require.NoError(t, err)
	dm := &DBManager{
		readWriteEntries: map[string]*DBEntry{"primary": usersEntry(t, "primary", config.ReadWrite)},
		readOnlyEntries:  map[string]*DBEntry{"replica": usersEntry(t, "replica", config.ReadOnly)},
		readEntryIdx:     reads, writeEntryIdx: writes, logger: &noOpLogger{},
	}
	dm.Start()
	t.Cleanup(dm.Stop)

	fdb := db.NewFluentDB(dm)
	row, err := fdb.Insert().Into("users").Set("id", 1).Set("name", "Ada").InsertAndFetch(ctx, "id", "name")
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"name": "Ada"}, row)

	rows, err := fdb.Select("users", "name").Get(ctx)
	require.NoError(t, err)
	assert.Empty(t, rows, "other reads still go to the replica")
}

// afterInsert is a database that runs a hook once a row is in.
type afterInsert struct {
	db.DB
	hook func()
}

func (a afterInsert) Insert(
	ctx context.Context, table string, values map[string]any, opts *options.QueryOptions,
) (*db.ExecResult, error) {
	result, err := a.DB.Insert(ctx, table, values, opts)
	if err != nil {
		return nil, fmt.Errorf("insert: %w", err)
	}
	a.hook()
	return result, nil
}

// Among several read-write entries, the row is read from the one that got it,
// even when that one is found unhealthy in between.
func TestInsertAndFetchStaysOnTheEntryItWroteTo(t *testing.T) {
	ctx := context.Background()
	writers := func(t *testing.T) (first, second *DBEntry, fdb *db.FluentDB) {
		t.Helper()
		first, second = usersEntry(t, "first", config.ReadWrite), usersEntry(t, "second", config.ReadWrite)
		reads, err := NewAtomicWrapCounter(1)
		require.NoError(t, err)
		writes, err := NewAtomicWrapCounter(2)
		require.NoError(t, err)
		dm := &DBManager{
			readWriteEntries: map[string]*DBEntry{"first": first, "second": second},
			readEntryIdx:     reads, writeEntryIdx: writes, logger: &noOpLogger{},
		}
		t.Cleanup(dm.Stop)
		dm.Start()
		return first, second, db.NewFluentDB(dm)
	}
	insertAda := func(t *testing.T, fdb *db.FluentDB, id int) {
		t.Helper()
		row, err := fdb.Insert().Into("users").Set("id", id).Set("name", "Ada").InsertAndFetch(ctx, "id", "name")
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"name": "Ada"}, row)
	}

	t.Run("both healthy", func(t *testing.T) {
		first, second, fdb := writers(t)
		for id := range 10 {
			insertAda(t, fdb, id)
		}
		for _, entry := range []*DBEntry{first, second} {
			rows, err := entry.db.Query(ctx, "SELECT id FROM users")
			require.NoError(t, err)
			assert.NotEmpty(t, rows, "%s takes some of the inserts", entry.name)
		}
	})
	t.Run("health changes", func(t *testing.T) {
		first, second, fdb := writers(t)
		_, err := second.db.Exec(ctx, "INSERT INTO users VALUES (1, 'stale')")
		require.NoError(t, err)
		second.healthy.Store(false)
		first.db = afterInsert{first.db, func() { first.healthy.Store(false); second.healthy.Store(true) }}
		insertAda(t, fdb, 1)
	})
}

func TestConcurrentWriteEntryOnOnePin(t *testing.T) {
	ctx := primary.Pin(context.Background())
	counter, err := NewAtomicWrapCounter(2)
	require.NoError(t, err)
	dm := &DBManager{
		readWriteEntries: map[string]*DBEntry{"first": {name: "first"}, "second": {name: "second"}},
		writeEntryIdx:    counter,
	}
	entries := make(chan *DBEntry, 8)
	for range cap(entries) {
		go func() { entries <- dm.writeEntry(ctx) }()
	}
	for range cap(entries) {
		assert.Same(t, dm.writeEntry(ctx), <-entries)
	}
}

// A wrapper can use the same context to record the write in another database.
type mirroredInsert struct {
	*DBManager
	mirror *DBManager
}

func (m mirroredInsert) Insert(
	ctx context.Context, table string, values map[string]any, opts *options.QueryOptions,
) (*db.ExecResult, error) {
	result, err := m.DBManager.Insert(ctx, table, values, opts)
	if err != nil {
		return nil, fmt.Errorf("insert: %w", err)
	}
	_, err = m.mirror.Insert(ctx, table, values, opts)
	if err != nil {
		return nil, fmt.Errorf("mirror: %w", err)
	}
	return result, nil
}

func TestInsertAndFetchPinBelongsToOneManager(t *testing.T) {
	manager := func(name string) *DBManager {
		entry := usersEntry(t, name, config.ReadWrite)
		dm := &DBManager{readWriteEntries: map[string]*DBEntry{name: entry}, logger: &noOpLogger{}}
		dm.Start()
		t.Cleanup(dm.Stop)
		return dm
	}
	ctx := context.Background()
	first, second := manager("first"), manager("second")
	fdb := db.NewFluentDB(mirroredInsert{first, second})
	_, err := fdb.Insert().Into("users").Set("id", 1).Set("name", "Ada").InsertAndFetch(ctx, "id")
	require.NoError(t, err)
	for _, dm := range []*DBManager{first, second} {
		rows, err := dm.Query(ctx, "SELECT name FROM users")
		require.NoError(t, err)
		assert.Len(t, rows, 1)
	}
}
