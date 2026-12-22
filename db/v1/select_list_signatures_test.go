//go:build test

package v1_test

import (
	"reflect"
	"testing"

	v1 "tounilab.com/vessel/db/v1"
	manager "tounilab.com/vessel/manager/v1"
)

// A []string parameter on a query method would be a select list or option
// typed as text again: every such list is []condition.Expression.
func TestQueryMethodsTakeNoStringLists(t *testing.T) {
	stringList := reflect.TypeFor[[]string]()
	for _, typ := range []reflect.Type{reflect.TypeFor[v1.DB](), reflect.TypeFor[*manager.DBManager]()} {
		for i := range typ.NumMethod() {
			m := typ.Method(i)
			for p := range m.Type.NumIn() {
				if m.Type.In(p) == stringList {
					t.Errorf("%s.%s takes a []string at parameter %d", typ, m.Name, p)
				}
			}
		}
	}
}
