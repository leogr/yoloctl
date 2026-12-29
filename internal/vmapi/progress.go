package vmapi

import (
	"context"
	"io"
)

type progressContextKey struct{}

// WithProgress routes lifecycle launcher diagnostics to the current operation.
// Explicit command stdout consumers remain authoritative.
func WithProgress(ctx context.Context, w io.Writer) context.Context {
	return context.WithValue(ctx, progressContextKey{}, w)
}

// Progress returns the current operation's detail writer, if any.
func Progress(ctx context.Context) io.Writer {
	w, _ := ctx.Value(progressContextKey{}).(io.Writer)
	return w
}
