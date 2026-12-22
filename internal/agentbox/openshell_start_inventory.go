package agentbox

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/port"
)

type ownedStartInventoryKey struct{}

// WithOwnedStartInventory bounds each native start inventory read during
// controller-owned setup, which can outlive the attach client.
func WithOwnedStartInventory(ctx context.Context) context.Context {
	return context.WithValue(ctx, ownedStartInventoryKey{}, true)
}

// Qualification needs every box's forwards to detect published-port conflicts.
func nativeStartForwardInventory(ctx context.Context, client *container.Client) ([]port.ForwardService, error) {
	if ctx.Value(ownedStartInventoryKey{}) == true {
		return port.InventoryBounded(ctx, client, "")
	}
	return port.Inventory(ctx, client, "")
}

// Before replacement our own forwards still belong to the old container.
// Actual creation requires their withdrawal, even with no ports declared.
func (a LiveApplier) preflightDeclaredForwards(ctx context.Context, c *Config, replacing bool) error {
	if a.Client == nil {
		return os.ErrInvalid
	}
	known, err := nativeStartForwardInventory(ctx, a.Client)
	if err != nil {
		return fmt.Errorf("matching-init forward inventory: %w", err)
	}
	others := known[:0]
	for _, service := range known {
		if service.Spec.Agentbox != c.Name {
			others = append(others, service)
		} else if !replacing {
			return errors.New("new container still has retained forwarding services")
		}
	}
	for _, pf := range c.Ports {
		if err := noNativeForwardConflict(others, portSpec(c, pf)); err != nil {
			return err
		}
	}
	return nil
}

func noNativeForwardConflict(known []port.ForwardService, spec port.Spec) error {
	for _, existing := range known {
		if existing.Spec.HostPort == spec.HostPort {
			if spec.Direct {
				return existing.Spec.AlreadyMappedError()
			}
			return fmt.Errorf("%w: published port %d retained by service %s", port.ErrPortInUse, spec.HostPort, existing.Unit)
		}
	}
	return nil
}
