package sqldialect

import (
	"strings"

	"tounilab.com/vessel/internal/pkg/operator"
	"tounilab.com/vessel/pkg/query/condition"
	"tounilab.com/vessel/pkg/query/definition"
	"tounilab.com/vessel/pkg/query/options"
)

// MySQLDialect implements SQL dialect behavior used by MySQL and SQLite.
// It provides placeholder syntax, quoting and operator mappings for those engines.
type MySQLDialect struct{}

// Name reports the dialect.
func (d MySQLDialect) Name() string { return condition.DialectMySQL }

func (d MySQLDialect) Placeholder(_ int) string {
	return "?"
}

// reason: this function is complex by design and refactoring would reduce clarity
//
//nolint:cyclop
func (d MySQLDialect) Operator(op string) string {
	switch strings.ToLower(op) {
	case operator.As:
		return "AS"
	case operator.Equal:
		return "="
	case operator.NotEqual:
		return "!="
	case operator.LowerThan:
		return "<"
	case operator.LowerThanOrEqual:
		return "<="
	case operator.GreaterThan:
		return ">"
	case operator.GreaterThanOrEqual:
		return ">="
	case operator.Returning:
		return ""
	case operator.InsensitiveCaseLike:
		return strings.ToUpper(operator.Like) // MySQL does not have a case-insensitive LIKE, so we use LIKE
	case operator.Distinct:
		// MySQL does not support IS DISTINCT FROM, but we can emulate it
		return strings.ToUpper(operator.IsDistinctFrom)
	case operator.NotDistinct:
		return "" // MySQL does not support IS NOT DISTINCT FROM (no NULL-safe not-equal)
	case operator.Contains, operator.Contained, operator.Overlaps:
		return strings.ToUpper(operator.Like) // MySQL does not support @> like Postgres, so we use LIKE
	case operator.Regex:
		return "REGEXP"
	case operator.NotRegex:
		return "NOT REGEXP"
	case operator.InsensitiveCaseRegex:
		return "REGEXP" // MySQL does not have a case-insensitive regex operator, so we use REGEXP
	case operator.NotInsensitiveCaseRegex:
		return "NOT REGEXP"
	default:
		return strings.ToUpper(op)
	}
}

func (d MySQLDialect) QuoteIdentifier(value string) string {
	return "`" + strings.ReplaceAll(value, "`", "``") + "`"
}

func (d MySQLDialect) QuoteString(value string) string {
	// MySQL reads a backslash in a literal as an escape unless the server runs
	// with NO_BACKSLASH_ESCAPES, so `\'` would end the literal. Backslashes are
	// doubled first; under NO_BACKSLASH_ESCAPES the value then reads back with
	// its backslashes doubled, but still cannot leave the literal. This holds
	// for a UTF-8 connection only: in gbk, big5 or sjis a backslash byte can
	// end a multibyte character, and doubling it byte by byte leaves one free.
	return "'" + strings.ReplaceAll(strings.ReplaceAll(value, `\`, `\\`), "'", "''") + "'"
}

func (d MySQLDialect) SupportedOptions(
	queryType definition.QueryType,
	opts *options.QueryOptions,
	paramBase int,
) (string, []any, error) {
	return SupportedOptions(d, queryType, opts, paramBase)
}

func (d MySQLDialect) Capabilities() Capabilities {
	return Capabilities{
		SelectPagination:       true,
		MutationOrderLimit:     true,
		Upsert:                 true,
		JoinedUpdate:           true,
		JoinedDelete:           true,
		MutationOrderLimitName: "MySQL",
	}
}
