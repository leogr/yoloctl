package agentboximage

import (
	"context"

	"github.com/leogr/yoloctl/internal/modelcatalog"
)

type RuntimeImage struct {
	Reference  string
	Models     *modelcatalog.PreparedModels
	ModelError string
}

type preparedImageKey struct{}
type PreparedImageFunc func(context.Context, PreparedContext) (RuntimeImage, bool, error)

// WithPreparedImage installs only trusted worker state, never public argv.
func WithPreparedImage(ctx context.Context, f PreparedImageFunc) context.Context {
	return context.WithValue(ctx, preparedImageKey{}, f)
}

func preparedImage(ctx context.Context, base string, candidates []string, opts Options) (RuntimeImage, bool, error) {
	f, _ := ctx.Value(preparedImageKey{}).(PreparedImageFunc)
	if f == nil {
		return RuntimeImage{}, false, nil
	}
	p, err := PrepareComposed(ctx, base, candidates, opts)
	if err != nil {
		return RuntimeImage{}, true, err
	}
	return f(ctx, p)
}

type imagePreviewKey struct{}

// WithImagePreview permits consumption of the pinned selection without
// publishing its desired image alias.
func WithImagePreview(ctx context.Context) context.Context {
	return context.WithValue(ctx, imagePreviewKey{}, true)
}

func IsImagePreview(ctx context.Context) bool {
	preview, _ := ctx.Value(imagePreviewKey{}).(bool)
	return preview
}
