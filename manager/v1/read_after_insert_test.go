//go:build test

package v1

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	db "tounilab.com/vessel/db/v1"
	"tounilab.com/vessel/manager/v1/config"
)

// InsertAndFetch reads the row where it wrote it: a replica may not have it yet.
func TestInsertAndFetchReadsTheDatabaseItWroteTo(t *testing.T) {
	ctx := context.Background()
	entry := func(name string, kind config.DBType) *DBEntry {
		de, err := newDBEntry(ctx, &config.ManagerConfig{}, &config.ConfigEntry{
			Name: name, Type: kind,
			SQLite: &db.SQLiteConfig{FilePath: t.TempDir() + "/" + name + ".db", MaxOpenConns: 1, MaxIdleConns: 1},
		}, &noOpLogger{})
		require.NoError(t, err)
		_, err = de.db.Exec(ctx, "CREATE TABLE users (id INTEGER, name TEXT)")
		require.NoError(t, err)
		return de
	}
	reads, err := NewAtomicWrapCounter(1)
	require.NoError(t, err)
	writes, err := NewAtomicWrapCounter(1)
	require.NoError(t, err)
	dm := &DBManager{
		readWriteEntries: map[string]*DBEntry{"primary": entry("primary", config.ReadWrite)},
		readOnlyEntries:  map[string]*DBEntry{"replica": entry("replica", config.ReadOnly)},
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
