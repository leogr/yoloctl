package agentboximage

import (
	"context"

	"github.com/leogr/yoloctl/internal/modelcatalog"
)

type RuntimeImage struct {
	Reference string
	Models    *modelcatalog.PreparedModels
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
