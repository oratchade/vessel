//go:build test

package v1

import (
	"database/sql"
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
