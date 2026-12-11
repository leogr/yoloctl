package agentboximage

import (
	"context"
	"errors"
)

// RequirePreparedImage consumes the enclosing controller's retained image
// preparation. Native launch must never fall back to building, pulling or
// selecting a mutable image while holding mutation admission or after holder
// teardown. The image pin remains owned by the enclosing controller request.
func RequirePreparedImage(ctx context.Context, c Client, base string, candidates []string, opts Options) (string, error) {
	image, err := RequirePreparedRuntimeImage(ctx, base, candidates, opts)
	return image.Reference, err
}

func RequirePreparedRuntimeImage(ctx context.Context, base string, candidates []string, opts Options) (RuntimeImage, error) {
	if err := ctx.Err(); err != nil {
		return RuntimeImage{}, err
	}
	image, handled, err := preparedImage(ctx, base, candidates, opts)
	if err != nil {
		return RuntimeImage{}, err
	}
	if !handled || image.Reference == "" {
		return RuntimeImage{}, errors.New("native launch requires the controller's retained prepared image; no build/pull fallback")
	}
	return image, nil
}
