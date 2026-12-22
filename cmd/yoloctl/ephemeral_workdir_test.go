package main

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/spacearchive"
	"github.com/leogr/yoloctl/internal/strictyaml"
)

const (
	ephemeralSourceRefusal = "An ephemeral workdir cannot have a source: yoloctl always uses the box's own folder. Remove the source line under workdir. To use a host folder, set mode to host."
	ownEphemeralFolder     = "/var/lib/yoloctl/agentboxes/coder"
)

func ignoredSourceNotice(box, path string) string {
	return "Box " + box + " is ephemeral, but its settings name another folder: " + path + ". yoloctl ignores it and uses the box's own folder."
}

// storeEphemeralSource writes a box as a build before this one did.
func storeEphemeralSource(t *testing.T, cfg *agentbox.Config, source string) (string, []byte) {
	t.Helper()
	old := *cfg
	old.Workdir.Source = source
	raw, err := strictyaml.Marshal(&old)
	if err != nil {
		t.Fatal(err)
	}
	path, err := layout.BoxPath(cfg.Space, cfg.Name)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return path, raw
}

func ignoredSourceNotices(t *testing.T, wire *bytes.Buffer) []string {
	t.Helper()
	var got []string
	for _, r := range readCLIRecords(t, wire) {
		if strings.Contains(r.Message, "its settings name another folder") {
			got = append(got, r.Message)
		}
	}
	return got
}

// editFixture runs a controller edit against stored; effects counts what
// passed the gate every edit effect needs.
func editFixture(t *testing.T, stored []byte) (apply func(p controller.Principal, edited []byte, preview ...bool) error, effects *int) {
	t.Helper()
	oldDoc, oldSync, oldValidate, oldGuard := controllerDocumentFn, syncNativeChatRolesFn, revalidateOperatorFn, operatorManagedServerTargetFn
	t.Cleanup(func() {
		controllerDocumentFn, syncNativeChatRolesFn, revalidateOperatorFn, operatorManagedServerTargetFn = oldDoc, oldSync, oldValidate, oldGuard
	})
	controllerDocumentFn = func(string, string, string) (editDocument, error) {
		return editDocument{Revision: "current", Data: stored}, nil
	}
	syncNativeChatRolesFn = func(context.Context, string) error { return nil }
	revalidateOperatorFn = func(context.Context) error { return nil }
	operatorManagedServerTargetFn = func(context.Context, string, string) (bool, error) { return false, nil }
	effects = new(int)
	return func(p controller.Principal, edited []byte, preview ...bool) error {
		doc := editDocument{Revision: "current", Data: edited}
		if p.Admin() { // as editThroughController does on the host
			var err error
			if doc.Workdir, err = resolveEditedWorkdir(stored, edited, controllerPathTestDiskID); err != nil {
				return err
			}
		}
		payload, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		ctx := withControllerPrincipal(controller.WithEffectGate(t.Context(), func(context.Context, controller.EffectIntent) error {
			*effects++
			return nil
		}), p)
		ctx = context.WithValue(ctx, teamBoxPreviewKey{}, len(preview) > 0)
		_, err = runControllerDocument(ctx, controller.Request{Method: "box.edit.apply", Space: "work", Args: []string{"coder"}, Payload: payload}, "")
		return err
	}, effects
}

