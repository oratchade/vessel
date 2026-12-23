package condition

import (
	"fmt"
	"strings"
)

// Incoming is a column of the row an upsert tried to insert, for the values
// and the condition of its update: `excluded.col`, or `VALUES(col)` on MySQL.
// The existing row's columns are qualified with the table's name.
//
//	DoUpdateSet(map[string]any{
//	    "hits":    cdt.Compare(cdt.Col("counters.hits"), "+", cdt.Incoming("hits")),
//	    "seen_at": cdt.Greatest(cdt.Col("counters.seen_at"), cdt.Incoming("seen_at")),
//	})
func Incoming(column string) Expression { return incoming(strings.TrimSpace(column)) }

type incoming string

func (i incoming) ToSQL(dialect SQLDialect, _ int) (string, []any, error) {
	if !ScopeOf(dialect).Upsert {
		return "", nil, fmt.Errorf("incoming column %q has a meaning only in the update of an upsert", string(i))
	}
	if err := validIdentifier(string(i)); err != nil {
		return "", nil, err
	}
	if strings.ContainsAny(string(i), ".*") {
		return "", nil, fmt.Errorf("incoming column %q must be a plain column name", string(i))
	}
	if record := ScopeOf(dialect).Column; record != nil {
		record("excluded." + string(i)) // a subquery holding it refers to the row
	}
	quoted := dialect.QuoteIdentifier(string(i))
	if dialect.Name() == DialectMySQL {
		return "VALUES(" + quoted + ")", nil, nil
	}
	return "excluded." + quoted, nil, nil
}
