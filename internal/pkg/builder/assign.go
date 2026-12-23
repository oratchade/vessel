package builder

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"tounilab.com/vessel/internal/pkg/scope"
	cdt "tounilab.com/vessel/pkg/query/condition"
)

// assignment is one rendered "column = value" of a SET clause.
type assignment struct {
	column string
	sql    string
	args   []any
	reads  map[string]bool // columns of the changed table in the value, lower case
}

// assignments renders the SET list of an UPDATE or upsert of table.
type assignments struct {
	dialect cdt.SQLDialect
	table   string
	list    []assignment
}

// add appends one assignment per column of data in sorted order, numbering
// placeholders from paramBase. Each target is written after prefix.
func (a *assignments) add(prefix string, data map[string]any, paramBase int) error {
	for _, col := range slices.Sorted(maps.Keys(data)) {
		reads := map[string]bool{}
		dialect := cdt.WithScope(a.dialect, func(s *scope.Scope) {
			s.Column = func(name string) { a.read(reads, name) }
			s.Raw = func(sql string) { a.readRaw(reads, sql) }
		})
		sql, args, err := bindValue(dialect, data[col], paramBase)
		if err != nil {
			return fmt.Errorf("column %q: %w", col, err)
		}
		a.list = append(a.list, assignment{col, prefix + a.dialect.QuoteIdentifier(col) + " = " + sql, args, reads})
		paramBase += len(args)
	}
	return nil
}

// read notes a column of the changed table. A name without a qualifier may be
// one, so it counts.
func (a *assignments) read(reads map[string]bool, name string) {
	column := name
	if dot := strings.LastIndex(name, "."); dot >= 0 {
		if !strings.EqualFold(name[:dot], a.table) {
			return
		}
		column = name[dot+1:]
	}
	reads[strings.ToLower(column)] = true
}

// MySQL identifiers. The double quotes are those of its ANSI_QUOTES mode.
const (
	quotedRawName = `\x60(?:[^\x60]|\x60\x60)+\x60|"(?:[^"]|"")+"`
	bareRawName   = `[a-zA-Z0-9_$\x{80}-\x{FFFF}]+`
	rawIdentifier = quotedRawName + `|` + bareRawName
)

var (
	anyBareName     = regexp.MustCompile(bareRawName)
	quotedNameFirst = regexp.MustCompile(`^(?:` + quotedRawName + `)`)
)

// nameInRaw matches a name in raw SQL, quoted or not, with its qualifier.
var nameInRaw = regexp.MustCompile(
	`(?:(` + rawIdentifier + `)\s*\.\s*)?(` + rawIdentifier + `)`,
)

// Match quoted names before stripping text and incoming values. Either can
// contain the punctuation of the other.
var rawPart = regexp.MustCompile(
	`(` + quotedRawName + `)|'[^']*'|(?i)\bVALUES\s*\((?:` + quotedRawName + `|[^()'\x60])*\)`,
)

// mayHideQuote matches what can hold a quote that begins or ends no text.
var mayHideQuote = regexp.MustCompile(`[\\"#]|--|/\*`)

// readRaw notes every word of raw SQL that may be a column of the changed
// table, keywords included: at worst two columns that do not read each other
// are refused, never assigned a wrong value. Text is left out only where no
// escape, comment or other quote can hide where it ends. Elsewhere every word
// counts, and every name that any of the quotes may begin.
func (a *assignments) readRaw(reads map[string]bool, sql string) {
	if mayHideQuote.MatchString(sql) {
		for i := range sql {
			reads[strings.ToLower(rawName(quotedNameFirst.FindString(sql[i:])))] = true
		}
		for _, name := range anyBareName.FindAllString(sql, -1) {
			reads[strings.ToLower(name)] = true
		}
		return
	}
	sql = rawPart.ReplaceAllString(sql, " $1 ")
	for _, m := range nameInRaw.FindAllStringSubmatch(sql, -1) {
		if m[1] == "" || strings.EqualFold(rawName(m[1]), a.table) {
			reads[strings.ToLower(rawName(m[2]))] = true
		}
	}
}

// rawName decodes one identifier already separated from its qualifier.
func rawName(token string) string {
	if token == "" || (token[0] != '`' && token[0] != '"') {
		return token
	}
	return strings.ReplaceAll(token[1:len(token)-1], token[:1]+token[:1], token[:1])
}

// sql joins the list. MySQL assigns from left to right, and a value sees the
// columns already assigned; every other database computes all values from the
// old row. So on MySQL a column is assigned after the values that read it.
func (a *assignments) sql() (string, []any, error) {
	list := a.list
	if isMySQLDialect(a.dialect) {
		var err error
		if list, err = oldRowOrder(list); err != nil {
			return "", nil, err
		}
	}
	parts, args := make([]string, len(list)), []any{}
	for i, set := range list {
		parts[i] = set.sql
		args = append(args, set.args...)
	}
	return strings.Join(parts, ", "), args, nil
}

// oldRowOrder orders list so that no value reads a column assigned before it,
// keeping the given order otherwise.
func oldRowOrder(list []assignment) ([]assignment, error) {
	left, ordered := slices.Clone(list), make([]assignment, 0, len(list))
	for len(left) > 0 {
		i := slices.IndexFunc(left, func(set assignment) bool {
			return !slices.ContainsFunc(left, func(other assignment) bool {
				return other.column != set.column && other.reads[strings.ToLower(set.column)]
			})
		})
		if i < 0 {
			return nil, fmt.Errorf(
				"columns %q and others are assigned from each other's old values, which MySQL cannot do "+
					"in one statement: %w", left[0].column, cdt.ErrUnsupportedFeature,
			)
		}
		ordered = append(ordered, left[i])
		left = slices.Delete(left, i, i+1)
	}
	return ordered, nil
}

// bindValue renders value as the placeholder at index, or in place when it is
// a cdt.Expression (a trusted cdt.RawExpr included), numbering that
// expression's own placeholders from index. Callers advance their placeholder
// index by len(args).
func bindValue(dialect cdt.SQLDialect, value any, index int) (string, []any, error) {
	expr, ok := value.(cdt.Expression)
	if !ok {
		return dialect.Placeholder(index), []any{value}, nil
	}
	sql, args, err := expr.ToSQL(dialect, index)
	if err != nil {
		return "", nil, fmt.Errorf("value: %w", err)
	}
	return sql, args, nil
}
