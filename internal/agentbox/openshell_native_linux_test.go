package agentbox

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/openshell"
	"github.com/leogr/yoloctl/internal/openshellrelease"
	"github.com/leogr/yoloctl/internal/sandbox"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"golang.org/x/crypto/ssh"
)

func nativeFixtureHash(raw []byte) string { return fmt.Sprintf("%x", sha256.Sum256(raw)) }

// This fixture validates nonsecret observations only. The shared manifest is
// fictional test data; no runtime, native activation, install or VM is executed.
func nativeRuntimeFixture(t *testing.T) (spaceenv.Context, *container.Details, []byte, []byte) {
	t.Helper()
	manifest, err := os.ReadFile("../openshell/testdata/qualification-fixture.json")
	if err != nil {
		t.Fatal(err)
	}
	release, err := openshell.LoadQualifiedRelease(manifest, nativeFixtureHash(manifest))
	if err != nil {
		t.Fatal(err)
	}
	return nativeRuntimeFixtureFor(t, release)
}

func nativeRuntimeFixtureFor(t *testing.T, release openshell.QualifiedRelease) (spaceenv.Context, *container.Details, []byte, []byte) {
	t.Helper()
	helper, err := release.Helper(runtime.GOARCH)
	if err != nil {
		t.Fatal(err)
	}
	current := spaceenv.Context{Space: "trial", DiskMount: "/var/lib/yoloctl/disks/fixture", DiskID: strings.Repeat("1", 32), DiskUUID: "filesystem-id", UID: 1000, GID: 1000, Generation: "new-controller"}
	binding := openshell.Binding{Space: current.Space, DiskID: current.DiskID, DiskUUID: current.DiskUUID, Box: "fixture", Incarnation: strings.Repeat("2", 32),
		ControllerGeneration: "old-controller", Qualification: release.Identity(), PolicySHA256: nativeFixtureHash([]byte("policy-fixture"))}
	in := openshell.BootstrapInput{Binding: binding, UID: 1000, GID: 1000, Workdir: "/workdir/project", ReadOnlyWorkdir: true}
	launch, err := openshell.NewLaunchConfig(in, release, helper.BinarySHA256, false)
	if err != nil {
		t.Fatal(err)
	}
	platform, err := release.Platform(runtime.GOARCH)
	if err != nil {
		t.Fatal(err)
	}
	// Fixed public contract fixture for the generation/session binding. The
	// production validator is still exercised on every changed identity below.
	bound, _ := json.Marshal(binding)
	digest := nativeFixtureHash(append([]byte("yoloctl-openshell-bootstrap-v2\x00"), bound...))
	session := "12345678-1234-4234-8234-123456789abc"
	generationHash := sha256.Sum256([]byte(digest + "\x00" + session))
	key, err := ssh.NewPublicKey(ed25519.NewKeyFromSeed(bytes.Repeat([]byte{1}, 32)).Public())
	if err != nil {
		t.Fatal(err)
	}
	record := openshell.RuntimeRecord{Launch: launch, Generation: "g" + hex.EncodeToString(generationHash[:24]), SessionID: session, Artifacts: platform, Files: map[string]string{}, SSHHostPublicKey: string(ssh.MarshalAuthorizedKey(key))}
	for _, name := range []string{"boundary/bootstrap.json", "boundary/server.crt", "boundary/server.key", "supervisor/runtime-descriptor.json", "supervisor/auth.json", "supervisor/policy.yaml", "supervisor/sandbox-policy.rego", "status/activation.key"} {
		record.Files[name] = nativeFixtureHash([]byte("file-fixture-" + name))
	}
	record.Files["supervisor/policy.yaml"] = binding.PolicySHA256
	record.Files["supervisor/sandbox-policy.rego"] = release.RegoSHA256()
	raw, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	args, err := launch.HelperLaunch().Args()
	if err != nil {
		t.Fatal(err)
	}
	privileged := false
	control := filepath.Join(current.DiskMount, "runtime", "openshell", "containers", binding.Incarnation)
	helperPath, _ := openshell.HelperSourceDirectory(helper.BinarySHA256)
	runtimePath, _ := openshell.RuntimeDirectory(release.Identity())
	details := &container.Details{ID: strings.Repeat("a", 64), Name: "fixture", PID: 42, Running: true, StartedAt: "2026-10-30T20:00:00Z", Privileged: &privileged, Command: args,
		Labels: map[string]string{LabelSpace: current.Space, LabelAgentbox: "fixture", openshell.LabelProtocol: openshell.HelperProtocol, openshell.LabelQualification: release.Identity(), openshell.LabelHelperSHA256: helper.BinarySHA256, openshell.LabelIncarnation: binding.Incarnation, openshell.LabelControlRoot: control},
		Mounts: []container.DetailMount{{Source: helperPath, Destination: openshell.HelperDirectory, ReadOnly: true}, {Source: runtimePath, Destination: openshell.ArtifactProjection, ReadOnly: true},
			{Source: control, Destination: openshell.NativeProjection}, {Source: "/fixture/project", Destination: launch.Workdir, ReadOnly: true},
			{Source: sandbox.SocketDirHost("fixture"), Destination: sandbox.SocketDirContainer}}}
	return current, details, raw, release.Manifest()
}

