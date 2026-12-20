//go:build test

package sqldialect

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// A backslash cannot end a literal: MySQL reads it as an escape, and so does
// PostgreSQL with standard_conforming_strings off.
func TestQuoteStringKeepsBackslashesInsideTheLiteral(t *testing.T) {
	in := `a\'b`
	assert.Equal(t, `'a\\''b'`, MySQLDialect{}.QuoteString(in))
	assert.Equal(t, `E'a\\''b'`, PostgresDialect{}.QuoteString(in))
	assert.Equal(t, `'a\''b'`, SQLiteDialect{}.QuoteString(in))
	assert.Equal(t, `'a\''b'`, MSSQLDialect{}.QuoteString(in))
	assert.Equal(t, `'it''s'`, PostgresDialect{}.QuoteString(`it's`)) // no backslash, no E
}
