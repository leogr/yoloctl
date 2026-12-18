// Package boxrole validates built-in role names and custom role folders.
package boxrole

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/leogr/yoloctl/internal/boxskills"
)

const FileName = "ROLE.md"

const retiredRoot = boxskills.Skills + "/" + boxskills.TeamName + "/roles"

var builtins = []string{"architect", "coordinator", "dev", "devops", "manager", "researcher"}

func Builtins() []string { return slices.Clone(builtins) }

func Validate(role string) error {
	if role == "" || slices.Contains(builtins, role) {
		return nil
	}
	if !strings.Contains(role, "/") {
		return fmt.Errorf("unknown built-in role %q; choose %s or use an absolute path to a role folder", role, strings.Join(builtins, ", "))
	}
	if !path.IsAbs(role) || path.Clean(role) != role || !utf8.ValidString(role) || strings.ContainsFunc(role, unicode.IsControl) {
		return errors.New("role folder must be a clean absolute path inside the box")
	}
	return nil
}

// RetiredName recognizes a former built-in path only to explain how to replace it.
func RetiredName(role string) string {
	if name, ok := strings.CutPrefix(role, retiredRoot+"/"); ok && slices.Contains(builtins, name) {
		return name
	}
	return ""
}
