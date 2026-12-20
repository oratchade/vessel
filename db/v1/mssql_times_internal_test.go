//go:build test

package v1

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// Every time.Time form leaves for MSSQL in UTC, the caller's slice untouched.
func TestUTCTimes(t *testing.T) {
	paris := time.FixedZone("CET", 3600)
	at := time.Date(2026, 12, 20, 11, 0, 0, 0, paris)
	var nilTime *time.Time
	args := []any{at, &at, sql.NullTime{Time: at, Valid: true}, nilTime, sql.NullTime{}, "x", 1}

	got := utcTimes(args)

	assert.Equal(t, time.UTC, got[0].(time.Time).Location())
	assert.True(t, at.Equal(got[0].(time.Time)))
	assert.Equal(t, time.UTC, got[1].(time.Time).Location())
	assert.Equal(t, time.UTC, got[2].(sql.NullTime).Time.Location())
	assert.Equal(t, []any{nilTime, sql.NullTime{}, "x", 1}, got[3:])
	assert.Equal(t, paris, args[0].(time.Time).Location(), "caller's slice changed")

	plain := []any{"x", 1}
	assert.Equal(t, plain, utcTimes(plain))
}

// Wrapped times leave in UTC too: a named argument keeps its name, and the
// nullable forms keep their validity.
func TestUTCTimesUnwrapsWrappers(t *testing.T) {
	at := time.Date(2026, 12, 20, 11, 0, 0, 0, time.FixedZone("CET", 3600))
	nt := sql.NullTime{Time: at, Valid: true}
	got := utcTimes([]any{sql.Named("at", at), &nt, sql.Null[time.Time]{V: at, Valid: true}})

	named := got[0].(sql.NamedArg)
	assert.Equal(t, "at", named.Name)
	assert.Equal(t, time.UTC, named.Value.(time.Time).Location())
	assert.Equal(t, time.UTC, got[1].(sql.NullTime).Time.Location())
	assert.True(t, got[1].(sql.NullTime).Valid)
	assert.Equal(t, time.UTC, got[2].(sql.Null[time.Time]).V.Location())
	assert.Equal(t, time.FixedZone("CET", 3600), nt.Time.Location(), "caller's value changed")
}

// failingQuerier fails every call with the driver's own error.
type failingQuerier struct{ err error }

func (f failingQuerier) ExecContext(context.Context, string, ...any) (sql.Result, error) {
	return nil, f.err
}

func (f failingQuerier) QueryContext(context.Context, string, ...any) (*sql.Rows, error) {
	return nil, f.err
}
func (f failingQuerier) QueryRowContext(context.Context, string, ...any) *sql.Row { return nil }

// utcQuerier only moves times to UTC: a driver error comes back as it was
// returned, its "mssql:" prefix not repeated.
func TestUTCQuerierReturnsTheDriversError(t *testing.T) {
	driverErr := errors.New("mssql: Invalid column name 'nope'.")
	u := utcQuerier{q: failingQuerier{err: driverErr}}
	_, err := u.ExecContext(context.Background(), "SELECT 1")
	assert.Equal(t, driverErr, err)
	_, err = u.QueryContext(context.Background(), "SELECT 1")
	assert.Equal(t, driverErr, err)
}
