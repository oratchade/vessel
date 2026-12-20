package v1

import (
	"database/sql/driver"
	"fmt"
	"strings"
	"sync"

	"modernc.org/sqlite"
)

// registerSQLiteFunctions registers, once per process, the functions vessel
// renders on SQLite: vessel_lower and vessel_upper, Unicode-aware where
// SQLite's own lower() and upper() fold ASCII only. The driver registers a
// function for every connection it opens afterwards, and refuses a second
// registration of the same name.
var registerSQLiteFunctions = sync.OnceValue(func() error {
	for name, fold := range map[string]func(string) string{
		"vessel_lower": strings.ToLower,
		"vessel_upper": strings.ToUpper,
	} {
		if err := sqlite.RegisterDeterministicScalarFunction(name, 1, foldText(name, fold)); err != nil {
			return fmt.Errorf("register %s: %w", name, err)
		}
	}
	return nil
})

// foldText applies fold to text and keeps NULL. Any other value is an error
// rather than a guess at the text SQLite would have made of it.
type sqliteScalar = func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error)

func foldText(name string, fold func(string) string) sqliteScalar {
	return func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		switch v := args[0].(type) {
		case nil:
			return nil, nil
		case string:
			return fold(v), nil
		case []byte:
			return fold(string(v)), nil
		default:
			return nil, fmt.Errorf("%s: a %T is not text", name, v)
		}
	}
}
