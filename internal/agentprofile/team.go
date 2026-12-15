package agentprofile

// TeamAdapter identifies the built-in agent's startup instructions route.
type TeamAdapter uint8

const (
	TeamNone TeamAdapter = iota
	TeamClaude
	TeamCodex
	TeamOpenCode
	TeamAgy
	TeamPi
)

// BuiltinTeamAdapter returns TeamNone for profiles outside the built-in routes.
func BuiltinTeamAdapter(name string) TeamAdapter { return builtinAdapters[name].team }
