//go:build test

package condition

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// numbered is a dialect with numbered placeholders, so a test can check which
// argument each placeholder takes.
type numbered struct{}

func (numbered) Name() string                    { return "numbered" }
func (numbered) Placeholder(i int) string        { return "$" + strconv.Itoa(i) }
func (numbered) Operator(op string) string       { return strings.ToUpper(op) }
func (numbered) QuoteIdentifier(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }
func (numbered) QuoteString(s string) string     { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

func TestColRendersQuotedReferences(t *testing.T) {
	cases := map[string]string{
		"id":             `"id"`,
		" users.id ":     `"users"."id"`,
		"*":              `*`,
		"users.*":        `"users".*`,
		"db.users.id":    `"db"."users"."id"`,
		`we"ird`:         `"we""ird"`,
		"user`table.id":  "\"user`table\".\"id\"",
		"prénom":         `"prénom"`,
		"col$1":          `"col$1"`,
		"route-stop.id":  `"route-stop"."id"`,
		"t.*.x_is_valid": "", // only the last part may be *
	}
	for name, want := range cases {
		t.Run(name, func(t *testing.T) {
			sql, args, err := Col(name).ToSQL(numbered{}, 7)
			if want == "" {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, want, sql)
			assert.Empty(t, args)
		})
	}
}

func TestColRefusesSQL(t *testing.T) {
	for _, name := range []string{"", " ", "COUNT(*)", "LOWER(email)", "a b", "a,b", "id; DROP TABLE x", "t..id", ".id", "id.", "a\tb", "a\nb", "a\x00b", "a\x7fb", "name AS n"} {
		t.Run(name, func(t *testing.T) {
			_, _, err := Col(name).ToSQL(numbered{}, 1)
			require.Error(t, err)
		})
	}
	_, _, err := Col("LOWER(email)").ToSQL(numbered{}, 1)
	assert.EqualError(t, err, `column "LOWER(email)" is not an identifier: use RawExpr for SQL`)
}

func TestStrictColumnsInEveryCondition(t *testing.T) {
	conds := map[string]Condition{
		"Expr":    NewExpr().Column("LOWER(email)").Op("=").Value("a"),
		"IsNull":  IsNull("COALESCE(a, b)"),
		"In":      NewIn().Column("LOWER(email)").Values("a"),
		"Between": NewBetween().Column("DATE(created_at)").From(1).To(2),
		"ILike":   ILike("LOWER(email)", "%a%"),
		"Like":    Like("a b", "%a%"),
	}
	for name, cond := range conds {
		t.Run(name, func(t *testing.T) {
			_, _, err := cond.ToSQL(numbered{}, 1)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "is not an identifier")
		})
	}
}

func TestColumnRawIsTheExplicitRawPath(t *testing.T) {
	sql, args, err := NewExpr().ColumnRaw("LOWER(email)").Op("=").Value("a@b.c").ToSQL(numbered{}, 3)
	require.NoError(t, err)
	assert.Equal(t, `LOWER(email) = $3`, sql)
	assert.Equal(t, []any{"a@b.c"}, args)

	_, _, err = NewExpr().ColumnRaw("  ").Op("=").Value(1).ToSQL(numbered{}, 1)
	assert.EqualError(t, err, "invalid expression: raw expression cannot be empty")
}

func TestCompareRendersExpressionsOnBothSides(t *testing.T) {
	sql, args, err := Compare(Col("o.session_id"), "=", Col("r.session_id")).ToSQL(numbered{}, 1)
	require.NoError(t, err)
	assert.Equal(t, `"o"."session_id" = "r"."session_id"`, sql)
	assert.Empty(t, args)

	// A left side with its own argument numbers first; the right side continues.
	left := Compare(Param(5), "+", Col("n"))
	sql, args, err = Compare(left, ">", Param("x")).ToSQL(numbered{}, 4)
	require.NoError(t, err)
	assert.Equal(t, `($4 + "n") > $5`, sql)
	assert.Equal(t, []any{5, "x"}, args)

	sql, args, err = Compare(RawExpr("COUNT(*)"), "IS NOT NULL", nil).ToSQL(numbered{}, 1)
	require.NoError(t, err)
	assert.Equal(t, `COUNT(*) IS NOT NULL`, sql)
	assert.Empty(t, args)
}

func TestAsNamesAnExpression(t *testing.T) {
	sql, args, err := As(Param(1), "one").ToSQL(numbered{}, 2)
	require.NoError(t, err)
	assert.Equal(t, `$2 AS "one"`, sql)
	assert.Equal(t, []any{1}, args)

	// An alias is always one quoted name, so any text renders safely, as it
	// did before strict names; only an empty alias and control characters
	// are refused.
	for alias, want := range map[string]string{
		"my total":    `"id" AS "my total"`,
		"a.b":         `"id" AS "a.b"`,
		"Total (EUR)": `"id" AS "Total (EUR)"`,
		`say "hi"`:    `"id" AS "say ""hi"""`,
	} {
		sql, _, err := As(Col("id"), alias).ToSQL(numbered{}, 1)
		require.NoError(t, err, alias)
		assert.Equal(t, want, sql)
	}
	for _, alias := range []string{"", "  ", "a\x00b", "a\nb"} {
		_, _, err := As(Col("id"), alias).ToSQL(numbered{}, 1)
		assert.Error(t, err, alias)
	}
	_, _, err = As(nil, "x").ToSQL(numbered{}, 1)
	assert.Error(t, err)
}

