package agentbox

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/leogr/yoloctl/internal/browserbridge"
	"github.com/leogr/yoloctl/internal/container"
)

// A damaged copy of the box programs refuses box create and box recreate with
// the space recreation. The recreate refuses in its first step, before it
// touches its client: both appliers here have none.
func TestDamagedProgramSetRefusalNamesTheSpaceRecreate(t *testing.T) {
	c := validConfig()
	c.Space = "work"
	install := func(err error) {
		previous := installBrowserPeersFn
		installBrowserPeersFn = func(context.Context) (string, error) { return "", err }
		t.Cleanup(func() { installBrowserPeersFn = previous })
	}
	install(fmt.Errorf("install browser peers: %w", browserbridge.DamagedCurrentSet{Err: errors.New("installed program set directory has missing or unexpected members")}))
	const want = "This VM's copy of the box programs is damaged. Run yoloctl space recreate work on the host. Accounts, conversations, box settings and host workdirs stay. Running sessions stop. Ephemeral workdirs, container images, each box’s .cache, files in memory (tmpfs) and files stored only in containers are lost. Every box then needs a start. Cause: installed program set directory has missing or unexpected members"
	var opts container.RunOptions
	for name, refusal := range map[string]error{
		"box create":               addBrowserMount(t.Context(), c, &opts),
		"box recreate, preflight":  LiveApplier{}.PreflightRecreate(t.Context(), c, nil),
		"box recreate, first step": LiveApplier{}.Recreate(t.Context(), c, nil),
		"the installer step":       prepareMountError(t, c),
	} {
		if refusal == nil || refusal.Error() != want || !errors.As(refusal, new(browserbridge.DamagedCurrentSet)) {
			t.Fatalf("%s refusal = %v\nwant %s", name, refusal, want)
		}
	}
	if len(opts.Mounts) != 0 {
		t.Fatalf("a refused create bound a program set: %v", opts.Mounts)
	}
	// Any other installer failure, such as a read that failed, keeps its error.
	other := fmt.Errorf("install browser peers: %w", errors.New("read installed program set member agent-observe: input/output error"))
	install(other)
	if err := (LiveApplier{}).Recreate(t.Context(), c, nil); !errors.Is(err, other) || err.Error() != other.Error() {
		t.Fatalf("other installer failure = %v, want %v", err, other)
	}
}

func prepareMountError(t *testing.T, c *Config) error {
	t.Helper()
	source, err := prepareBrowserMount(t.Context(), c)
	if source != "" {
		t.Fatalf("a refused program set returned source %q", source)
	}
	return err
}
