package vmapi

import "strings"

// SpaceStoppedError records a Stopped result from a successful lookup of the
// declared space's VM. An absent instance or a failed lookup supplies no result.
type SpaceStoppedError string

func (e SpaceStoppedError) Error() string {
	return "Space " + string(e) + " is stopped. Start it with: " + e.StartCommand()
}

func (e SpaceStoppedError) StartCommand() string {
	return "yoloctl space start " + string(e)
}

// StartCommandRows lays out the ASCII command for a pane. If there is no
// room for the whole command, the last row marks it as incomplete.
func (e SpaceStoppedError) StartCommandRows(columns, rows int) []string {
	if columns < 1 || rows < 1 {
		return nil
	}
	command := e.StartCommand()
	var lines []string
	for len(command) > columns && len(lines) < rows-1 {
		at := strings.LastIndexByte(command[:columns+1], ' ')
		if at > 0 {
			lines = append(lines, command[:at])
			command = command[at+1:]
		} else {
			lines = append(lines, command[:columns])
			command = command[columns:]
		}
	}
	if len(command) > columns {
		command = command[:columns-1] + "…"
	}
	return append(lines, command)
}
