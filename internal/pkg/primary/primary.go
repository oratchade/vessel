// Package primary marks the reads that must see what their caller has just
// written, which a replica may not have yet.
package primary

import "context"

type key struct{}

// Read marks the reads made with ctx.
func Read(ctx context.Context) context.Context { return context.WithValue(ctx, key{}, true) }

// IsRead tells whether ctx was marked by Read.
func IsRead(ctx context.Context) bool { return ctx.Value(key{}) != nil }
