package v1

import (
	"fmt"

	"tounilab.com/vessel/internal/pkg/builder"
	cdt "tounilab.com/vessel/pkg/query/condition"
)

// subquery is a SELECT frozen by SelectBuilder.Subquery.
type subquery struct{ query builder.Select }

// QuerySQL implements cdt.Query.
func (s subquery) QuerySQL(dialect cdt.SQLDialect, paramBase int) (string, []any, error) {
	if s.query.Table == "" {
		return "", nil, fmt.Errorf("subquery: table not specified")
	}
	if err := validateQueryOptions(s.query.Opts); err != nil {
		return "", nil, fmt.Errorf("subquery: invalid query options: %w", err)
	}
	sql, args, err := s.query.Nested(dialect, paramBase)
	if err != nil {
		return "", nil, fmt.Errorf("subquery: %w", err)
	}
	return sql, args, nil
}

// ToSQL renders the query as a scalar subquery.
func (s subquery) ToSQL(dialect cdt.SQLDialect, paramBase int) (string, []any, error) {
	sql, args, err := s.QuerySQL(dialect, paramBase)
	if err != nil {
		return "", nil, err
	}
	return "(" + sql + ")", args, nil
}