func TestColsAndName(t *testing.T) {
	cols := Cols("a", "t.b")
	require.Len(t, cols, 2)
	assert.Equal(t, "t.b", cols[1].(Column).Name())
}

var placeholder = regexp.MustCompile(`\$(\d+)`)

// TestNumberingInvariant checks every expression constructor, nested ones
// included: the placeholders it renders are contiguous from paramBase, in text
// order, and there is exactly one argument per placeholder, in the same order.
// Constructors added later belong in this table.
func TestNumberingInvariant(t *testing.T) {
	nested := Compare(Compare(Param("a"), "+", Param("b")), "=", Compare(Col("c"), "-", Param("d")))
	exprs := map[string]Expression{
		"Col":              Col("t.c"),
		"Param":            Param(1),
		"RawExpr":          RawExpr("NOW()"),
		"As":               As(Param(1), "x"),
		"Compare":          Compare(Col("a"), "=", Param(2)),
		"Compare nested":   nested,
		"Expr value":       NewExpr().Column("a").Op("=").Value(1),
		"Expr expr value":  NewExpr().Column("a").Op("=").Value(Compare(Param(1), "+", Param(2))),
		"Expr ColumnRaw":   NewExpr().ColumnRaw("COUNT(*)").Op(">").Value(3),
		"In":               NewIn().Column("a").Values(1, 2, 3),
		"Between":          NewBetween().Column("a").From(1).To(2),
		"ILike":            ILike("a", "%x%"),
		"And":              NewAnd().Conditions(NewExpr().Column("a").Op("=").Value(1), Compare(Param(2), "<", Param(3))),
		"Or":               NewOr().Conditions(NewExpr().Column("a").Op("=").Value(1), NewExpr().Column("b").Op("=").Value(2)),
		"Not":              NewNot().Condition(Compare(Param(1), "=", Param(2))),
		"IsNull":           IsNull("a"),
		"As over nested":   As(nested, "n"),
		"Compare raw left": Compare(RawExpr("SUM(x)"), ">", Param(9)),
	}
	for name, expr := range exprs {
		for _, base := range []int{1, 5} {
			t.Run(fmt.Sprintf("%s from %d", name, base), func(t *testing.T) {
				sql, args, err := expr.ToSQL(numbered{}, base)
				require.NoError(t, err)
				found := placeholder.FindAllStringSubmatch(sql, -1)
				require.Len(t, args, len(found), sql)
				for i, m := range found {
					assert.Equal(t, strconv.Itoa(base+i), m[1], sql)
				}
			})
		}
	}
}

// A compound operand keeps its meaning inside another expression: it is
// parenthesised, as And does with its parts. Columns, parameters and raw
// fragments stay bare, so plain comparisons render as before.
func TestCompoundOperandsAreParenthesised(t *testing.T) {
	or := NewOr().Conditions(NewExpr().Column("a").Op("=").Value(1), NewExpr().Column("b").Op("=").Value(1))
	cases := map[string]struct {
		expr Expression
		want string
	}{
		"right arithmetic": {Compare(Col("v"), "-", Compare(Col("w"), "-", Param(1))), `"v" - ("w" - $1)`},
		"left arithmetic":  {Compare(Compare(Col("v"), "+", Param(1)), "*", Param(2)), `("v" + $1) * $2`},
		"or as operand":    {Compare(Col("ok"), "=", or), `"ok" = (("a" = $1) OR ("b" = $2))`},
		"not as operand":   {Compare(Col("ok"), "=", NewNot().Condition(IsNull("x"))), `"ok" = (NOT ("x" IS NULL))`},
		"in as operand":    {Compare(Col("ok"), "=", In("x", 1, 2)), `"ok" = ("x" IN ($1, $2))`},
		"bare column":      {Compare(Col("a"), "=", Col("b")), `"a" = "b"`},
		"bare param":       {Compare(Col("a"), ">", Param(1)), `"a" > $1`},
		"bare raw":         {NewExpr().ColumnRaw("COUNT(*)").Op(">").Value(RawExpr("0")), `COUNT(*) > 0`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			sql, _, err := tc.expr.ToSQL(numbered{}, 1)
			require.NoError(t, err)
			assert.Equal(t, tc.want, sql)
		})
	}
}