func TestNativeRuntimeObservationPreservesExistingGenerationAcrossControllerUpdate(t *testing.T) {
	current, details, raw, manifest := nativeRuntimeFixture(t)
	observed, err := validateOpenShellRuntime(current, "fixture", details, raw, manifest)
	if err != nil {
		t.Fatal(err)
	}
	checkEarlierHelperDrift(t, observed.Release)
	if observed.Record.Launch.Binding.ControllerGeneration == current.Generation || observed.PID != 42 || observed.StartedAt.IsZero() {
		t.Fatal("observation rewrote/guessed the recorded runtime instance")
	}
	if strings.Contains(observed.String(), "auth.json") || strings.Contains(observed.String(), "bootstrap.json") {
		t.Fatal("metadata diagnostic exposed private authority paths")
	}
}

// Use a recorded helper built from an earlier Rust source. Its on-disk
// qualification and inspected binds suffice even in a plain, unbundled build.
func TestNativeRuntimeObservesRecordedRustHelper(t *testing.T) {
	goManifest, err := os.ReadFile("../openshell/testdata/qualification-fixture.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Pins          openshell.RustReleasePins     `json:"pins"`
		Qualification openshell.QualificationRecord `json:"qualification"`
	}
	if err := json.Unmarshal(goManifest, &doc); err != nil {
		t.Fatal(err)
	}
	doc.Pins.Helper.RustcVersion = "rustc recorded fixture"
	doc.Pins.Helper.Inputs.DependenciesSHA256 = strings.Repeat("3", 64)
	artifact := doc.Pins.Helper.Platforms[runtime.GOARCH]
	artifact.BinarySHA256 = strings.Repeat("4", 64)
	doc.Pins.Helper.Platforms[runtime.GOARCH] = artifact
	subject, err := json.Marshal(doc.Pins)
	if err != nil {
		t.Fatal(err)
	}
	doc.Qualification.SubjectSHA256 = nativeFixtureHash(subject)
	manifest, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	release, err := openshellrelease.LoadRecorded(manifest, nativeFixtureHash(manifest))
	if err != nil {
		t.Fatal(err)
	}
	current, details, raw, _ := nativeRuntimeFixtureFor(t, release)
	for _, running := range []bool{true, false} {
		details.Running = running
		if !running {
			details.PID, details.StartedAt = 0, ""
		}
		observed, err := validateOpenShellRuntime(current, "fixture", details, raw, manifest)
		if err != nil || observed.Release.HelperFamily() != "rust" || !bytes.Equal(observed.Release.Manifest(), manifest) || observed.Running != running || observed.Launch.HelperSHA256 != artifact.BinarySHA256 {
			t.Fatalf("recorded Rust observation, running %v: %v", running, err)
		}
		checkEarlierHelperDrift(t, observed.Release)
	}
	if _, err := validateOpenShellRuntime(current, "fixture", details, raw, goManifest); err == nil {
		t.Fatal("Go selection substituted for the recorded Rust manifest")
	}
}

