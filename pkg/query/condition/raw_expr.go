package condition

import (
	"fmt"
	"strings"
)

// RawExpr is a trusted SQL expression in a value position, such as NOW() or
// counter + 1. It is rendered inline instead of being bound as a parameter.
//
// The SQL fragment is caller-owned and is not quoted or parameterized. Only pass
// trusted, allowlisted SQL syntax here; never route user input into it.
type RawExpr string

// ToSQL renders the fragment as written, with no arguments. An empty or
// blank fragment is an error.
func (r RawExpr) ToSQL(SQLDialect, int) (string, []any, error) {
	sql := strings.TrimSpace(string(r))
	if sql == "" {
		return "", nil, fmt.Errorf("raw expression cannot be empty")
	}
	return sql, nil, nil
}
