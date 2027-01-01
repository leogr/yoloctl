package helperinputs

import (
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
)

// Scan every platform's production sources. Build tags on this host must not
// hide an import in a command built on another host.
func TestVMImplementationImports(t *testing.T) {
	for _, violation := range scanVMImports(t, os.DirFS(".")) {
		t.Error(violation)
	}
}

func TestVMImportWalkIncludesDarwinFiles(t *testing.T) {
	root := fstest.MapFS{
		"assets":   {Mode: fs.ModeDir},
		"internal": {Mode: fs.ModeDir},
		"pkg":      {Mode: fs.ModeDir},
		"cmd/yoloctl/install_host_darwin.go": {
			Data: []byte("package main\n\nimport renamed \"github.com/leogr/yoloctl/internal/lima\"\n"),
		},
	}
	want := []string{`cmd/yoloctl/install_host_darwin.go:3:16: direct VM implementation import "github.com/leogr/yoloctl/internal/lima"`}
	if got := scanVMImports(t, root); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func scanVMImports(t *testing.T, root fs.FS) []string {
	t.Helper()
	var violations []string
	for _, dir := range []string{"assets", "cmd", "internal", "pkg"} {
		err := fs.WalkDir(root, dir, func(name string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				if entry.Name() == "testdata" || entry.Name() == "third_party" {
					return fs.SkipDir
				}
				return nil
			}
			if !entry.Type().IsRegular() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				return nil
			}
			src, err := fs.ReadFile(root, name)
			if err != nil {
				return err
			}
			found, err := vmImportViolations(name, src)
			if err != nil {
				return err
			}
			violations = append(violations, found...)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return violations
}

func ownsVMImplementation(name string) bool {
	// Composition, the engines, guest setup and the folder server.
	for _, dir := range []string{
		"internal/vm/", "internal/lima/", "internal/firecracker/", "internal/libkrun/", "internal/vmguest/", "internal/vmshare/",
	} {
		if strings.HasPrefix(name, dir) {
			return true
		}
	}
	// Only these files wire vmguest.Run and private SSH/helper/proxy
	// commands into their respective executables.
	return name == "cmd/yoloctl-vm-guest/main.go" || name == "cmd/yoloctl/vm_internal_linux_amd64.go" ||
		name == "cmd/yoloctl/vm_internal_libkrun.go"
}

func vmImportViolations(name string, src []byte) ([]string, error) {
	positions := token.NewFileSet()
	file, err := parser.ParseFile(positions, name, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	if ownsVMImplementation(name) {
		return nil, nil
	}
	const internal = "github.com/leogr/yoloctl/internal/"
	implementations := []string{
		internal + "lima", internal + "firecracker", internal + "libkrun", internal + "vmguest", internal + "vmshare",
		"github.com/pkg/sftp/v2",
	}
	var violations []string
	for _, spec := range file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		for _, impl := range implementations {
			if path == impl || strings.HasPrefix(path, impl+"/") {
				// A source mapping changes neither ownership nor the reported position.
				pos := positions.PositionFor(spec.Path.Pos(), false)
				violations = append(violations, fmt.Sprintf("%s: direct VM implementation import %q", pos, path))
			}
		}
	}
	return violations, nil
}

func TestVMImportBoundary(t *testing.T) {
	const internal = "github.com/leogr/yoloctl/internal/"
	const mapping = "package main\n//line internal/vm/owner.go:90\n"
	const caller = "cmd/yoloctl/view.go"
	if _, err := vmImportViolations(caller, []byte("package main\nfunc broken(")); err == nil {
		t.Fatal("syntax error was treated as a clean source file")
	}
	for _, tc := range []struct {
		file, alias, path string
		column            int // zero means allowed
	}{
		{caller, "renamed ", internal + "lima", 16},
		{caller, "_ ", internal + "vmshare/sub", 10},
		{caller, ". ", "github.com/pkg/sftp/v2/encoding", 10},
		{caller, "", internal + "vm", 0},
		{caller, "", internal + "vmapi", 0},
		{caller, "", internal + "limax", 0},
		{"internal/vm/guest/chat.go", "", internal + "vmguest", 0},
		{"internal/vmservice/service.go", "", internal + "vmguest", 8},
		{"cmd/yoloctl-vm-guest/main.go", "", internal + "vmguest", 0},
		{"cmd/yoloctl-vm-guest/other.go", "", internal + "vmguest", 8},
		{"cmd/yoloctl/vm_internal_linux_amd64.go", "", internal + "firecracker", 0},
		{"cmd/yoloctl/vm_internal_libkrun.go", "", internal + "libkrun", 0},
		{"cmd/yoloctl/vm_internal_libkrun_linux.go", "", internal + "libkrun", 8},
		{caller, "", internal + "libkrun", 8},
		{caller, "", internal + "firecracker", 8},
	} {
		src := mapping + "import " + tc.alias + strconv.Quote(tc.path) + "\n"
		got, err := vmImportViolations(tc.file, []byte(src))
		var want []string
		if tc.column != 0 {
			want = []string{fmt.Sprintf("%s:3:%d: direct VM implementation import %q", tc.file, tc.column, tc.path)}
		}
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("%s importing %q: got %v, %v, want %v", tc.file, tc.path, got, err, want)
		}
	}
}
