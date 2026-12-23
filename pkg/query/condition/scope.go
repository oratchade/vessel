package condition

import "tounilab.com/vessel/internal/pkg/scope"

// scoped is a dialect that also carries where the statement is being rendered.
type scoped struct {
	SQLDialect

	scope scope.Scope
}

// WithScope returns d with its scope changed by change. It is for vessel's own
// builders; a dialect from outside has the zero scope.
func WithScope(d SQLDialect, change func(*scope.Scope)) SQLDialect {
	s := ScopeOf(d)
	change(&s)
	if inner, ok := d.(scoped); ok {
		d = inner.SQLDialect
	}
	return scoped{SQLDialect: d, scope: s}
}

// ScopeOf returns the scope d carries, or the zero scope.
func ScopeOf(d SQLDialect) scope.Scope {
	if s, ok := d.(scoped); ok {
		return s.scope
	}
	return scope.Scope{}
}
