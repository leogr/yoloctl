package controller

import (
	"context"

	cd "github.com/containerd/containerd/v2/client"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/leogr/yoloctl/internal/spaceenv"
	bk "github.com/moby/buildkit/client"
)

func NewNativeImageBackend(ctx context.Context) (*NativeImageBackend, error) {
	c, err := cd.New("/run/containerd/containerd.sock", cd.WithDefaultNamespace("default"))
	if err != nil {
		return nil, err
	}
	b := &NativeImageBackend{Containerd: c, newBuilder: func(ctx context.Context) (*bk.Client, error) {
		return newBuildkitConnection(ctx, "unix:///run/buildkit/buildkitd.sock")
	}}
	if spaceenv.Native() {
		if root, err := layout.CacheRoot(); err == nil {
			b.modelSelections = modelcatalog.Registry{Root: root}.RestoreSelections(ctx)
		}
	}
	return b, nil
}
