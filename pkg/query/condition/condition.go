package condition

//go:generate mockgen -source=condition.go -destination=condition_mocks.go -package=condition

// Condition represents a composable SQL condition expression that can be
// converted to a parameterized SQL fragment for a specific dialect.
//
// A condition is a boolean Expression: the name documents where a predicate
// is expected, and any Condition is accepted wherever an Expression is.
type Condition = Expression

// SQLDialect defines the dialect-specific behaviors required by the query
// builder: placeholder formatting, operator mapping and quoting rules.
type SQLDialect interface {
	// Name reports the dialect: DialectPostgres, DialectMySQL, DialectSQLite or DialectMSSQL.
	Name() string
	Placeholder(index int) string
	Operator(op string) string
	// QuoteIdentifier quotes value as one identifier, escaping the dialect's
	// own quote character inside it (`"` doubled, `]` as `]]`). Names and
	// aliases rely on it: an alias may hold any text but control characters.
	QuoteIdentifier(value string) string
	QuoteString(value string) string
}

/*
	conditions := And{
	    Expr{"age", ">", 30},
	    Or{
	        Expr{"status", "=", "active"},
	        Expr{"status", "=", "pending"},
	    },
	    Not{
	        Cond: Expr{"deleted_at", strings.ToUpper(query.IsNotNull), nil},
	    },
		In{
			column:   "id",
			operator: strings.ToUpper(query.In),
			values:   []any{1, 2, 3},
		},
		Between{
			column:    "created_at",
			operator:  strings.ToUpper(query.Between),
			from:      "2023-01-01",
			to:        "2023-12-31",
		},
	}
*/
