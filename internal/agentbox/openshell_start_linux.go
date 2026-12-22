package agentbox

import (
	"context"
	"errors"
)

func (a LiveApplier) prepareNativeSavedStart(ctx context.Context, c *Config, observedForwards bool) (*NativePreparedStart, error) {
	if c == nil {
		return nil, errors.New("prepared Start lacks its box declaration")
	}
	selected, checkpoint, err := a.snapshotNativeGeneration(ctx, c)
	if err != nil {
		return nil, err
	}
	// A restart whose stop retired another run refuses here, before the
	// caller withdraws forwards or anything else.
	if err := refuseChangedRetiredRun(ctx, c, selected); err != nil {
		_ = checkpoint.Close()
		return nil, err
	}
	// These callbacks close over the independently selected real SDK checkpoint
	// and fixed CID. Neither metadata nor caller callbacks can construct them.
	return retainNativePreparedStart(ctx, c, observedForwards, checkpoint, nativePreparedStartActions{
		programSetVerified: selected.programSetVerified,
		qualify: func(check context.Context, cfg *Config, policy []byte) (*Config, error) {
			return a.qualifyNativePolicyRestart(check, cfg, policy, selected, checkpoint, true)
		},
		preserve: func(check context.Context) error { return CheckStart(check, c, LiveInspector{Client: a.Client}) },
		launch: func(start context.Context, boot *Config, policy []byte) error {
			return a.startNativeStoppedGenerationWithCheckpoint(start, boot, policy, checkpoint, selected.ContainerID)
		},
	})
}
