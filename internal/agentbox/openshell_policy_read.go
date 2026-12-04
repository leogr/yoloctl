package agentbox

import (
	"context"
	"errors"
	"fmt"

	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/sandbox"
)

// RuntimePolicy carries the policy bytes and the native helper identity
// verified while reading the same inspected generation. Legacy policy has no
// separate helper. A policy file read can fail after helper verification.
type RuntimePolicy struct {
	Content             []byte
	HelperFamily        string
	HelperSHA256        string
	QualificationSHA256 string
}

// ReadRuntimePolicy reads the policy selected by the already-inspected runtime.
// Native generations use their qualified private record; an unavailable or
// mixed native identity never falls back to the legacy host mirror. This is
// read-only observation, not recovery or launch authority.
func (i LiveInspector) ReadRuntimePolicy(ctx context.Context, details *container.Details) (RuntimePolicy, error) {
	if details == nil || details.Name == "" {
		return RuntimePolicy{}, errors.New("runtime policy view requires its inspected named container")
	}
	return i.readRuntimePolicy(ctx, details.Name, details)
}

func (i LiveInspector) readRuntimePolicy(ctx context.Context, name string, details *container.Details) (RuntimePolicy, error) {
	if i.Client == nil {
		return RuntimePolicy{}, errors.New("runtime policy view requires its container client")
	}
	return readInspectedRuntimePolicy(ctx, details,
		func(read context.Context) (RuntimePolicy, error) {
			return readNativeRuntimePolicy(read, i.Client, name, details)
		},
		func(read context.Context) ([]byte, error) {
			return i.Client.ReadFile(read, sandbox.AgentboxPolicyHostPath(name))
		})
}

func readInspectedRuntimePolicy(ctx context.Context, details *container.Details, native func(context.Context) (RuntimePolicy, error), legacy func(context.Context) ([]byte, error)) (RuntimePolicy, error) {
	if details == nil || native == nil || legacy == nil {
		return RuntimePolicy{}, errors.New("runtime policy read lacks inspected evidence/callbacks")
	}
	if err := ctx.Err(); err != nil {
		return RuntimePolicy{}, err
	}
	if hasOpenShellRuntimeSignals(details) {
		if ClassifyRuntime(details).Mode != RuntimeModeConfined {
			return RuntimePolicy{}, errors.New("policy read refuses mixed or incomplete native runtime evidence")
		}
		return native(ctx)
	}
	content, err := legacy(ctx)
	return RuntimePolicy{Content: content}, err
}

// HelperUnverified reports native runtime evidence without a verified helper
// identity. A pre-native or privileged launch has no separate helper to read.
func (p RuntimePolicy) HelperUnverified(details *container.Details) bool {
	return p.HelperFamily == "" && details != nil && hasOpenShellRuntimeSignals(details)
}

const DefaultHelperChange = "This box uses the Go OpenShell helper. Rust is now the default because openshell_helper is omitted."

// HelperFamilyChange describes the replacement needed to apply a saved
// choice. Only a verified native helper and an ordinary selection can differ.
func (c *Config) HelperFamilyChange(installed string) (string, error) {
	desired, err := c.DeclaredHelperFamily()
	if err != nil || desired == "" || installed == "" || desired == installed {
		return "", err
	}
	if c.OpenShellHelper == nil && installed == "go" {
		return DefaultHelperChange, nil
	}
	return fmt.Sprintf("box uses the %s OpenShell helper and its declaration selects %s", installed, desired), nil
}
