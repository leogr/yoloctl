package nativerelease

import (
	"slices"
	"strings"
	"testing"

	"github.com/moby/buildkit/frontend/dockerfile/instructions"
	"github.com/moby/buildkit/frontend/dockerfile/parser"
)

// BuildKit binds the context file read-only for the installing RUN only and
// runs it with the reviewed data as one argument, without a shell.
func TestDockerfileBindsTheInstallerForItsRunOnly(t *testing.T) {
	release, err := Lookup("antigravity")
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := parser.Parse(strings.NewReader("FROM base\n" + release.Dockerfile()))
	if err != nil {
		t.Fatal(err)
	}
	stages, _, err := instructions.Parse(parsed.AST, nil)
	if err != nil || len(stages) != 1 {
		t.Fatalf("parse: %d stages, %v", len(stages), err)
	}
	install, ok := stages[0].Commands[0].(*instructions.RunCommand)
	if !ok {
		t.Fatalf("first instruction: %T", stages[0].Commands[0])
	}
	// Source and target are read when BuildKit expands the instruction.
	if err := install.Expand(func(word string) (string, error) { return word, nil }); err != nil {
		t.Fatal(err)
	}
	mounts := instructions.GetMounts(install)
	if len(mounts) != 1 || mounts[0].Type != instructions.MountTypeBind || mounts[0].From != "" ||
		mounts[0].Source != InstallerContextFile || mounts[0].Target != imageInstaller || !mounts[0].ReadOnly {
		t.Fatalf("installer mount: %+v", *mounts[0])
	}
	if install.PrependShell || !slices.Equal(install.CmdLine, release.InstallArgs(imageInstaller)) {
		t.Fatalf("installer argv: shell %t, %q", install.PrependShell, install.CmdLine)
	}
	for _, cmd := range stages[0].Commands {
		if _, copies := cmd.(*instructions.CopyCommand); copies {
			t.Fatal("the recipe copies the installer into the image")
		}
	}
}