// A box made with OpenShell 0.1.10 outlives the update to a later version.
// Attach, start and stop all begin with this observation, so an unreadable
// manifest would leave the box without any of them. The manifests are real.
func TestOpenShell0110BoxStaysUsableAndAsksForRecreate(t *testing.T) {
	for _, family := range []string{"go", "rust"} {
		t.Run(family, func(t *testing.T) {
			manifest, err := os.ReadFile("../openshell/testdata/recorded-0.1.10-" + family + "-manifest.json")
			if err != nil {
				t.Fatal(err)
			}
			release, err := openshellrelease.LoadRecorded(manifest, nativeFixtureHash(manifest))
			if err != nil {
				t.Fatalf("0.1.10 box is unreadable: %v", err)
			}
			current, details, raw, _ := nativeRuntimeFixtureFor(t, release)
			details.Status = "running"
			running, err := validateOpenShellRuntime(current, "fixture", details, raw, manifest)
			if err != nil || !running.Running || running.Release.HelperFamily() != family {
				t.Fatalf("running 0.1.10 box: %v", err)
			}
			checkEarlierHelperDrift(t, running.Release)
			if err := validateNativeStopObservation(running, running, details, false); err != nil {
				t.Fatalf("0.1.10 box refused before its stop: %v", err)
			}
			details.Status, details.InactiveTaskFieldsObserved = "exited", true
			details.Running, details.PID, details.StartedAt = false, 0, ""
			stopped, err := validateOpenShellRuntime(current, "fixture", details, raw, manifest)
			if err != nil || stopped.Running {
				t.Fatalf("stopped 0.1.10 box: %v", err)
			}
			if err := validateNativeStopObservation(running, stopped, details, true); err != nil {
				t.Fatalf("0.1.10 box refused after its stop: %v", err)
			}
		})
	}
}

// A start reads its container in two ways. Both may ask again for one answer
// only, the known run without its process number. The rest keeps its sentence.
func TestOnlyTheKnownRunWithoutItsNumberMayAskAgain(t *testing.T) {
	const (
		notAcknowledged = "native startup requires its acknowledged running container"
		noInstance      = "running runtime lacks its real PID/start instance"
	)
	var known openshell.ActivationTarget // The run that the start knows.
	for name, c := range map[string]struct {
		change           func(*container.Details)
		again            bool
		target, metadata string
	}{
		"complete": {func(*container.Details) {}, false, "", ""},
		"number 0": {func(d *container.Details) { d.PID = 0 }, true, noInstance, noInstance},
		"number 0, no known run yet": {func(d *container.Details) { d.PID, known = 0, openshell.ActivationTarget{} }, false,
			notAcknowledged, noInstance},
		"another number, no start time": {func(d *container.Details) { d.PID, d.StartedAt = 43, "" }, false,
			"native startup lacks its real start identity", noInstance},
		"number 0, another start time": {func(d *container.Details) { d.PID, d.StartedAt = 0, "2026-10-30T20:00:01Z" }, false,
			notAcknowledged, noInstance},
		"number 0, unreadable start time": {func(d *container.Details) { d.PID, d.StartedAt = 0, "soon" }, false,
			notAcknowledged, "runtime start timestamp is malformed"},
		"number 0, no start time": {func(d *container.Details) { d.PID, d.StartedAt = 0, "" }, false, notAcknowledged, noInstance},
		"number 0, ambiguous":     {func(d *container.Details) { d.PID, d.AmbiguousTaskStateObserved = 0, true }, false, notAcknowledged, noInstance},
		"number 1":                {func(d *container.Details) { d.PID = 1 }, false, notAcknowledged, noInstance},
		"number below 0": {func(d *container.Details) { d.PID = -1 }, false,
			notAcknowledged, "runtime lacks an observed container/process identity"},
		"another number": {func(d *container.Details) { d.PID = 43 }, false, "native startup process was replaced or restarted", ""},
		"no task": {func(d *container.Details) { d.Running, d.PID, d.StartedAt = false, 0, "" }, false,
			"the box's container stopped before its start finished", ""},
	} {
		t.Run(name, func(t *testing.T) {
			current, details, raw, manifest := nativeRuntimeFixture(t)
			var err error
			known, err = selectNativeStartedTarget(details, details.ID, openshell.ActivationTarget{})
			if err != nil {
				t.Fatal(err)
			}
			c.change(details)
			_, target := selectNativeStartedTarget(details, details.ID, known)
			_, metadata := validateOpenShellRuntime(current, "fixture", details, raw, manifest)
			for _, read := range []struct {
				name, want string
				err        error
			}{{"target", c.target, target}, {"metadata", c.metadata, metadata}} {
				got := ""
				if read.err != nil {
					got = read.err.Error()
				}
				if got != read.want || mayAskAgain(read.err, known) != c.again {
					t.Errorf("%s: got %q, may ask again %v; want %q, %v", read.name, got, mayAskAgain(read.err, known), read.want, c.again)
				}
			}
		})
	}
}

