//go:build libkrun && arm64

package libkrun

import "context"

// Selection installs media before the bootstrap is saved. Check the same
// private socket paths as Start and Helper before creating the image store.
func (Driver) ResolveImage(ctx context.Context, source string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := hostReady(); err != nil {
		return "", err
	}
	return ResolveImage(ctx, source)
}
