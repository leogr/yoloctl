package agentprofile

import (
	"sort"
	"sync"
)

// Adapters returns the adapter values a profile may declare, sorted.
func Adapters() []string {
	out := make([]string, 0, len(builtinAdapters))
	for a := range builtinAdapters {
		out = append(out, a)
	}
	sort.Strings(out)
	return out
}

// IsAdapter reports whether a is one of the built-in adapters.
func IsAdapter(a string) bool {
	_, ok := builtinAdapters[a]
	return ok
}

// builtinProfileAdapters maps each embedded profile's name to its adapter,
// parsed once: the embedded catalog never changes in a running binary.
var builtinProfileAdapters = sync.OnceValue(func() map[string]string {
	out := map[string]string{}
	names, _ := BuiltinNames()
	for _, name := range names {
		if p, err := Lookup(name); err == nil {
			out[name] = p.Adapter
		}
	}
	return out
})

// AdapterOf returns the adapter declared by the agent profile named agent.
// A built-in name resolves from the embedded catalog without reading the disk.
// An unknown or unreadable profile, and "none", select no adapter.
func AdapterOf(agent string) string {
	if agent == "" || agent == "none" {
		return ""
	}
	if IsBuiltin(agent) {
		return builtinProfileAdapters()[agent]
	}
	p, err := Lookup(agent)
	if err != nil {
		return ""
	}
	return p.Adapter
}
