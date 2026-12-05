//go:build linux

package agentbox

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/openshell"
	"github.com/leogr/yoloctl/internal/operator"
	"github.com/leogr/yoloctl/internal/sandbox"
	"golang.org/x/sys/unix"
)

// Only a missing current.json is typed; any other failure of that read keeps
// today's error (bug-first-prepare-cut-box-stuck).
func TestRuntimeSelectionErrorTypesOnlyAMissingFile(t *testing.T) {
	missing := &fs.PathError{Op: "open", Path: "/x/current.json", Err: unix.ENOENT}
	var typed *NoRuntimeSelection
	if err := runtimeSelectionError("web", "cid", missing); !errors.As(err, &typed) || typed.Box != "web" || typed.ContainerID != "cid" || !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a missing current.json was not typed: %v", err)
	}
	for _, other := range []error{
		&fs.PathError{Op: "open", Path: "/x/current.json", Err: unix.EACCES},
		errors.New("native runtime metadata has unexpected ownership, links or mode"),
		&fs.PathError{Op: "open", Path: "/x/current.json", Err: unix.ELOOP},
	} {
		if err := runtimeSelectionError("web", "cid", other); errors.As(err, &typed) || err != other {
			t.Fatalf("%v became %v", other, err)
		}
	}
}

func inactiveNativeFixture(t *testing.T) *container.Details {
	t.Helper()
	_, d, _, _ := nativeRuntimeFixture(t)
	d.Running, d.PID, d.StartedAt, d.Status, d.InactiveTaskFieldsObserved = false, 0, "", "created", true
	return d
}

// The container part of the admission: this box's exact, ordinary, inactive
// native container, bound to its control folder and socket directory.
func TestAbandonedFirstStartContainerRequiresTheBoxsInactiveContainer(t *testing.T) {
	current, _, _, _ := nativeRuntimeFixture(t)
	d := inactiveNativeFixture(t)
	if launch, err := abandonedFirstStartContainer(current, "fixture", d.ID, d); err != nil || launch.Incarnation != d.Labels[openshell.LabelIncarnation] {
		t.Fatalf("the box's created container was refused: %v", err)
	}
	privileged := true
	for name, change := range map[string]func(d *container.Details){
		"running":               func(d *container.Details) { d.Running, d.PID = true, 42 },
		"state not confirmed":   func(d *container.Details) { d.InactiveTaskFieldsObserved = false },
		"ambiguous state":       func(d *container.Details) { d.AmbiguousTaskStateObserved = true },
		"privileged":            func(d *container.Details) { d.Privileged = &privileged },
		"another box":           func(d *container.Details) { d.Labels[LabelAgentbox] = "other" },
		"another control root":  func(d *container.Details) { d.Labels[openshell.LabelControlRoot] = "/elsewhere" },
		"another container":     func(d *container.Details) { d.ID = strings.Repeat("b", 64) },
		"no socket bind":        func(d *container.Details) { d.Mounts = d.Mounts[:len(d.Mounts)-1] },
		"a read-only socket":    func(d *container.Details) { d.Mounts[len(d.Mounts)-1].ReadOnly = true },
		"incomplete evidence":   func(d *container.Details) { d.Command = d.Command[:2] },
		"another socket source": func(d *container.Details) { d.Mounts[len(d.Mounts)-1].Source = sandbox.SocketDirHost("other") },
	} {
		t.Run(name, func(t *testing.T) {
			d := inactiveNativeFixture(t)
			cid := d.ID
			change(d)
			if _, err := abandonedFirstStartContainer(current, "fixture", cid, d); err == nil {
				t.Fatal("admitted")
			}
		})
	}
}

// abandonedRecorder records every step of the admission and the removal,
// over this box's inactive native container fixture.
type abandonedRecorder struct {
	t           *testing.T
	steps       []string
	inspects    int
	admitErr    error
	socketErr   error
	folderErr   error
	laterChange func(*container.Details) // applied from the second inspect on
	inspectErr  func(call int) error
	rm          func(context.Context) error
	// socketOpen, when set, replaces the socket directory's open under the
	// production socket handling (openAbandonedSocket).
	socketOpen func(string) (*os.File, error)
}

