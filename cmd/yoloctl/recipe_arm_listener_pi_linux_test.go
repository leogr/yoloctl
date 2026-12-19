package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/features"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/recipe"
	"github.com/spf13/cobra"
)

// installedPiSource decodes one file from the Pi chat runtime's image recipe.
func installedPiSource(t *testing.T, marker string) string {
	t.Helper()
	f, err := features.LookupRuntime(features.PiChatRuntime)
	if err != nil || f.Install == nil {
		t.Fatalf("Pi chat runtime: %v", err)
	}
	_, rest, ok := strings.Cut(f.Install.Dockerfile, "<<'"+marker+"'\n")
	body, _, found := strings.Cut(rest, marker+"\n")
	raw, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(body, "\n", ""))
	if !ok || !found || err != nil {
		t.Fatalf("installed %s: %v", marker, err)
	}
	return string(raw)
}

// piArmDriver runs the installed Pi observer and listener in Node.
type piArmDriver struct {
	in     io.WriteCloser
	mu     sync.Mutex
	events []map[string]string
	update chan struct{}
}

func (d *piArmDriver) send(t *testing.T, request map[string]string) {
	t.Helper()
	raw, _ := json.Marshal(request)
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, err := d.in.Write(append(raw, '\n')); err != nil {
		t.Error(err)
	}
}

func (d *piArmDriver) snapshot() []map[string]string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.events)
}

// until waits for the driver to report a matching event and returns all.
func (d *piArmDriver) until(ctx context.Context, t *testing.T, match func([]map[string]string) bool) []map[string]string {
	t.Helper()
	for {
		events := d.snapshot()
		if match(events) {
			return events
		}
		select {
		case <-d.update:
		case <-ctx.Done():
			t.Fatalf("Pi driver events: %v", events)
		}
	}
}

func countPi(events []map[string]string, key, value string) int {
	n := 0
	for _, e := range events {
		if v, ok := e[key]; ok && (value == "" || v == value) {
			n++
		}
	}
	return n
}

// An enrolled Pi resume reaches subscribe with a pending batch P: the
// automatic recipe's real status parser lets P through capture and both
// input checks, the installed listener starts one subscriber whose first
// notice N reaches Pi before its registration is seen, and the listener's
// own report proves the registration while N is still unacknowledged.
func TestRecipeArmListenerPiResumeStartsThroughPendingBatch(t *testing.T) {
	t.Run("builtin", func(t *testing.T) { checkPiPendingResume(t, false) })
	t.Run("copy after role restart", func(t *testing.T) { checkPiPendingResume(t, true) })
}

