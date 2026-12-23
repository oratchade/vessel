package condition

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"tounilab.com/vessel/internal/pkg/scope"
)

// JSON binds v, marshaled with encoding/json, as a JSON value for a JSON
// column: jsonb on PostgreSQL (a json column accepts it too), JSON on MySQL,
// text on SQLite and MSSQL. A value json.Marshal refuses fails when the query
// is built.
//
//	ins.Values(map[string]any{"metadata": cdt.JSON(meta)})
func JSON(v any) Expression {
	b, err := json.Marshal(v)
	if err != nil {
		return failed{err: fmt.Errorf("condition.JSON: %w", err)}
	}
	return jsonValue{text: string(b)}
}

type jsonValue struct{ text string }

func (j jsonValue) ToSQL(dialect SQLDialect, paramBase int) (string, []any, error) {
	p := dialect.Placeholder(paramBase)
	switch dialect.Name() {
	case DialectPostgres:
		p = "CAST(" + p + " AS JSONB)"
	case DialectMySQL:
		p = "CAST(" + p + " AS JSON)"
	case DialectSQLite, DialectMSSQL:
		// The JSON document is stored as text.
	default:
		return "", nil, fmt.Errorf("%s JSON: %w", dialect.Name(), ErrUnsupportedFeature)
	}
	return p, []any{j.text}, nil
}

// JSONText reads the value at a path in a JSON document as text: a string as
// itself, a number or boolean as its JSON text, and SQL NULL for a JSON null
// or a missing path, on every database. Each segment is a key, made of
// letters, digits and underscores and not starting with a digit, or an int
// array index; the path is written into the SQL.
//
// MSSQL needs a scalar subquery to read strings of arbitrary length, so
// aggregates and GROUP BY containing JSONText return ErrUnsupportedFeature.
// Read scalars with it. An object or array reads as JSON text whose spacing
// differs by database, and as NULL on MSSQL. A decimal's text can differ too, so compare numbers
// through Cast.
//
//	cdt.Compare(cdt.JSONText(cdt.Col("metadata"), "kind"), "=", "site")
func JSONText(doc Expression, path ...any) Expression { return jsonText{doc: doc, path: path} }

// WithoutSubqueries marks expressions inside aggregates and grouping keys,
// where SQL Server forbids the subquery needed for long JSON scalars.
func WithoutSubqueries(d SQLDialect) SQLDialect {
	noteAggregate(d)
	if d.Name() == DialectMSSQL {
		return WithScope(d, func(s *scope.Scope) { s.NoSubqueries = true })
	}
	return d
}

func noteAggregate(d SQLDialect) {
	if note := ScopeOf(d).Aggregate; note != nil {
		note()
	}
}

type jsonText struct {
	doc  Expression
	path []any
}

func (j jsonText) ToSQL(dialect SQLDialect, paramBase int) (string, []any, error) {
	if j.doc == nil {
		return "", nil, fmt.Errorf("json text: %w", errNilCondition)
	}
	pgPath, sqlPath, err := jsonPaths(j.path)
	if err != nil {
		return "", nil, err
	}
	x, args, err := j.doc.ToSQL(dialect, paramBase)
	if err != nil {
		return "", nil, fmt.Errorf("json text: %w", err)
	}
	switch dialect.Name() {
	case DialectPostgres:
		return "(" + operand(j.doc, x) + pgPath + ")", args, nil
	case DialectMSSQL:
		if ScopeOf(dialect).NoSubqueries {
			return "", nil, fmt.Errorf("mssql JSONText in an aggregate or GROUP BY: %w", ErrUnsupportedFeature)
		}
		// JSON_VALUE silently loses scalars beyond 4000 characters. Wrap
		// the document once so OPENJSON also reads a root array as one row.
		return "(SELECT [v] FROM OPENJSON(N'[' + CAST(" + x +
			" AS NVARCHAR(MAX)) + N']') WITH ([v] NVARCHAR(MAX) '" + sqlPath + "'))", args, nil
	case DialectMySQL:
		return mysqlJSONText(x, sqlPath, args)
	case DialectSQLite:
		// json_extract turns true and false into 1 and 0.
		return "CASE json_type(" + x + ", '" + sqlPath + "') WHEN 'true' THEN 'true' WHEN 'false' THEN 'false' " +
			"ELSE CAST(json_extract(" + x + ", '" + sqlPath + "') AS TEXT) END", append(args, args...), nil
	}
	return "", nil, fmt.Errorf("%s cannot read a JSON path: %w", dialect.Name(), ErrUnsupportedFeature)
}

// MySQL auto-wraps an object or scalar when an index is requested.
// Require an array at every indexed step, repeating its arguments in order.
func mysqlJSONText(x, path string, args []any) (string, []any, error) {
	var b strings.Builder
	var values []any
	b.WriteString("CASE ")
	for i, r := range path {
		if r == '[' {
			b.WriteString("WHEN JSON_TYPE(JSON_EXTRACT(" + x + ", '" + path[:i] + "')) <> 'ARRAY' THEN NULL ")
			values = append(values, args...)
		}
	}
	extract := "JSON_EXTRACT(" + x + ", '" + path + "')"
	b.WriteString("WHEN JSON_TYPE(" + extract + ") = 'NULL' THEN NULL ELSE JSON_UNQUOTE(" + extract + ") END")
	values = append(values, args...)
	return b.String(), append(values, args...), nil
}

// Typed PostgreSQL operators distinguish array index 0 from the key "0".
func jsonPaths(path []any) (string, string, error) {
	if len(path) == 0 {
		return "", "", fmt.Errorf("json text: the path is empty")
	}
	pg := make([]string, len(path))
	sql := "$"
	for i, segment := range path {
		op := " -> "
		if i == len(path)-1 {
			op = " ->> "
		}
		switch s := segment.(type) {
		case string:
			if !jsonKey(s) {
				return "", "", fmt.Errorf("json text: path segment %d is not a key of letters, digits, underscores", i)
			}
			pg[i], sql = op+"'"+s+"'", sql+"."+s
		case int:
			if s < 0 {
				return "", "", fmt.Errorf("json text: path segment %d is a negative index", i)
			}
			pg[i], sql = op+strconv.Itoa(s), sql+"["+strconv.Itoa(s)+"]"
		default:
			return "", "", fmt.Errorf("json text: path segment %d is a %T, not a key or an int index", i, segment)
		}
	}
	return strings.Join(pg, ""), sql, nil
}

func jsonKey(s string) bool {
	if s == "" || s[0] >= '0' && s[0] <= '9' {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool {
		return r != '_' && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9')
	})
}
