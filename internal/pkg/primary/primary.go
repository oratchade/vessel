// Package primary keeps the statements of one operation on one database, for a
// read that must see what its caller has just written.
package primary

import (
	"context"
	"sync"
)

// Entry protects the first selection when callers share the context.
type Entry struct {
	sync.Mutex
	Value any
}

type key struct{}

// Pin makes the statements run one after the other with ctx go to the
// read-write entry the first of them is given.
func Pin(ctx context.Context) context.Context { return context.WithValue(ctx, key{}, new(Entry)) }

// Pinned returns where the entry of a ctx from Pin is kept, nil for another ctx.
func Pinned(ctx context.Context) *Entry {
	entry, _ := ctx.Value(key{}).(*Entry)
	return entry
}
