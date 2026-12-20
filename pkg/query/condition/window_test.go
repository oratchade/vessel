//go:build test

package condition

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOverRendersTheWindow(t *testing.T) {
	d := named{name: DialectPostgres}
	w := NewWindow().PartitionBy(Col("s")).OrderBy(Col("t"), "desc").OrderBy(Compare(Col("u"), "+", 1), "")
	for want, expr := range map[string]Expression{
		`ROW_NUMBER() OVER (PARTITION BY "s" ORDER BY "t" DESC, "u" + $2 ASC)`:       Over(RowNumber(), w),
		`LAG("lat") OVER (PARTITION BY "s" ORDER BY "t" DESC, "u" + $2 ASC)`:         Over(Lag(Col("lat")), w),
		`FIRST_VALUE("lat") OVER (PARTITION BY "s" ORDER BY "t" DESC, "u" + $2 ASC)`: Over(FirstValue(Col("lat")), w),
		`SUM("km") OVER (PARTITION BY "s")`:                                          Over(Sum(Col("km")), NewWindow().PartitionBy(Col("s"))),
		`COUNT(*) OVER ()`:                                                           Over(Count(Col("*")), NewWindow()),
		`COUNT(*) OVER (ORDER BY "t" ASC)`:                                           Over(RawExpr("COUNT(*)"), NewWindow().OrderBy(Col("t"), "ASC")),
	} {
		sql, _, err := expr.ToSQL(d, 2)
		require.NoError(t, err, want)
		assert.Equal(t, want, sql)
	}

	// Arguments follow the text: the function's, then the window's.
	sql, args, err := Over(Lag(Compare(Col("a"), "*", 2)), NewWindow().PartitionBy(Compare(Col("s"), "%", 3)).
		OrderBy(Col("t"), "ASC")).ToSQL(d, 1)
	require.NoError(t, err)
	assert.Equal(t, `LAG("a" * $1) OVER (PARTITION BY "s" % $2 ORDER BY "t" ASC)`, sql)
	assert.Equal(t, []any{2, 3}, args)
}

// The window is a value: deriving one leaves the original as it was.
func TestWindowIsAValue(t *testing.T) {
	base := NewWindow().PartitionBy(Col("s"))
	_ = base.OrderBy(Col("t"), "ASC")
	sql, _, err := Over(Sum(Col("km")), base).ToSQL(named{name: DialectPostgres}, 1)
	require.NoError(t, err)
	assert.Equal(t, `SUM("km") OVER (PARTITION BY "s")`, sql)
}

func TestOverRefusals(t *testing.T) {
	d := named{name: DialectPostgres}
	ordered := NewWindow().OrderBy(Col("t"), "ASC")
	_, _, err := Over(RowNumber(), NewWindow().PartitionBy(Col("s"))).ToSQL(d, 1)
	require.ErrorContains(t, err, "row_number needs the window ordered")
	_, _, err = Over(CountDistinct(Col("a")), ordered).ToSQL(d, 1)
	require.True(t, errors.Is(err, ErrUnsupportedFeature), "got %v", err)
	_, _, err = Over(StringAgg(Col("a"), ","), ordered).ToSQL(d, 1)
	require.ErrorContains(t, err, "is not a window or aggregate function")
	_, _, err = Over(Col("a"), ordered).ToSQL(d, 1)
	require.ErrorContains(t, err, "is not a window or aggregate function")
	_, _, err = Over(nil, ordered).ToSQL(d, 1)
	require.ErrorIs(t, err, errNilCondition)
	for _, fn := range []Expression{Lag(nil), Lead(nil), FirstValue(nil)} {
		_, _, err = Over(fn, ordered).ToSQL(d, 1)
		require.ErrorIs(t, err, errNilCondition, "%#v", fn)
	}
	_, _, err = Over(RowNumber(), NewWindow().OrderBy(Col("t"), "sideways")).ToSQL(d, 1)
	require.ErrorContains(t, err, `direction "sideways" is not ASC or DESC`)
	_, _, err = Over(Sum(Col("a")), NewWindow().PartitionBy(nil)).ToSQL(d, 1)
	require.ErrorIs(t, err, errNilCondition)
}
