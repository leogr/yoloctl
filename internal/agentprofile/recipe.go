package agentprofile

// RecipeAdapter describes the foreground and listener evidence supplied by a
// built-in agent. A custom profile does not select these native adapters.
type RecipeAdapter uint8

const (
	RecipeUnsupported RecipeAdapter = iota
	RecipeObservedHook
	RecipeStatusPanel
	RecipeRoutedRoot
	RecipeHolderExtension
	RecipeNativeWait
)

var builtinRecipeAdapters = map[string]RecipeAdapter{
	"claude":   RecipeObservedHook,
	"codex":    RecipeStatusPanel,
	"opencode": RecipeRoutedRoot,
	"pi":       RecipeHolderExtension,
	"agy":      RecipeNativeWait,
}

// BuiltinRecipeAdapter returns the evidence adapter for a built-in profile.
func BuiltinRecipeAdapter(name string) RecipeAdapter { return builtinRecipeAdapters[name] }

// CanArmFromHome reports whether a fresh home can arm before its first turn
// assigns a conversation identity.
func (a RecipeAdapter) CanArmFromHome() bool {
	return a == RecipeRoutedRoot || a == RecipeNativeWait
}

// CanSelectWake reports whether the kickoff can choose a listener wake mode.
func (a RecipeAdapter) CanSelectWake() bool {
	return a == RecipeStatusPanel || a == RecipeNativeWait
}
