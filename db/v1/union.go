package v1

import (
	"fmt"
	"strings"

	"tounilab.com/vessel/internal/pkg/scope"
	cdt "tounilab.com/vessel/pkg/query/condition"
)

// UnionAll returns the rows of several SELECTs as one that can be filtered,
// ordered and limited as a whole, on the connection or transaction of the
// first. Each member keeps its own order and limit too.
//
//	v1.UnionAll(
//	    fdb.Select("assets", "id").ColumnExpr(cdt.Param("asset"), "kind"),
//	    fdb.Select("sessions", "id").ColumnExpr(cdt.Param("session"), "kind"),
//	).OrderByAsc("id").Limit(50).Get(ctx)
//
// The members need the same number of columns, of matching types; the first
// gives them their names. PostgreSQL reads a nil cdt.Param as text in a member
// with a limit; give it a type with cdt.Cast. The rows come in no particular order without OrderBy.
func UnionAll(first *SelectBuilder, others ...*SelectBuilder) *SelectBuilder {
	return combine(" UNION ALL ", first, others)
}

// Union is UnionAll without duplicate rows, as in SELECT DISTINCT.
func Union(first *SelectBuilder, others ...*SelectBuilder) *SelectBuilder {
	return combine(" UNION ", first, others)
}

func combine(operator string, first *SelectBuilder, others []*SelectBuilder) *SelectBuilder {
	var db DBActions
	members := make([]cdt.Query, 0, 1+len(others))
	for _, member := range append([]*SelectBuilder{first}, others...) {
		if member == nil {
			member = &SelectBuilder{} // reported when the union runs
		}
		if db == nil {
			db = member.db
		}
		members = append(members, member.Subquery())
	}
	return NewFluentDB(db).SelectFrom(union{operator, members}, "vessel_union")
}

// union is several queries joined by one operator. SelectFrom keeps it apart
// from what is around it.
type union struct {
	operator string
	members  []cdt.Query
}

// QuerySQL implements cdt.Query.
func (u union) QuerySQL(dialect cdt.SQLDialect, paramBase int) (string, []any, error) {
	member := cdt.WithScope(dialect, func(s *scope.Scope) { s.UnionMember = true })
	parts := make([]string, len(u.members))
	var args []any
	for i, q := range u.members {
		if i > 0 { // the first names the columns of all
			member = cdt.WithScope(member, func(s *scope.Scope) { s.Named = false })
		}
		sql, memberArgs, err := q.QuerySQL(member, paramBase+len(args))
		if err != nil {
			return "", nil, fmt.Errorf("union member %d: %w", i+1, err)
		}
		parts[i] = sql
		args = append(args, memberArgs...)
	}
	return strings.Join(parts, u.operator), args, nil
}

// ToSQL renders the union as a scalar subquery.
func (u union) ToSQL(dialect cdt.SQLDialect, paramBase int) (string, []any, error) {
	sql, args, err := u.QuerySQL(dialect, paramBase)
	return "(" + sql + ")", args, err
}
