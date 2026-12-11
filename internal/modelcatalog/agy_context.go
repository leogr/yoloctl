package modelcatalog

import "context"

type agyPublisherKey struct{}

// WithAgyPublisher supplies the private controller publication seam to box
// allocation code. A worker without it leaves the launch on the shared seed.
func WithAgyPublisher(ctx context.Context, publish func(context.Context, AgyInstall) error) context.Context {
	return context.WithValue(ctx, agyPublisherKey{}, publish)
}

func SeedAgyInstallation(ctx context.Context, target AgyInstall, models *PreparedModels) {
	publish, ok := ctx.Value(agyPublisherKey{}).(func(context.Context, AgyInstall) error)
	if !ok || models == nil || models.AgyVersion == "" || target.Box == "" || target.Container == "" {
		return
	}
	target.Version = models.AgyVersion
	_ = publish(ctx, target)
}
