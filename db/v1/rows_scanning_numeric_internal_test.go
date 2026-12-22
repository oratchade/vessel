//go:build test

package v1

import (
	"database/sql"
	"math"
	"reflect"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/require"
)

// pgx delivers a PostgreSQL NUMERIC as pgtype.Numeric. Each destination gets
// the number, as it does from the drivers that send its text.
func TestScanPostgresNumeric(t *testing.T) {
	numeric := func(text string) (n pgtype.Numeric) {
		require.NoError(t, n.Scan(text))
		return n
	}
	price := numeric("12345678901234567.89")
	into := func(dest, value any) error { return setFieldFromValue(reflect.ValueOf(dest).Elem(), value) }

	var s string
	require.NoError(t, into(&s, price))
	require.Equal(t, "12345678901234567.89", s)
	require.NoError(t, into(&s, numeric("-0.050")))
	require.Equal(t, "-0.050", s)

	var f float64
	require.NoError(t, into(&f, numeric("19.99")))
	require.InDelta(t, 19.99, f, 0)
	require.NoError(t, into(&f, numeric("NaN")))
	require.True(t, math.IsNaN(f))

	var i int64
	require.NoError(t, into(&i, numeric("9007199254740993")))
	require.Equal(t, int64(9007199254740993), i)
	require.Error(t, into(&i, numeric("1.5")), "a fraction is not cut to fit an integer")

	var p *float64
	require.NoError(t, into(&p, numeric("2.5")))
	require.InDelta(t, 2.5, *p, 0)

	var nf sql.NullFloat64
	require.NoError(t, into(&nf, numeric("2.5")))
	require.Equal(t, sql.NullFloat64{Float64: 2.5, Valid: true}, nf)

	var list []string
	require.NoError(t, into(&list, []any{price, numeric("1")}))
	require.Equal(t, []string{"12345678901234567.89", "1"}, list)

	// The driver's own type and an any keep the value as it came.
	var n pgtype.Numeric
	require.NoError(t, into(&n, price))
	require.Equal(t, price, n)
	var a any
	require.NoError(t, into(&a, price))
	require.Equal(t, price, a)
}
