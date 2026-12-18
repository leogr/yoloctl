package agentprofile

// TeamAdapter identifies the adapter's startup instructions route.
type TeamAdapter uint8

const (
	TeamNone TeamAdapter = iota
	TeamClaude
	TeamCodex
	TeamOpenCode
	TeamAgy
	TeamPi
)

// BuiltinTeamAdapter returns TeamNone for an adapter outside the built-in routes.
func BuiltinTeamAdapter(adapter string) TeamAdapter { return builtinAdapters[adapter].team }

// SuppliesPrompt reports whether the adapter delivers instructions itself.
func (a TeamAdapter) SuppliesPrompt() bool { return a == TeamCodex || a == TeamPi }