// In and Between take expressions as values like Expr does: an expression
// renders in place, numbered in order with the bound values around it.
func TestInAndBetweenRenderExpressionValues(t *testing.T) {
	cases := map[string]struct {
		expr Expression
		want string
		args []any
	}{
		"in raw and value": {
			In("name", RawExpr("upper('bob')"), "x", Compare(Col("a"), "+", Param(2))),
			`"name" IN (upper('bob'), $5, ("a" + $6))`,
			[]any{"x", 2},
		},
		"not in column": {NotIn("a", Col("b")), `"a" NOT IN ("b")`, nil},
		"between raw and column": {
			NewBetween().Column("ts").From(RawExpr("now()")).To(Col("x")),
			`"ts" BETWEEN now() AND "x"`, nil,
		},
		"between value and expression": {
			NewBetween().Column("n").From(1).To(Compare(Col("m"), "+", Param(2))),
			`"n" BETWEEN $5 AND ("m" + $6)`,
			[]any{1, 2},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			sql, args, err := tc.expr.ToSQL(numbered{}, 5)
			require.NoError(t, err)
			assert.Equal(t, tc.want, sql)
			assert.Equal(t, tc.args, args)
		})
	}
}

// A typed nil condition is an error, never a panic: the manager renders
// queries in worker goroutines without recover, so a panic would end the
// process.
func TestTypedNilConditionsAreErrors(t *testing.T) {
	var (
		expr *Expr
		and  *And
		not  *Not
		in   *InCondition
		btw  *Between
	)
	for name, e := range map[string]Expression{"Expr": expr, "And": and, "Not": not, "In": in, "Between": btw} {
		t.Run(name, func(t *testing.T) {
			require.NotPanics(t, func() {
				_, _, err := e.ToSQL(numbered{}, 1)
				require.Error(t, err)
			})
		})
	}
	t.Run("as a value", func(t *testing.T) {
		require.NotPanics(t, func() {
			_, _, err := NewExpr().Column("a").Op("=").Value(expr).ToSQL(numbered{}, 1)
			require.Error(t, err)
		})
	})
}

// anyOf is a caller's own expression: ANY($n) with one argument.
type anyOf struct{ values []int }

func (a anyOf) ToSQL(dialect SQLDialect, paramBase int) (string, []any, error) {
	return "ANY(" + dialect.Placeholder(paramBase) + ")", []any{a.values}, nil
}

// An expression type vessel does not know is rendered as written, like
// RawExpr: only vessel's own compound conditions are parenthesised, since
// wrapping ANY(...) or a subquery changes its meaning.
func TestCallerExpressionsStayBare(t *testing.T) {
	sql, _, err := Compare(Col("a"), "=", anyOf{[]int{1, 2}}).ToSQL(numbered{}, 1)
	require.NoError(t, err)
	assert.Equal(t, `"a" = ANY($1)`, sql)

	sql, _, err = In("id", anyOf{}).ToSQL(numbered{}, 1)
	require.NoError(t, err)
	assert.Equal(t, `"id" IN (ANY($1))`, sql)

	sql, _, err = Compare(Col("ok"), "=", Like("name", "a%")).ToSQL(numbered{}, 1)
	require.NoError(t, err)
	assert.Equal(t, `"ok" = ("name" LIKE $1)`, sql)
}

func TestUUIDBindsCanonicalLowercase(t *testing.T) {
	for _, in := range []string{
		"6F9619FF-8B86-D011-B42D-00C04FC964FF",
		" 6f9619ff-8b86-d011-b42d-00c04fc964ff ",
		"{6f9619ff-8b86-d011-b42d-00c04fc964ff}",
	} {
		sql, args, err := UUID(in).ToSQL(numbered{}, 3)
		require.NoError(t, err, in)
		assert.Equal(t, "$3", sql)
		assert.Equal(t, []any{"6f9619ff-8b86-d011-b42d-00c04fc964ff"}, args)
	}
}

// A malformed UUID fails when the query is built, before any database sees
// it, and the error never repeats the value: it may be a client's input.
func TestUUIDRefusesMalformedWithoutEchoingIt(t *testing.T) {
	for _, in := range []string{"", "abc", "6f9619ff-8b86-d011-b42d-00c04fc964fg", "secret-token-value", "[6f9619ff-8b86-d011-b42d-00c04fc964ff]"} {
		_, _, err := Compare(Col("id"), "=", UUID(in)).ToSQL(numbered{}, 1)
		require.ErrorIs(t, err, ErrInvalidUUID, in)
		if in != "" {
			assert.NotContains(t, err.Error(), in)
		}
	}
}

func TestMissingNestedCondition(t *testing.T) {
	for name, expr := range map[string]Expression{
		"not": NewNot(),
		"and": NewAnd().Conditions(nil),
		"or":  NewOr().Conditions(nil),
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := As(expr, "valid").ToSQL(numbered{}, 1)
			require.ErrorIs(t, err, errNilCondition)
		})
	}
}