func TestNativeRuntimeMetadataUsesRealFileInfoAndRefusesLinksAndMode(t *testing.T) {
	name := filepath.Join(t.TempDir(), "metadata.json")
	if err := os.WriteFile(name, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := runtimeMetadataOwner(info, 0o600, os.Geteuid(), os.Getegid()); err != nil {
		t.Fatal("real os.FileInfo was rejected", err)
	}
	if err := runtimeMetadataOwner(info, 0o600, os.Geteuid()+1, os.Getegid()); err == nil {
		t.Fatal("different owner accepted")
	}
	if err := runtimeMetadataOwner(info, 0o444, os.Geteuid(), os.Getegid()); err == nil {
		t.Fatal("unexpected writable metadata mode accepted")
	}
	if err := os.Link(name, name+".link"); err != nil {
		t.Fatal(err)
	}
	info, err = os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := runtimeMetadataOwner(info, 0o600, os.Geteuid(), os.Getegid()); err == nil {
		t.Fatal("multiply linked authority metadata accepted")
	}
	if err := os.Symlink(name, name+".symlink"); err != nil {
		t.Fatal(err)
	}
	if _, err := readRuntimeMetadata(name+".symlink", 0o600); err == nil {
		t.Fatal("metadata followed a symlink")
	}
}

func TestNativeRuntimeObservationRejectsMixedDiskProcessBindAndManifest(t *testing.T) {
	for name, mutate := range map[string]func(*spaceenv.Context, *container.Details, *[]byte, *[]byte){
		"disk": func(c *spaceenv.Context, _ *container.Details, _ *[]byte, _ *[]byte) { c.DiskUUID = "another" },
		"uid":  func(c *spaceenv.Context, _ *container.Details, _ *[]byte, _ *[]byte) { c.UID++ },
		"control": func(_ *spaceenv.Context, d *container.Details, _ *[]byte, _ *[]byte) {
			d.Labels[openshell.LabelControlRoot] = "/var/lib/yoloctl/other/runtime/openshell/containers/" + d.Labels[openshell.LabelIncarnation]
		},
		"missing-pid":      func(_ *spaceenv.Context, d *container.Details, _ *[]byte, _ *[]byte) { d.PID = 0 },
		"missing-start":    func(_ *spaceenv.Context, d *container.Details, _ *[]byte, _ *[]byte) { d.StartedAt = "" },
		"container-id":     func(_ *spaceenv.Context, d *container.Details, _ *[]byte, _ *[]byte) { d.ID = "unknown" },
		"container-name":   func(_ *spaceenv.Context, d *container.Details, _ *[]byte, _ *[]byte) { d.Name = "other" },
		"privileged":       func(_ *spaceenv.Context, d *container.Details, _ *[]byte, _ *[]byte) { *d.Privileged = true },
		"unknown-mode":     func(_ *spaceenv.Context, d *container.Details, _ *[]byte, _ *[]byte) { d.Privileged = nil },
		"writable-project": func(_ *spaceenv.Context, d *container.Details, _ *[]byte, _ *[]byte) { d.Mounts[3].ReadOnly = false },
		"writable-helper":  func(_ *spaceenv.Context, d *container.Details, _ *[]byte, _ *[]byte) { d.Mounts[0].ReadOnly = false },
		"foreign-ssh-bind": func(_ *spaceenv.Context, d *container.Details, _ *[]byte, _ *[]byte) {
			d.Mounts[4].Source = sandbox.SocketDirHost("other")
		},
		"read-only-ssh-bind": func(_ *spaceenv.Context, d *container.Details, _ *[]byte, _ *[]byte) { d.Mounts[4].ReadOnly = true },
		"manifest-bytes":     func(_ *spaceenv.Context, _ *container.Details, _ *[]byte, m *[]byte) { *m = append(*m, ' ') },
		"duplicate-json": func(_ *spaceenv.Context, _ *container.Details, r *[]byte, _ *[]byte) {
			*r = []byte(strings.Replace(string(*r), `"schema":2`, `"schema":2,"schema":2`, 1))
		},
		"trailing-json": func(_ *spaceenv.Context, _ *container.Details, r *[]byte, _ *[]byte) {
			*r = append(*r, []byte(`{}`)...)
		},
	} {
		t.Run(name, func(t *testing.T) {
			current, details, raw, manifest := nativeRuntimeFixture(t)
			mutate(&current, details, &raw, &manifest)
			if _, err := validateOpenShellRuntime(current, "fixture", details, raw, manifest); err == nil {
				t.Fatal("mixed native runtime observation accepted")
			}
		})
	}
}

// Family changes take precedence even when the installed build is also older.
func checkEarlierHelperDrift(t *testing.T, release openshell.QualifiedRelease) {
	t.Helper()
	for _, saved := range []*HelperFamily{nil, new(HelperFamily("go")), new(HelperFamily("rust"))} {
		cfg := Config{OpenShellHelper: saved}
		desired, err := cfg.DeclaredHelperFamily()
		if err != nil {
			t.Fatal(err)
		}
		want := "box runs the OpenShell helper of an earlier yoloctl build"
		if installed := release.HelperFamily(); installed != desired {
			want = fmt.Sprintf("box uses the %s OpenShell helper and its declaration selects %s", installed, desired)
		}
		if saved == nil && release.HelperFamily() == "go" {
			want = DefaultHelperChange
		}
		if got, err := cfg.helperRecreateReason(release); err != nil || got != want {
			t.Fatalf("upgrade of %s with declaration %v: %q, %v, want %q", release.HelperFamily(), saved, got, err, want)
		}
	}
}

// An explicit recreate selects from the saved declaration even if the
// existing, qualified Go container was current when the operation began.
func TestReplacementOfRecordedGoSelectsSavedHelper(t *testing.T) {
	goRelease, _, err := openshellrelease.LoadForFamily("go")
	if errors.Is(err, openshellrelease.ErrUnavailable) {
		t.Skip("requires published Go qualification")
	}
	if err != nil {
		t.Fatal(err)
	}
	oldCtx, oldDetails, oldRecord, oldManifest := nativeRuntimeFixtureFor(t, goRelease)
	old, err := validateOpenShellRuntime(oldCtx, "fixture", oldDetails, oldRecord, oldManifest)
	if err != nil || old.Release.HelperFamily() != "go" {
		t.Fatalf("existing Go fixture: %v", err)
	}
	for _, tc := range []struct {
		name, want string
		selector   *HelperFamily
	}{
		{"omitted", "rust", nil},
		{"explicit Go", "go", new(HelperFamily("go"))},
		{"explicit Rust", "rust", new(HelperFamily("rust"))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &Config{OpenShellHelper: tc.selector}
			want, _, err := openshellrelease.LoadForFamily(tc.want)
			if errors.Is(err, openshellrelease.ErrUnavailable) {
				t.Skip("requires published " + tc.want + " qualification")
			}
			if err != nil {
				t.Fatal(err)
			}
			// Start with an applier that carries the previous release. Run the
			// allocation selection used by the explicit recreate path.
			prior := (LiveApplier{}).WithNativeCreationRelease(old.Release, nil)
			applier, err := prior.ForNativeCreation(cfg)
			if err != nil {
				t.Fatal(err)
			}
			cur, details, record, manifest := nativeRuntimeFixtureFor(t, applier.nativeCreation.release)
			actual, err := validateOpenShellRuntime(cur, "fixture", details, record, manifest)
			if err != nil || actual.Release.HelperFamily() != tc.want || actual.Release.Identity() != want.Identity() || !bytes.Equal(manifest, want.Manifest()) {
				t.Fatalf("replacement qualification: %v, want %s %s", err, tc.want, want.Identity())
			}
			t.Logf("recorded %s %s, selected and observed %s %s", old.Release.HelperFamily(), old.Release.Identity(), tc.want, actual.Release.Identity())
		})
	}
}