// The host's and an operator box's edit give an ephemeral workdir no path,
// whatever its value: nothing is saved and nothing runs.
func TestControllerEditRefusesEphemeralSource(t *testing.T) {
	for who, principal := range map[string]controller.Principal{"host": {}, "operator": {Box: "operator", Incarnation: "tested"}} {
		for _, source := range []string{"/srv/elsewhere", ownEphemeralFolder, "\"\""} {
			t.Run(who+" "+source, func(t *testing.T) {
				f := sessionStepFixture(t, "opencode")
				path, err := layout.BoxPath("work", "coder")
				if err != nil {
					t.Fatal(err)
				}
				before, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				apply, effects := editFixture(t, before)
				edited := bytes.Replace(before, []byte("    mode: ephemeral\n"), []byte("    mode: ephemeral\n    source: "+source+"\n"), 1)
				if bytes.Equal(edited, before) {
					t.Fatal("the fixture has no ephemeral workdir")
				}
				err = apply(principal, edited)
				if err == nil || err.Error() != ephemeralSourceRefusal || !IsUserError(err) {
					t.Fatalf("got %v", err)
				}
				after, err := os.ReadFile(path)
				if err != nil || !bytes.Equal(after, before) || *effects != 0 || len(f.inner.calls) != 0 {
					t.Fatalf("read %v, unchanged %v, %d effects, container calls %v", err, bytes.Equal(after, before), *effects, f.inner.calls)
				}
			})
		}
	}
}

// One edit cannot switch a host workdir to ephemeral and keep its path.
func TestControllerEditRefusesHostToEphemeralWithSource(t *testing.T) {
	f := sessionStepFixture(t, "opencode")
	project := t.TempDir()
	host := *f.cfg
	host.Workdir = agentbox.Workdir{Mode: agentbox.WorkdirModeHost, Source: project, Canonical: project}
	before, err := strictyaml.Marshal(&host)
	if err != nil {
		t.Fatal(err)
	}
	apply, effects := editFixture(t, before)
	err = apply(controller.Principal{}, bytes.Replace(before, []byte("mode: host"), []byte("mode: ephemeral"), 1))
	if err == nil || err.Error() != ephemeralSourceRefusal || *effects != 0 {
		t.Fatalf("got %v, %d effects", err, *effects)
	}
}

// An editor opens an older box without the line it may not send back. Its
// unchanged copy is no change, and a real edit saves the clean form.
func TestEditorCopyOfAnOlderEphemeralBox(t *testing.T) {
	for source, notices := range map[string][]string{
		ownEphemeralFolder:   nil,
		"/srv/else\x1bwhere": {ignoredSourceNotice("coder", `/srv/else\x1bwhere`)},
	} {
		t.Run(source, func(t *testing.T) {
			f := sessionStepFixture(t, "opencode")
			f.inSync()
			_, stored := storeEphemeralSource(t, f.cfg, source)
			copied := agentbox.EditableManifest(stored)
			if strings.Contains(string(copied), "source:") {
				t.Fatalf("editor copy:\n%s", copied)
			}
			apply, effects := editFixture(t, stored)
			logging.BeginCommand()
			wire, _ := captureCLIRecords(t)
			if err := apply(controller.Principal{}, copied); err != nil {
				t.Fatal(err)
			}
			if *effects != 0 {
				t.Fatal("an unchanged copy had effects")
			}
			if got := ignoredSourceNotices(t, wire); !slices.Equal(got, notices) {
				t.Fatalf("notices %q, want %q", got, notices)
			}
			edited := bytes.Replace(copied, []byte("workdir:\n"), []byte("unconfined_network: true\nworkdir:\n"), 1)
			// A terminal edit runs a preview and then the save, each in its
			// own worker process.
			logging.BeginCommand()
			if err := apply(controller.Principal{}, stored, true); err == nil || err.Error() != ephemeralSourceRefusal {
				t.Fatalf("preview of an edit with a source: %v", err)
			}
			if err := apply(controller.Principal{}, edited, true); err != nil {
				t.Fatal(err)
			}
			if got := ignoredSourceNotices(t, wire); len(got) != 0 || *effects != 0 {
				t.Fatalf("preview said %q, %d effects", got, *effects)
			}
			logging.BeginCommand()
			if err := apply(controller.Principal{}, edited); err != nil {
				t.Fatal(err)
			}
			if got := ignoredSourceNotices(t, wire); !slices.Equal(got, notices) {
				t.Fatalf("save said %q, want %q", got, notices)
			}
			path, err := layout.BoxPath("work", "coder")
			if err != nil {
				t.Fatal(err)
			}
			saved, err := os.ReadFile(path)
			if err != nil || strings.Contains(string(saved), "source:") || !strings.Contains(string(saved), "unconfined_network: true") {
				t.Fatalf("saved (%v):\n%s", err, saved)
			}
		})
	}
}

