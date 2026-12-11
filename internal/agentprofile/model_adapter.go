package agentprofile

// ModelAdapter identifies the built-in adapter's native selection contract.
// Custom profiles retain their own launch settings.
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

func ModelAdapterFor(name string) ModelAdapter {
	return builtinModelAdapters[name]
}
