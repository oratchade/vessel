package sqldialect

import (
	"strings"

	"tounilab.com/vessel/pkg/query/condition"
	"tounilab.com/vessel/pkg/query/definition"
	"tounilab.com/vessel/pkg/query/options"
)

// SQLiteDialect implements SQLite SQL dialect behavior.
// SQLite uses question-mark placeholders and backtick-compatible identifier quoting,
// so it reuses the MySQL implementation, apart from string literals, while
// keeping a distinct type for dialect-specific builder decisions.
type SQLiteDialect struct {
	MySQLDialect
}

func (d SQLiteDialect) Capabilities() Capabilities {
	return Capabilities{
		SelectPagination: true,
		JoinedUpdate:     true,
		Upsert:           true,
	}
}

// Name reports the dialect; SQLite shares MySQL's quoting but not its name.
func (d SQLiteDialect) Name() string { return condition.DialectSQLite }

// SupportedOptions renders the clauses as MySQL does, but with this dialect,
// so their expressions see SQLite: MySQL's method would pass itself on.
func (d SQLiteDialect) SupportedOptions(
	queryType definition.QueryType,
	opts *options.QueryOptions,
	paramBase int,
) (string, []any, error) {
	return supportedOptions(d, queryType, opts, paramBase)
}

// QuoteString doubles single quotes only: SQLite, unlike MySQL, gives a
// backslash no meaning inside a literal.
func (d SQLiteDialect) QuoteString(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}