func TestLocalEditRefusesEphemeralSource(t *testing.T) {
	f := sessionStepFixture(t, "opencode")
	path, before := storeEphemeralSource(t, f.cfg, ownEphemeralFolder)
	next := *f.cfg
	next.Workdir.Source = "/srv/elsewhere"
	err := f.editDeclaration(&next)
	if err == nil || err.Error() != ephemeralSourceRefusal || !IsUserError(err) {
		t.Fatalf("got %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(after, before) || len(f.inner.calls) != 0 {
		t.Fatalf("read %v, unchanged %v, container calls %v", err, bytes.Equal(after, before), f.inner.calls)
	}
}

// A command reads an older box several times and says once that its folder is
// ignored. The line every older box has is not worth a word, and a read
// rewrites neither.
func TestIgnoredEphemeralSourceIsReportedOncePerCommand(t *testing.T) {
	for source, want := range map[string][]string{
		ownEphemeralFolder: nil,
		"/srv/elsewhere":   {ignoredSourceNotice("coder", "/srv/elsewhere")},
	} {
		t.Run(source, func(t *testing.T) {
			f := sessionStepFixture(t, "opencode")
			path, stored := storeEphemeralSource(t, f.cfg, source)
			for range 2 {
				logging.BeginCommand()
				wire, _ := captureCLIRecords(t)
				for range 2 {
					cfg, err := loadBoxCommandManifest(t.Context(), "work", "coder")
					if err != nil {
						t.Fatal(err)
					}
					if cfg.WorkdirSource() != ownEphemeralFolder {
						t.Fatal(cfg.WorkdirSource())
					}
				}
				if got := ignoredSourceNotices(t, wire); !slices.Equal(got, want) {
					t.Fatalf("notices %q, want %q", got, want)
				}
			}
			if after, err := os.ReadFile(path); err != nil || !bytes.Equal(after, stored) {
				t.Fatalf("a read rewrote the declaration: %v", err)
			}
		})
	}
}

// A port change saves the box before it applies anything, so the notice comes
// first. A team preview, which the real request follows, leaves it out.
func TestIgnoredEphemeralSourceIsReportedBeforeAPortSave(t *testing.T) {
	f := sessionStepFixture(t, "opencode")
	storeEphemeralSource(t, f.cfg, "/srv/elsewhere")
	path, err := layout.BoxPath("work", "coder")
	if err != nil {
		t.Fatal(err)
	}
	logging.BeginCommand()
	wire, _ := captureCLIRecords(t)
	if _, err := loadBoxCommandManifest(context.WithValue(t.Context(), teamBoxPreviewKey{}, true), "work", "coder"); err != nil {
		t.Fatal(err)
	}
	if got := ignoredSourceNotices(t, wire); len(got) != 0 {
		t.Fatalf("preview said %q", got)
	}
	// Saving fails, so nothing after it can give the notice.
	if os.Geteuid() == 0 {
		t.Skip("root writes to a read-only folder")
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Dir(path), 0o700) })
	_, err = mutateAndReconcile(t.Context(), io.Discard, "work", "coder", func(*agentbox.Config) error {
		return os.Chmod(filepath.Dir(path), 0o500)
	}, func(agentbox.ReconcileResult) {})
	if err == nil || !strings.Contains(err.Error(), "save config") {
		t.Fatalf("want a failed save, got %v", err)
	}
	if got := ignoredSourceNotices(t, wire); !slices.Equal(got, []string{ignoredSourceNotice("coder", "/srv/elsewhere")}) {
		t.Fatalf("notices %q (%v)", got, err)
	}
}

