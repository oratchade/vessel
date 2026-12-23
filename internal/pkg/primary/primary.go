// Package primary keeps the statements of one operation on one database, for a
// read that must see what its caller has just written.
package primary

import (
	"context"
	"sync"
)

// Entries keeps a separate writer for each manager sharing the context.
type Entries struct {
	sync.Mutex
	ByManager map[any]any
}

type key struct{}

// Pin makes the statements run one after the other with ctx go to the
// read-write entry the first of them is given.
func Pin(ctx context.Context) context.Context {
	return context.WithValue(ctx, key{}, &Entries{ByManager: make(map[any]any)})
}

// Pinned returns where the entries of a ctx from Pin are kept, nil for another ctx.
func Pinned(ctx context.Context) *Entries {
	entry, _ := ctx.Value(key{}).(*Entries)
	return entry
}