func (r *abandonedRecorder) record(step string) { r.steps = append(r.steps, step) }

type recordingFolder struct{ r *abandonedRecorder }

func (f recordingFolder) Verify(context.Context) error {
	f.r.record("folder verify")
	return f.r.folderErr
}
func (f recordingFolder) RemoveAfterContainerRemoval(context.Context) error {
	f.r.record("folder remove")
	return nil
}
func (f recordingFolder) Close() error { f.r.record("folder close"); return nil }

type recordingSocket struct{ r *abandonedRecorder }

func (s recordingSocket) Check() error  { s.r.record("socket check"); return s.r.socketErr }
func (s recordingSocket) Remove() error { s.r.record("socket remove"); return nil }
func (s recordingSocket) Close() error  { s.r.record("socket close"); return nil }

func (r *abandonedRecorder) env() abandonedFirstStartEnv {
	current, _, _, _ := nativeRuntimeFixture(r.t)
	return abandonedFirstStartEnv{
		current: current,
		inspect: func(_ context.Context, cid string) (*container.Details, error) {
			r.inspects++
			r.record("inspect")
			if r.inspectErr != nil {
				if err := r.inspectErr(r.inspects); err != nil {
					return nil, err
				}
			}
			d := inactiveNativeFixture(r.t)
			d.Labels[operator.IncarnationLabel] = "operator-incarnation"
			if r.inspects > 1 && r.laterChange != nil {
				r.laterChange(d)
			}
			return d, nil
		},
		admitFolder: func(context.Context, string, openshell.HelperLaunch) (abandonedFolder, error) {
			r.record("folder admit")
			if r.admitErr != nil {
				return nil, r.admitErr
			}
			return recordingFolder{r}, nil
		},
		openSocket: func(name string) (abandonedSocket, error) {
			r.record("socket open")
			if r.socketOpen != nil {
				// Indirect, so a test can change the directory after the admission.
				return openAbandonedSocket(func(name string) (*os.File, error) { return r.socketOpen(name) }, name)
			}
			return recordingSocket{r}, nil
		},
		verifyStorage: func(context.Context) error { r.record("storage"); return nil },
		removeContainerID: func(ctx context.Context, _ string) error {
			r.record("rm")
			if r.rm != nil {
				return r.rm(ctx)
			}
			return nil
		},
		removeEndpoint: func(e operator.Endpoint) error {
			r.record("endpoint " + e.Incarnation)
			return nil
		},
		notice: func(text string) { r.record("notice: " + text) },
	}
}

func abandonedMissing(t *testing.T) *NoRuntimeSelection {
	return &NoRuntimeSelection{Box: "fixture", ContainerID: inactiveNativeFixture(t).ID, Err: fs.ErrNotExist}
}

var abandonedEffects = []string{"rm", "endpoint operator-incarnation", "socket remove", "folder remove"}

func hasAnyStep(steps []string, effects ...string) bool {
	for _, effect := range effects {
		if slices.Contains(steps, effect) {
			return true
		}
	}
	return false
}