// The folder that is created and handed to the box user follows the box name,
// even for a path that never passed the decoder.
func TestEphemeralPreparationUsesOnlyTheBoxFolder(t *testing.T) {
	f := sessionStepFixture(t, "opencode")
	dir := t.TempDir()
	log := filepath.Join(dir, "commands.log")
	t.Setenv("LIMA_HOME", t.TempDir())
	t.Setenv("PREPARATION_LOG", log)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := os.WriteFile(filepath.Join(dir, "limactl"), []byte("#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"$PREPARATION_LOG\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := *f.cfg
	cfg.Workdir.Source, cfg.Workdir.Canonical = "/srv/elsewhere", "/srv/canonical"
	client := container.NewWithOutput("work", io.Discard, io.Discard)
	if err := finishAgentboxRuntimePreparation(t.Context(), client, &cfg, runtimePreparation{}, nil); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	commands := string(raw)
	if strings.Contains(commands, "/srv/") || !strings.Contains(commands, "mkdir -p "+ownEphemeralFolder) || !strings.Contains(commands, "chown") || strings.Count(commands, ownEphemeralFolder) != 2 {
		t.Fatalf("VM commands:\n%s", commands)
	}
}

// An archive c002090ed wrote holds a box with its own folder and one edited to
// another. Schema 1 requires upgrade. Exercise the same archived settings
// as schema 2 to check the independent path normalization and notice.
func TestImportIgnoresEphemeralSourceOfAnOlderArchive(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	project, _, err := canonicalizeMountArg(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	archive, err := os.Open("../../internal/spacearchive/testdata/ephemeral-c002090ed.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = archive.Close() }()
	state, err := os.CreateTemp(t.TempDir(), "state-")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = state.Close() }()
	m, _, err := spacearchive.Read(t.Context(), archive, state)
	if !errors.Is(err, spacearchive.ErrSchemaOne) {
		t.Fatalf("missing source upgrade remedy: %v", err)
	}
	if _, err := state.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(state)
	if header, err := tr.Next(); err != nil || header.Name != "declarations.json" {
		t.Fatal("missing declarations")
	}
	seed := new(controller.StoreBundle)
	if err := json.NewDecoder(tr).Decode(seed); err != nil {
		t.Fatal(err)
	}
	for name, raw := range seed.Boxes {
		seed.Boxes[name] = bytes.Replace(raw, []byte("schema_version: 1"), []byte("schema_version: 2"), 1)
	}
	if !strings.Contains(string(seed.Boxes["other"]), "source: /srv/elsewhere") || !strings.Contains(string(seed.Boxes["own"]), "source: /var/lib/yoloctl/agentboxes/own") {
		t.Fatalf("the fixture lost its stored paths:\n%s\n%s", seed.Boxes["other"], seed.Boxes["own"])
	}
	cmd := newSpaceImportCmd()
	cmd.SetContext(t.Context())
	for flag, value := range map[string]string{"backend": "lima", "workdir": project} {
		if err := cmd.Flags().Set(flag, value); err != nil {
			t.Fatal(err)
		}
	}
	logging.BeginCommand()
	wire, _ := captureCLIRecords(t)
	boot, err := prepareImportedSpace(cmd, "restored", m, seed)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := ignoredSourceNotices(t, wire), []string{ignoredSourceNotice("other", "/srv/elsewhere")}; !slices.Equal(got, want) {
		t.Fatalf("notices %q, want %q", got, want)
	}
	if _, err := seed.Documents(boot); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"own", "other"} {
		cfg, err := agentbox.ParseManifest(seed.Boxes[name])
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(seed.Boxes[name]), "source:") || cfg.WorkdirSource() != "/var/lib/yoloctl/agentboxes/"+name {
			t.Fatalf("imported box:\n%s", seed.Boxes[name])
		}
	}
}