func checkPiPendingResume(t *testing.T, restart bool) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js is required for the Pi listener fixture")
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	previous := controllerTargetForCommand
	t.Cleanup(func() { controllerTargetForCommand = previous })
	const (
		p           = "7e9f4b0d-505d-497b-8547-86c2f887dca6"
		n           = "22222222-2222-4222-8222-222222222222"
		mentionID   = "33333333-3333-4333-8333-333333333333"
		piSession   = "0f8fad5b-d9cb-469f-a165-70867728950e"
		launchToken = "fixture-launch"
	)
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	// Registered first, so it runs after the driver's own shutdown below.
	t.Cleanup(cancel)

	dir := t.TempDir()
	write := func(name, content string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	read := func(name string) string {
		raw, _ := os.ReadFile(filepath.Join(dir, name))
		return string(raw)
	}
	lines := func(name string) []string { return strings.Fields(strings.ReplaceAll(read(name), " ", "_")) }
	fake, err := os.ReadFile("../../internal/features/testdata/pi-airc-fake.cjs")
	if err != nil {
		t.Fatal(err)
	}
	sink, err := os.ReadFile("../../internal/features/opencode-delivery-sink.mjs")
	if err != nil {
		t.Fatal(err)
	}
	write("airc", string(fake), 0o700)
	write("sink.mjs", string(sink), 0o600)
	airc, sinkPath := filepath.Join(dir, "airc"), filepath.Join(dir, "sink.mjs")
	snapshot := filepath.Join(dir, "session.json")
	observer := strings.NewReplacer(
		`"/run/yoloctl/agent/pi-recipe/session.json"`, strconvQuote(snapshot),
		`"/usr/local/libexec/yoloctl/agent-observe"`, `"/bin/true"`,
	).Replace(installedPiSource(t, "PI_RECIPE_OBSERVE"))
	listener := strings.NewReplacer(
		`"/usr/local/share/yoloctl/opencode-chat-delivery/sink.mjs"`, strconvQuote(sinkPath),
		`"/usr/local/lib/airc/bin/airc"`, strconvQuote(airc),
	).Replace(installedPiSource(t, "PI_AIRC_LISTENER"))
	if !strings.Contains(listener, sinkPath) || !strings.Contains(listener, airc) || !strings.Contains(observer, snapshot) {
		t.Fatal("the installed Pi sources no longer name the replaced paths")
	}
	write("pi-recipe-observe.mjs", observer, 0o600)
	write("pi-airc-listener.mjs", listener, 0o600)

	membership := managedchat.NewID()
	account, err := managedchat.AuthAccount(membership)
	if err != nil {
		t.Fatal(err)
	}
	store := filepath.Join(dir, "member-store")
	pendingRow := "delivery: cursor=7 pending=" + p + " since=2026-12-17T10:00:00.000Z events=8..10 last=none"
	notice := "[airc id=" + n + " session=space events=0]\n" +
		"! delivery settings: account=" + account + " nick=pi wake=messages max-bytes=8192 wrap=off min-interval=0\n" +
		"! Skipped pending batch " + p + ". Use airc show space REF for each reference. m:fixtureNoticeRef000001\n"
	write("account", account, 0o600)
	write("selected-store", store, 0o600)
	write("delivery", pendingRow, 0o600)
	write("first", notice, 0o600)
	write("first-delivery", "delivery: cursor=7 pending="+n+" since=2026-12-17T10:00:01.000Z events=8..10 last="+p+" skipped=2026-12-17T10:00:01.000Z", 0o600)
	// Hold every status read that sees the subscriber until N reached Pi.
	write("hold", "", 0o600)

	// Not bound to the test context: its shutdown must stop the subscriber
	// after the test context ends.
	cmd := exec.Command(node, "../../internal/features/testdata/pi-arm-driver.mjs",
		filepath.Join(dir, "pi-recipe-observe.mjs"), piSession)
	cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "PI_FAKE_AIRC_DIR="+dir,
		"YOLOCTL_CHAT_CONFIG=/var/lib/yoloctl/box-data/chat-member/client.toml",
		observe.PiRecipeBindingEnv+"="+observe.PiRecipeBinding(launchToken), "YOLOCTL_AGENT_GEN=3")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	driver := &piArmDriver{in: in, update: make(chan struct{}, 1)}
	go func() {
		scanner := bufio.NewScanner(out)
		scanner.Buffer(make([]byte, 64<<10), 64<<10)
		for scanner.Scan() {
			var e map[string]any
			if json.Unmarshal(scanner.Bytes(), &e) != nil {
				continue
			}
			flat := map[string]string{}
			for k, v := range e {
				flat[k], _ = v.(string)
			}
			driver.mu.Lock()
			driver.events = append(driver.events, flat)
			driver.mu.Unlock()
			select {
			case driver.update <- struct{}{}:
			default:
			}
		}
	}()
	t.Cleanup(func() {
		_ = in.Close()
		if err := cmd.Wait(); err != nil {
			t.Errorf("Pi driver: %v\n%s", err, stderr.String())
		}
		if _, err := os.Stat(filepath.Join(dir, "lease")); !os.IsNotExist(err) {
			t.Error("Pi shutdown left the subscriber running")
		}
	})
	driver.until(ctx, t, func(e []map[string]string) bool { return countPi(e, "ready", "") > 0 })

	// The listener's own report, decoded as the controller reads it.
	readReport := func() (*observe.PiRecipeEvidence, error) {
		var report struct {
			observe.PiRecipeEvidence
			Binding string `json:"binding"`
		}
		dec := json.NewDecoder(strings.NewReader(read("session.json")))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&report); err != nil {
			return nil, err
		}
		if report.Binding != observe.PiRecipeBinding(launchToken) {
			return nil, io.ErrUnexpectedEOF
		}
		return &report.PiRecipeEvidence, nil
	}
	piReport := func() *observe.PiRecipeEvidence {
		t.Helper()
		r, err := readReport()
		if err != nil {
			t.Fatalf("Pi report: %v", err)
		}
		return r
	}
	sessionHash := sha256.Sum256([]byte(piSession))
	if r := piReport(); r.Session != hex.EncodeToString(sessionHash[:]) || !r.NewSessionReady || r.ListenerPID != 0 {
		t.Fatalf("Pi startup report: %+v", r)
	}

	gen := uint64(3)
	at := time.Now().UTC()
	fixture := newArmRecipeFixture(t, "pi")
	fixture.onEnter = func(text string) { driver.send(t, map[string]string{"op": "command", "text": text}) }
	box := exactBox(gen, exactHolder, exactHolder)
	box.Config = &agentbox.Config{Name: box.Name, Agent: "pi", Account: "agent-account", Role: "coordinator", ID: agentbox.NewIdentity()}
	box.Conversation.Provider, box.Conversation.Tracked = "pi", true
	box.Conversation.Launch.Kind = agentsession.KindResume
	box.Declaration = boxstate.DeclarationDeclared
	roomID := managedchat.NewID()
	enrollment := controller.ListenerEnrollment{RoomID: roomID, MemberID: membership, Wake: armFixtureWake}
	if restart {
		enrollment = restartedRecipeListener(t, &box, roomID, membership)
	}
	room := managedchat.Status{Room: &managedchat.Room{ID: roomID},
		Members: []managedchat.MemberStatus{{ID: membership, BoxID: box.Config.ID, Name: box.Name, Bound: true}}}
	var statusMu sync.Mutex
	var statuses []string // the delivery row of each status read, before or after Enter
	controllerTargetForCommand = func(context.Context, *cobra.Command) (controllerTarget, error) {
		return controllerTarget{Space: "dev", Call: func(ctx context.Context, req controller.Request, streams controller.ClientIO) error {
			proof := &controller.TriggerProof{Source: box.Name, Declaration: box.Config.ID, Holder: exactHolder,
				Listener: &controller.TriggerListenerProof{Generation: gen, Default: true}}
			if !defaultListenerRequestAllowed(proof, req) {
				t.Errorf("the shipped recipe requested an operation outside the default grant: %+v", req)
				return io.ErrUnexpectedEOF
			}
			switch req.Method {
			case "box.inventory":
				view := controllerBoxView{State: box, Config: box.Config, RecipeReadAt: at}
				conversation := *box.Conversation
				conversation.Current = &agentsession.CurrentView{ID: armFixtureID, Generation: gen, At: at}
				conversation.Observed = &agentsession.ObservedView{Generation: gen, Live: "current", Health: string(observe.HealthOK),
					State: &agentsession.StateView{Kind: "idle"}}
				view.State.Conversation = &conversation
				if view.PiRecipe, err = readReport(); err != nil {
					return err
				}
				return json.NewEncoder(streams.Out).Encode([]controllerBoxView{view})
			case "chat.status":
				return json.NewEncoder(streams.Out).Encode(room)
			case "box.attach":
				if !slices.Equal(req.Args, []string{box.Name}) || !slices.Equal(req.Flags["chat-generation"], []string{"3"}) ||
					!slices.Equal(req.Flags["chat-holder"], []string{exactHolder}) {
					t.Errorf("wrong attachment %+v", req)
					return io.ErrUnexpectedEOF
				}
				return fixture.serve(streams)
			case "box.exec":
				if !slices.Equal(req.Args[1:], []string{"airc", "status", "space"}) {
					t.Errorf("unexpected exec %+v", req)
					return io.ErrUnexpectedEOF
				}
				// The recipe parses the same client the listener reads.
				status := exec.CommandContext(ctx, node, airc, "status", "space")
				status.Env = append(os.Environ(), "PI_FAKE_AIRC_DIR="+dir)
				body, err := status.Output()
				if err != nil {
					return err
				}
				for line := range strings.SplitSeq(string(body), "\n") {
					if strings.HasPrefix(line, "delivery: ") {
						statusMu.Lock()
						statuses = append(statuses, map[bool]string{false: "before", true: "after"}[fixture.entered.Load() != 0]+" "+line)
						statusMu.Unlock()
					}
				}
				_, _ = streams.Out.Write(body)
				record := slog.NewRecord(at, slog.LevelDebug, "Remote command exited", 0)
				record.AddAttrs(slog.Int(ExecExitStatusKey, 0))
				return streams.Log.Handle(ctx, record)
			}
			t.Errorf("unexpected request %s", req.Method)
			return io.ErrUnexpectedEOF
		}}, nil
	}
	runAutomatic := func() recipe.Result {
		t.Helper()
		argv, ok, err := bindTriggerAction(box.Name, defaultListenerEntry(enrollment.Wake), &triggerValues{})
		if err != nil || !ok {
			t.Fatalf("default binding: %v, %v", ok, err)
		}
		snapshot, err := recipe.NamedSnapshot(t.TempDir(), armListenerRecipe, controller.MaxDocument)
		if err != nil {
			t.Fatal(err)
		}
		client := &triggerClient{startup: triggerClientInput{Recipe: &snapshot, Listener: &triggerListenerTarget{
			Enrollment: enrollment,
			BoxID:      box.Config.ID, Holder: exactHolder, Generation: gen,
		}}}
		cmd := newRecipeCmd()
		cmd.SilenceUsage, cmd.SilenceErrors = true, true
		cmd.SetContext(context.WithValue(ctx, triggerClientKey{}, client))
		out, _, err := execCmd(t, cmd, "", append(argv[1:], "--json")...)
		var result recipe.Result
		if jsonErr := json.Unmarshal([]byte(out), &result); jsonErr != nil || err != nil {
			t.Fatalf("recipe: %v %v\n%s\n%s", err, jsonErr, out, stderr.String())
		}
		return result
	}

	result := runAutomatic()
	if result.Outcome != recipe.OutcomeOK || result.Outputs["listener"] != "armed" || result.Outputs["observed"] != "submitted" ||
		!slices.Equal(fixture.inputs, fixture.wantInputs("space")) {
		t.Fatalf("automatic resume result = %+v, input = %q", result, fixture.inputs)
	}
	statusMu.Lock()
	seen := slices.Clone(statuses)
	statusMu.Unlock()
	before := 0
	for _, s := range seen {
		if strings.HasPrefix(s, "before ") {
			if !strings.Contains(s, " pending="+p+" ") {
				t.Fatalf("a read before Enter did not carry P: %q", seen)
			}
			before++
		}
	}
	// Capture, the check before typing and the check before Enter.
	if before < 3 || !slices.ContainsFunc(seen, func(s string) bool { return strings.HasPrefix(s, "after ") && strings.Contains(s, " pending="+n+" ") }) {
		t.Fatalf("status reads = %q", seen)
	}
	var lease struct {
		PID   int      `json:"pid"`
		Args  []string `json:"args"`
		Store string   `json:"store"`
		Since string   `json:"since"`
	}
	if err := json.Unmarshal([]byte(read("lease")), &lease); err != nil {
		t.Fatal(err)
	}
	r := piReport()
	since, _ := time.Parse(time.RFC3339Nano, lease.Since)
	if r.ListenerPID != lease.PID || !r.ListenerSince.Equal(since) || r.Session != hex.EncodeToString(sessionHash[:]) ||
		lease.Store != store || !slices.Equal(lease.Args[:4], []string{"subscribe", "space", "--wake", armFixtureWake}) {
		t.Fatalf("report %+v does not match the registration %+v", r, lease)
	}
	// The recipe can return before Pi reports the command done.
	events := driver.until(ctx, t, func(e []map[string]string) bool {
		return countPi(e, "sent", "") == 1 && countPi(e, "done", "command") == 1
	})
	if len(lines("subscribe-calls")) != 1 || countPi(events, "sent", notice) != 1 || read("sink-exits") != "" {
		t.Fatalf("one kickoff, one subscriber and N held: subscribers %q, events %v, sink exits %q",
			read("subscribe-calls"), events, read("sink-exits"))
	}

	// Observing again launches nothing and needs no input.
	again := runAutomatic()
	if again.Outcome != recipe.OutcomeOK || again.Outputs["listener"] != "armed" || again.Outputs["observed"] != "not_submitted" ||
		len(fixture.inputs) != 2 || len(lines("subscribe-calls")) != 1 {
		t.Fatalf("second observation = %+v, input = %q, subscribers %q", again, fixture.inputs, read("subscribe-calls"))
	}

	// Wrong role, text or session cannot release N: its hand-off still waits
	// for Pi after each one. The sink's exit is recorded only later.
	waiting := func() string {
		t.Helper()
		n := countPi(driver.snapshot(), "done", "pending")
		driver.send(t, map[string]string{"op": "pending"})
		events := driver.until(ctx, t, func(e []map[string]string) bool { return countPi(e, "done", "pending") == n+1 })
		for i := len(events) - 1; i >= 0; i-- {
			if events[i]["done"] == "pending" {
				return events[i]["waiting"]
			}
		}
		return ""
	}
	if got := waiting(); got != "1" {
		t.Fatalf("N is not waiting for Pi: %q", got)
	}
	for i, wrong := range []map[string]string{
		{"op": "message_start", "role": "assistant", "text": notice, "session": piSession},
		{"op": "message_start", "role": "user", "text": notice + "edited", "session": piSession},
		{"op": "message_start", "role": "user", "text": notice, "session": "other-session"},
	} {
		driver.send(t, wrong)
		driver.until(ctx, t, func(e []map[string]string) bool { return countPi(e, "done", "message_start") == i+1 })
		if got := waiting(); got != "1" {
			t.Fatalf("a mismatched event released N: %v, waiting %q", wrong, got)
		}
	}
	driver.send(t, map[string]string{"op": "message_start", "role": "user", "text": notice, "session": piSession})
	driver.until(ctx, t, func(e []map[string]string) bool { return countPi(e, "done", "message_start") == 4 })
	if got := waiting(); got != "0" {
		t.Fatalf("the matching event did not settle N: waiting %q", got)
	}

	// The next mention follows N's acceptance on the same subscription.
	mention := "[airc id=" + mentionID + " session=space]\nm:fixtureMentionRef00001 #dev lead(mlead): @pi next\n"
	write("next", mention, 0o600)
	if err := syscall.Kill(lease.PID, syscall.SIGUSR1); err != nil {
		t.Fatal(err)
	}
	driver.until(ctx, t, func(e []map[string]string) bool { return countPi(e, "sent", mention) == 1 })
	if !slices.Equal(lines("sink-exits"), []string{n + "_0"}) {
		t.Fatalf("N was not accepted before the mention: %q", read("sink-exits"))
	}
	driver.send(t, map[string]string{"op": "message_start", "role": "user", "text": mention, "session": piSession})
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for len(lines("sink-exits")) < 2 {
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatalf("the mention was not accepted: %q", read("sink-exits"))
		}
	}
	if !slices.Equal(lines("sink-exits"), []string{n + "_0", mentionID + "_0"}) || len(lines("subscribe-calls")) != 1 {
		t.Fatalf("sink exits %q, subscribers %q", read("sink-exits"), read("subscribe-calls"))
	}
	if r := piReport(); r.ListenerPID != lease.PID {
		t.Fatalf("the listener changed: %+v", r)
	}
}

func strconvQuote(s string) string {
	raw, _ := json.Marshal(s)
	return string(raw)
}
