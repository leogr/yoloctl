package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/leogr/yoloctl/internal/boxtemplate"
	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/spf13/cobra"
)

// A template tmpfs shows its kind and bytes in the preview, the Manage dialog
// uses show's line, and a different size changes the reviewed digest.
func TestTemplatePreviewShowsTmpfs(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	stubStoppedSpaceResolver(t)
	space, err := spaceconfig.New("default", canonicalTempDir(t), "default")
	if err != nil {
		t.Fatal(err)
	}
	if err := space.Save(); err != nil {
		t.Fatal(err)
	}
	root, err := layout.ConfigRoot()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, boxtemplate.TemplateCatalog, "builder")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, boxtemplate.ManifestFile), []byte("agent: none\nworkdir: {mode: ephemeral}\nmounts: [{type: tmpfs, target: /tmp/yolo-ci, size: 8g}]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	saved := controllerTargetForCommand
	t.Cleanup(func() { controllerTargetForCommand = saved })
	controllerTargetForCommand = func(context.Context, *cobra.Command) (controllerTarget, error) {
		return controllerTarget{Space: "default", DiskID: space.AccountDiskID,
			Call: func(ctx context.Context, req controller.Request, streams controller.ClientIO) error {
				req.Flags["space"] = []string{req.Space}
				worker := newRootCmd()
				args, err := controllerCommandArgs(worker, req)
				if err != nil {
					return err
				}
				worker.SetArgs(args)
				worker.SetOut(streams.Out)
				worker.SetErr(streams.Err)
				return worker.ExecuteContext(ctx)
			}}, nil
	}
	preview := func(extra ...string) (templatePreview, []byte) {
		t.Helper()
		out, _, err := execCmd(t, newClientRootCmd(), "", append([]string{"box", "create", "ci", "--template", "user/builder", "--manifest-only", "--preview", "--json"}, extra...)...)
		if err != nil {
			t.Fatal(err)
		}
		var p templatePreview
		if err := json.Unmarshal([]byte(out), &p); err != nil {
			t.Fatal(err)
		}
		return p, []byte(out)
	}
	p, raw := preview()
	if !slices.Equal(p.Mounts, []templatePreviewMount{{Type: "tmpfs", Target: "/tmp/yolo-ci", SizeBytes: 8589934592}}) {
		t.Fatalf("preview mounts = %+v", p.Mounts)
	}
	dialog, err := templatePreviewLines(raw)
	if err != nil || !slices.Contains(dialog.Lines, chatui.PreviewLine{Label: "Mount", Value: "tmpfs (8 GiB) → /tmp/yolo-ci", Origin: dialog.Lines[slices.IndexFunc(dialog.Lines, func(l chatui.PreviewLine) bool { return l.Label == "Mount" })].Origin}) {
		t.Fatalf("Manage preview = %+v, %v", dialog, err)
	}
	same, _ := preview("--mount", "tmpfs:/tmp/yolo-ci:size=8g")
	bigger, _ := preview("--mount", "tmpfs:/tmp/yolo-ci:size=16g")
	// Both carry the flag override's origin; only the size differs.
	if bigger.Digest == same.Digest || same.Mounts[0].SizeBytes != 8589934592 || bigger.Mounts[0].SizeBytes != 17179869184 {
		t.Fatalf("digests: same %s bigger %s (%+v)", same.Digest, bigger.Digest, bigger.Mounts)
	}
}