// Start and removal run the same admission, socket included: start names
// recreate exactly when recreate's removal would be admitted (archyNino r1 1).
func TestAbandonedFirstStartStartAndRemovalAgree(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		set          func(r *abandonedRecorder)
	}{
		{"admitted", "", func(*abandonedRecorder) {}},
		{"a session socket", "holds a session socket", func(r *abandonedRecorder) {
			r.socketErr = errors.New("its socket directory holds a session socket, which only a started box has")
		}},
		{"a folder refusal", "runtime folder entry", func(r *abandonedRecorder) {
			r.admitErr = errors.New(`runtime folder entry "x" is not an entry yoloctl writes`)
		}},
		{"a running container", "is running", func(*abandonedRecorder) {}},
		{"a failed read", "inspect failed", func(r *abandonedRecorder) {
			r.inspectErr = func(int) error { return errors.New("inspect failed") }
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start, removal := &abandonedRecorder{t: t}, &abandonedRecorder{t: t}
			tc.set(start)
			tc.set(removal)
			startEnv, removalEnv := start.env(), removal.env()
			if tc.name == "a running container" {
				running := func(next func(context.Context, string) (*container.Details, error)) func(context.Context, string) (*container.Details, error) {
					return func(ctx context.Context, cid string) (*container.Details, error) {
						d, err := next(ctx, cid)
						if d != nil {
							d.Running, d.PID, d.InactiveTaskFieldsObserved = true, 42, false
						}
						return d, err
					}
				}
				startEnv.inspect, removalEnv.inspect = running(startEnv.inspect), running(removalEnv.inspect)
			}
			text := describeMissingRuntimeSelection(t.Context(), startEnv, abandonedMissing(t)).Error()
			prepared, err := prepareAbandonedFirstStartRemoval(t.Context(), removalEnv, "fixture", abandonedMissing(t).ContainerID, abandonedMissing(t))
			if tc.reason == "" {
				if err != nil || !strings.HasSuffix(text, "its first start was interrupted before it finished. yoloctl box recreate fixture creates it again") {
					t.Fatalf("an admitted box: start %q, removal %v", text, err)
				}
				if err := prepared.Close(); err != nil {
					t.Fatal(err)
				}
			} else {
				var refusal *RemovalAdmissionRefusal
				if !errors.As(err, &refusal) || !strings.Contains(err.Error(), tc.reason) {
					t.Fatalf("removal was not refused with %q: %v", tc.reason, err)
				}
				want := "box fixture has no current.json, the file that names the runtime it runs; it could not be confirmed as an interrupted first start: "
				if !strings.HasPrefix(text, want) || !strings.Contains(text, tc.reason) || strings.Contains(text, "recreate") {
					t.Fatalf("start text %q", text)
				}
			}
			for _, r := range []*abandonedRecorder{start, removal} {
				if hasAnyStep(r.steps, abandonedEffects...) {
					t.Fatalf("an admission had an effect: %v", r.steps)
				}
				opened := slices.Contains(r.steps, "folder admit") && r.admitErr == nil
				if opened && (!slices.Contains(r.steps, "folder close") || slices.Contains(r.steps, "socket open") != slices.Contains(r.steps, "socket close")) {
					t.Fatalf("an admission left a handle open: %v", r.steps)
				}
			}
		})
	}
}

func preparedAbandonedRemoval(t *testing.T, r *abandonedRecorder) *NativeContainerRemoval {
	t.Helper()
	removal, err := prepareAbandonedFirstStartRemoval(t.Context(), r.env(), "fixture", abandonedMissing(t).ContainerID, abandonedMissing(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = removal.Close() })
	r.steps = nil
	return removal
}

// The removal re-checks everything before its one engine effect, then runs
// create's leftover check and cleanup order (archyFable r1 3).
func TestAbandonedFirstStartRemovalOrder(t *testing.T) {
	r := &abandonedRecorder{t: t}
	removal := preparedAbandonedRemoval(t, r)
	if err := removal.Remove(t.Context()); err != nil {
		t.Fatal(err)
	}
	want := []string{"storage", "folder verify", "socket check", "inspect", "rm",
		"storage", "folder verify", "socket check", "endpoint operator-incarnation", "socket remove", "folder remove",
		"notice: " + abandonedFirstStartNotice("fixture")}
	if !slices.Equal(r.steps, want) {
		t.Fatalf("steps:\n%v\nwant:\n%v", r.steps, want)
	}
}

// A folder or container that changed after the admission refuses before the
// engine removal (archyNino r1 2): zero engine calls, and the text says the
// box was not removed.
func TestAbandonedFirstStartChangeAfterAdmissionPreventsTheEngineRemoval(t *testing.T) {
	for name, change := range map[string]func(r *abandonedRecorder){
		"the folder": func(r *abandonedRecorder) {
			r.folderErr = errors.New("its runtime folder changed after it was checked")
		},
		"the socket":    func(r *abandonedRecorder) { r.socketErr = errors.New("its socket directory holds a session socket") },
		"the container": func(r *abandonedRecorder) { r.laterChange = func(d *container.Details) { d.Running, d.PID = true, 42 } },
	} {
		t.Run(name, func(t *testing.T) {
			r := &abandonedRecorder{t: t}
			removal := preparedAbandonedRemoval(t, r)
			change(r)
			err := removal.Remove(t.Context())
			if err == nil || hasAnyStep(r.steps, abandonedEffects...) {
				t.Fatalf("a changed box was removed: %v %v", err, r.steps)
			}
			if text := removal.DescribeBoxFailure(t.Context(), err).Error(); !strings.HasSuffix(text, ". Box fixture was not removed") {
				t.Fatal(text)
			}
		})
	}
}

