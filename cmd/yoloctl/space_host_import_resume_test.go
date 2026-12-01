package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
	"github.com/leogr/yoloctl/internal/hostdefinitions"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spaceconfig"
)

func runHostImportPTY(t *testing.T, archive, answers string, flags ...string) (string, error) {
	t.Helper()
	master, slave, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = master.Close() }()
	defer func() { _ = slave.Close() }()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := newSpaceImportCmd()
	cmd.SetContext(ctx)
	cmd.SetArgs(append([]string{"restored", archive, "--backend", "lima"}, flags...))
	cmd.SetIn(slave)
	cmd.SetOut(slave)
	cmd.SetErr(slave)
	output := make(chan string, 1)
	go func() {
		var b bytes.Buffer
		_, _ = io.Copy(&b, master)
		output <- b.String()
	}()
	if _, err := io.WriteString(master, answers); err != nil {
		t.Fatal(err)
	}
	err = cmd.Execute()
	_ = slave.Close()
	return <-output, err
}

func TestHostImportResumesRecordedTerminalChoices(t *testing.T) {
	fakeLima(t)
	project, _, err := canonicalizeMountArg(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	archive := hostArchiveFixture(t, project)
	root, err := layout.ConfigRoot()
	if err != nil {
		t.Fatal(err)
	}
	if err := safepath.WriteFile(root, "capabilities/build.yaml", []byte("name: build\ngrants:\n  workdir:\n    write: true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	const recipePath = "recipes/unused.yaml"
	const recipe = "version: 1\nscreens: {codex: local-future-set}\nsteps: []\n"
	if err := safepath.WriteFile(root, recipePath, []byte(recipe), 0600); err != nil {
		t.Fatal(err)
	}
	bundle, err := layout.SpaceBundleDir("restored")
	if err != nil {
		t.Fatal(err)
	}
	obstacle := filepath.Join(bundle, "import-state.tar")
	if err := os.MkdirAll(obstacle, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_LIMA_FAIL", "disk create")
	out, err := runHostImportPTY(t, archive, "capability replace\nrecipe skip\napply\ny\n")
	if err == nil || !strings.Contains(err.Error(), "stage import state") {
		t.Fatalf("first apply: %v\n%s", err, out)
	}
	receipt, err := hostdefinitions.LoadReceipt(root, "restored")
	if err != nil || !receipt.Pending() || len(receipt.Publications) != 1 || receipt.Publications[0].Status != "published" {
		t.Fatalf("missing published receipt: %+v %v", receipt, err)
	}
	if exists, err := spaceconfig.Exists("restored"); err != nil || exists {
		t.Fatalf("unexpected bootstrap: %v %v", exists, err)
	}
	if err := os.Remove(obstacle); err != nil {
		t.Fatal(err)
	}
	assertNoBootstrap := func() {
		t.Helper()
		if exists, err := spaceconfig.Exists("restored"); err != nil || exists {
			t.Fatalf("unexpected bootstrap: %v %v", exists, err)
		}
	}
	out, err = runHostImportPTY(t, archive, "cancel\n", "--no-start")
	if err == nil || !strings.Contains(err.Error(), "different archive or import options") || strings.Contains(out, "Resume this host import") {
		t.Errorf("changed scope offered to resume: %v\n%s", err, out)
	}
	assertNoBootstrap()

	out, err = runHostImportPTY(t, archive, "n\ncancel\n")
	if err == nil || !strings.Contains(err.Error(), "import canceled") || !strings.Contains(out, "Resume this host import") {
		t.Errorf("declining resume did not stop at confirmation: %v\n%s", err, out)
	}
	assertNoBootstrap()

	capability := filepath.Join(root, "capabilities/build.yaml")
	published, err := os.ReadFile(capability)
	if err != nil {
		t.Fatal(err)
	}
	edited := append(bytes.Clone(published), []byte("\n# edited after import\n")...)
	if err := safepath.WriteFile(root, "capabilities/build.yaml", edited, 0600); err != nil {
		t.Fatal(err)
	}
	out, err = runHostImportPTY(t, archive, "y\nrecipe skip\napply\ny\ncancel\n")
	if err == nil || !strings.Contains(err.Error(), "host definition capability/build changed after review") {
		t.Errorf("resume did not refuse the later edit: %v\n%s", err, out)
	}
	got, err := os.ReadFile(capability)
	if err != nil || !bytes.Equal(got, edited) {
		t.Fatalf("resume changed later edit: %q, %v", got, err)
	}
	assertNoBootstrap()

	if err := safepath.WriteFile(root, "capabilities/build.yaml", published, 0600); err != nil {
		t.Fatal(err)
	}
	out, err = runHostImportPTY(t, archive, "y\nrecipe skip\napply\ny\ncancel\n")
	if err == nil || !strings.Contains(err.Error(), "allocate import disk") {
		t.Fatalf("terminal resume did not reach synthetic disk failure: %v\n%s", err, out)
	}
	for _, text := range []string{"capability/build: replace", "recipe/unused: skip", "Resume this host import"} {
		if !strings.Contains(out, text) {
			t.Errorf("terminal resume omitted %q: %s", text, out)
		}
	}
	if strings.Contains(out, "import review>") {
		t.Errorf("terminal resume reopened review: %s", out)
	}
	boot, err := spaceconfig.LoadBootstrap("restored")
	if err != nil || boot.DiskID != receipt.DiskID {
		t.Fatalf("resume changed the approved disk: %+v, %v", boot, err)
	}
	got, err = os.ReadFile(filepath.Join(root, recipePath))
	if err != nil || string(got) != recipe {
		t.Fatalf("resume changed the skipped recipe: %q, %v", got, err)
	}
}
