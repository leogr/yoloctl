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

var builtinAdapters = map[string]struct {
	recipe     RecipeAdapter
	team       TeamAdapter
	aircResume bool
}{
	"claude":   {recipe: RecipeObservedHook, team: TeamClaude},
	"codex":    {recipe: RecipeStatusPanel, team: TeamCodex, aircResume: true},
	"opencode": {recipe: RecipeRoutedRoot, team: TeamOpenCode},
	"pi":       {recipe: RecipeHolderExtension, team: TeamPi},
	"agy":      {recipe: RecipeNativeWait, team: TeamAgy},
}

// BuiltinRecipeAdapter returns the evidence adapter for a built-in profile.
func BuiltinRecipeAdapter(name string) RecipeAdapter { return builtinAdapters[name].recipe }

// BuiltinAIRCResume reports whether the built-in profile can use the packaged
// holder-owned AIRC subscriber for its tracked resume.
func BuiltinAIRCResume(name string) bool { return builtinAdapters[name].aircResume }

// CanArmFromHome reports whether a fresh home can arm before its first turn
// assigns a conversation identity.
func (a RecipeAdapter) CanArmFromHome() bool {
	return a == RecipeRoutedRoot || a == RecipeNativeWait
}

// CanSelectWake reports whether the kickoff can choose a listener wake mode.
func (a RecipeAdapter) CanSelectWake() bool {
	return a == RecipeStatusPanel || a == RecipeNativeWait
}
