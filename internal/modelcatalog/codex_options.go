package modelcatalog

import "strings"

// CodexModelOption finds the native options that override the managed pair.
func CodexModelOption(args []string) string {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			break
		}
		name, value, inline := strings.Cut(arg, "=")
		if len(name) > 2 && name[0] == '-' && name[1] != '-' {
			name, value, inline = name[:2], strings.TrimPrefix(arg[2:], "="), true
		}
		switch name {
		case "-m", "--model", "-p", "--profile":
			return name
		case "-c", "--config":
			if !inline && i+1 < len(args) && args[i+1] != "--" {
				i++
				value = args[i]
			}
			key, _, ok := strings.Cut(value, "=")
			if ok {
				switch strings.Trim(strings.TrimSpace(key), "\"'") {
				case "model", "model_reasoning_effort":
					return name
				}
			}
		}
	}
	return ""
}
