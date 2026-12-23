package v1

import (
	"context"
	"fmt"

	db "tounilab.com/vessel/db/v1"
	"tounilab.com/vessel/pkg/query/options"
)

// TableExists reports whether the database a read would go to has a table or view of
// that name, in the connection's own schema.
func (dm *DBManager) TableExists(ctx context.Context, table string) (bool, error) {
	return onEntry(ctx, dm, "TableExists", dm.readEntry(ctx), func(ctx context.Context, d db.DB) (bool, error) {
		return d.TableExists(ctx, table)
	})
}

// Columns returns the columns of a table or view of the database a read would go to,
// in their order, and none when it does not exist.
func (dm *DBManager) Columns(ctx context.Context, table string) ([]db.Column, error) {
	return onEntry(ctx, dm, "Columns", dm.readEntry(ctx), func(ctx context.Context, d db.DB) ([]db.Column, error) {
		return d.Columns(ctx, table)
	})
}

// DatabaseExists reports whether the server of the manager's read-write database has a
// database of that name. With several read-write entries it asks the one a write would
// go to: give each server a manager of its own.
func (dm *DBManager) DatabaseExists(ctx context.Context, name string) (bool, error) {
	return onEntry(ctx, dm, "DatabaseExists", dm.writeEntry(ctx), func(ctx context.Context, d db.DB) (bool, error) {
		return d.DatabaseExists(ctx, name)
	})
}

// CreateDatabase creates an empty database on the server DatabaseExists asks. The
// manager does not connect to it: open it with a config of its own.
func (dm *DBManager) CreateDatabase(ctx context.Context, name string, opts *options.CreateDatabase) error {
	run := func(ctx context.Context, d db.DB) (struct{}, error) {
		return struct{}{}, d.CreateDatabase(ctx, name, opts)
	}
	_, err := onEntry(ctx, dm, "CreateDatabase", dm.writeEntry(ctx), run)
	return err
}

// DropDatabase deletes a database, and everything in it, on the server DatabaseExists
// asks. That entry's own database is refused; another entry's is not.
func (dm *DBManager) DropDatabase(ctx context.Context, name string, opts *options.DropDatabase) error {
	run := func(ctx context.Context, d db.DB) (struct{}, error) {
		return struct{}{}, d.DropDatabase(ctx, name, opts)
	}
	_, err := onEntry(ctx, dm, "DropDatabase", dm.writeEntry(ctx), run)
	return err
}

// onEntry runs one call on entry's database, within the manager's default timeout when
// the caller sets no deadline.
func onEntry[T any](
	ctx context.Context, dm *DBManager, operation string, entry *DBEntry,
	run func(context.Context, db.DB) (T, error),
) (T, error) {
	var none T
	if err := dm.ensureRunning(); err != nil {
		return none, fmt.Errorf("%s: %w", operation, err)
	}
	if entry == nil {
		return none, fmt.Errorf("%s: no database entries available", operation)
	}
	ctx, cancel := withDefaultTimeout(ctx)
	defer cancel()
	result, err := run(ctx, entry.db)
	if err != nil {
		return none, fmt.Errorf("DBManager(%s): %w", entry.name, err)
	}
	return result, nil
}