// A lost rm reply is unknown: it is returned as NativeEffectsUncertain, as the
// removal protocol does, nothing runs after it and nothing is retried
// (archyNino r1 3). Chat migration's text for it is the unknown outcome.
func TestAbandonedFirstStartLostRemovalReplyIsUnknown(t *testing.T) {
	shortRuntimeStepFailSafe(t, 50*time.Millisecond)
	r := &abandonedRecorder{t: t}
	r.rm = func(ctx context.Context) error {
		<-ctx.Done()
		return errors.New("signal: killed") // a killed engine call returns its exit error
	}
	removal := preparedAbandonedRemoval(t, r)
	err := removal.Remove(t.Context())
	var uncertain *NativeEffectsUncertain
	if !errors.As(err, &uncertain) {
		t.Fatalf("a lost rm reply was not unknown: %v", err)
	}
	if want := []string{"storage", "folder verify", "socket check", "inspect", "rm"}; !slices.Equal(r.steps, want) {
		t.Fatalf("steps after a lost rm reply: %v", r.steps)
	}
	if described := removal.DescribeBoxFailure(t.Context(), err); described != err {
		t.Fatalf("a lost rm reply was described: %v", described)
	}
	if err := removal.Remove(t.Context()); err == nil || slices.Index(r.steps, "rm") != len(r.steps)-1 || r.inspects != 2 {
		t.Fatalf("the removal ran again: %v %v", err, r.steps)
	}
}

// An rm the engine refused is described from the exact container's state;
// a failure after the rm ACK names the next step.
func TestAbandonedFirstStartRemovalFailureTexts(t *testing.T) {
	refused := func(t *testing.T, inspectAfter error) string {
		r := &abandonedRecorder{t: t}
		r.rm = func(context.Context) error { return errors.New("engine refused") }
		r.inspectErr = func(call int) error {
			if call > 2 {
				return inspectAfter
			}
			return nil
		}
		removal := preparedAbandonedRemoval(t, r)
		err := removal.Remove(t.Context())
		if hasAnyStep(r.steps, abandonedEffects[1:]...) {
			t.Fatalf("cleanup continued after a refused rm: %v", r.steps)
		}
		return removal.DescribeBoxFailure(t.Context(), err).Error()
	}
	if text := refused(t, nil); !strings.HasSuffix(text, "Box fixture was not removed; its container is still there, stopped") {
		t.Fatal(text)
	}
	if text := refused(t, errors.New("engine unavailable")); !strings.HasSuffix(text, "Box fixture's container may or may not have been removed; its state could not be confirmed. yoloctl box show fixture shows it") {
		t.Fatal(text)
	}
	r := &abandonedRecorder{t: t}
	r.rm = func(context.Context) error {
		r.folderErr = errors.New("its runtime folder changed after it was checked")
		return nil
	}
	removal := preparedAbandonedRemoval(t, r)
	err := removal.Remove(t.Context())
	if err == nil || hasAnyStep(r.steps, abandonedEffects[1:]...) {
		t.Fatalf("cleanup continued past a failed leftover check: %v %v", err, r.steps)
	}
	if text := removal.DescribeBoxFailure(t.Context(), err).Error(); !strings.HasSuffix(text, "Box fixture's container was removed; the rest of its interrupted first start's cleanup was not finished, and its runtime folder was left in place. yoloctl box recreate fixture creates the box again; yoloctl box destroy fixture removes it") {
		t.Fatal(text)
	}
}

