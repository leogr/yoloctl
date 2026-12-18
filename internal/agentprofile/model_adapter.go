package agentprofile

// ModelAdapter identifies the adapter's native selection contract.
// A profile without an adapter retains its own launch settings.
type ModelAdapter uint8

const (
	ModelNative ModelAdapter = iota
	ModelClaude
	ModelCodex
	ModelAgy
	ModelOpenCode
	ModelPi
)

var builtinModelAdapters = map[string]ModelAdapter{
	"claude":   ModelClaude,
	"codex":    ModelCodex,
	"agy":      ModelAgy,
	"opencode": ModelOpenCode,
	"pi":       ModelPi,
}

// ModelAdapterFor returns the model contract of a profile's adapter.
func ModelAdapterFor(adapter string) ModelAdapter {
	return builtinModelAdapters[adapter]
}
