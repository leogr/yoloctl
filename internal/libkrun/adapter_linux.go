//go:build libkrun && (amd64 || arm64)

package libkrun

import "context"

func (Driver) ResolveImage(ctx context.Context, source string) (string, error) {
	return ResolveImage(ctx, source)
}