// /run/yoloctl is a tmpfs: after a VM stop the box's socket directory is gone
// while its container survives. A missing directory holds no session socket:
// both entry points admit the box, the removal touches nothing there, and the
// directory must still be missing before and after the rm. Any other open
// error stays a refusal with its cause (archyFable r2).
func TestAbandonedFirstStartWithoutASocketDirectory(t *testing.T) {
	missingDirectory := func(string) (*os.File, error) { return nil, unix.ENOENT }
	appeared := func(t *testing.T) func(string) (*os.File, error) {
		directory := t.TempDir()
		return func(string) (*os.File, error) { return os.Open(directory) }
	}
	t.Run("missing throughout", func(t *testing.T) {
		start, removal := &abandonedRecorder{t: t, socketOpen: missingDirectory}, &abandonedRecorder{t: t, socketOpen: missingDirectory}
		if text := describeMissingRuntimeSelection(t.Context(), start.env(), abandonedMissing(t)).Error(); !strings.HasSuffix(text, "yoloctl box recreate fixture creates it again") {
			t.Fatalf("start: %s", text)
		}
		prepared := preparedAbandonedRemoval(t, removal)
		if err := prepared.Remove(t.Context()); err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(removal.steps, "rm") || !slices.Contains(removal.steps, "folder remove") || !strings.HasPrefix(removal.steps[len(removal.steps)-1], "notice: ") {
			t.Fatalf("steps: %v", removal.steps)
		}
	})
	t.Run("appeared before the rm", func(t *testing.T) {
		r := &abandonedRecorder{t: t, socketOpen: missingDirectory}
		removal := preparedAbandonedRemoval(t, r)
		r.socketOpen = appeared(t)
		err := removal.Remove(t.Context())
		if err == nil || !strings.Contains(err.Error(), "appeared after it was checked") || hasAnyStep(r.steps, abandonedEffects...) {
			t.Fatalf("removed past an appeared directory: %v %v", err, r.steps)
		}
	})
	t.Run("appeared after the rm", func(t *testing.T) {
		r := &abandonedRecorder{t: t, socketOpen: missingDirectory}
		removal := preparedAbandonedRemoval(t, r)
		r.rm = func(context.Context) error { r.socketOpen = appeared(t); return nil }
		err := removal.Remove(t.Context())
		if err == nil || !strings.Contains(err.Error(), "appeared after it was checked") || hasAnyStep(r.steps, abandonedEffects[1:]...) {
			t.Fatalf("cleanup continued past an appeared directory: %v %v", err, r.steps)
		}
	})
	t.Run("another open error", func(t *testing.T) {
		denied := func(string) (*os.File, error) { return nil, unix.EACCES }
		start, removal := &abandonedRecorder{t: t, socketOpen: denied}, &abandonedRecorder{t: t, socketOpen: denied}
		text := describeMissingRuntimeSelection(t.Context(), start.env(), abandonedMissing(t)).Error()
		_, err := prepareAbandonedFirstStartRemoval(t.Context(), removal.env(), "fixture", abandonedMissing(t).ContainerID, abandonedMissing(t))
		var refusal *RemovalAdmissionRefusal
		if !strings.HasSuffix(text, "could not be confirmed as an interrupted first start: permission denied") || !errors.As(err, &refusal) || !strings.Contains(err.Error(), "permission denied") {
			t.Fatalf("start %q, removal %v", text, err)
		}
	})
}

// The texts as the person reads them, composed with destroy's prefix and
// its admission sentence.
func TestAbandonedFirstStartTexts(t *testing.T) {
	missing := &NoRuntimeSelection{Box: "web", ContainerID: "cid", Err: fs.ErrNotExist}
	refusal := &RemovalAdmissionRefusal{Box: "web", Err: abandonedFirstStartRefusal(missing, errors.New("the box's container is running or its state could not be confirmed"))}
	destroy := fmt.Errorf("prepare removal of %s: %w", "web", DescribeBoxRemovalAdmission(refusal)).Error()
	want := "prepare removal of web: box web has no current.json, the file that names the runtime it runs; it could not be confirmed as an interrupted first start: the box's container is running or its state could not be confirmed. Box web was not removed; its container, session and port forwards were not touched"
	if destroy != want {
		t.Fatalf("destroy refusal:\n%s\nwant:\n%s", destroy, want)
	}
	if got := abandonedFirstStartNotice("web"); got != "Box web's first start had been interrupted before it finished; its container and runtime folder were removed." {
		t.Fatal(got)
	}
	if !errors.Is(refusal, fs.ErrNotExist) {
		t.Fatal("the refusal lost the read it started from")
	}
}
