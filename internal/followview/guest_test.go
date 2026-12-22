package followview

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/filelink"
	"golang.org/x/sys/unix"
)

// guestChildEnv selects TestGuestReaderChild and carries its fixture: the
// test binary runs the real reader as an explicitly selected test, never
// with CLI arguments.
const guestChildEnv = "YOLOCTL_TEST_FOLLOW_GUEST"

// guestFixture is how a test's local guest differs from the real reader:
// another guest's bytes, a request counter, a replaced or duplicated reply,
// a request it never answers, a descriptor limit, or short watchdogs.
type guestFixture struct {
	Stream     bool
	PathSuffix string
	Calls      string
	Reply      string
	ReplyFill  int // a reply of this many x bytes
	Duplicate  bool
	HangNumber uint64
	NoFile     uint64
	Watchdog   time.Duration
	HangOp     string
	// Requests appends each request's JSON, one per line, to this file.
	Requests string
	// Old answers as a reader that predates Query.Reusable and Query.Reuse.
	Old bool
}

func TestGuestReaderChild(t *testing.T) {
	raw := os.Getenv(guestChildEnv)
	if raw == "" {
		t.Skip("the Follow reader's test guest only")
	}
	var fx guestFixture
	if err := json.Unmarshal([]byte(raw), &fx); err != nil {
		panic(err)
	}
	if fx.NoFile > 0 {
		if err := unix.Setrlimit(unix.RLIMIT_NOFILE, &unix.Rlimit{Cur: fx.NoFile, Max: fx.NoFile}); err != nil {
			panic(err)
		}
	}
	answer := guestReply
	guestReply = func(data []byte, numbered bool, dog *watchdog) []byte {
		var req guestRequest
		_ = json.Unmarshal(data, &req)
		if fx.Calls != "" {
			f, err := os.OpenFile(fx.Calls, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
			if err == nil {
				_, _ = f.WriteString("x")
				_ = f.Close()
			}
		}
		if fx.Requests != "" {
			f, err := os.OpenFile(fx.Requests, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
			if err == nil {
				_, _ = f.Write(append(bytes.TrimSpace(data), '\n'))
				_ = f.Close()
			}
		}
		if fx.Old {
			req.Reusable, req.Reuse = false, nil
			data, _ = json.Marshal(req)
		}
		if fx.HangNumber != 0 && req.Number == fx.HangNumber {
			select {}
		}
		if fx.HangOp != "" && req.Op == fx.HangOp {
			dog.arm(req.Op)
			select {}
		}
		if fx.Reply != "" {
			return []byte(fx.Reply)
		}
		if fx.ReplyFill > 0 {
			return bytes.Repeat([]byte("x"), fx.ReplyFill)
		}
		if fx.PathSuffix != "" {
			req.Path += fx.PathSuffix
			data, _ = json.Marshal(req)
		}
		reply := answer(data, numbered, dog)
		if fx.Duplicate {
			reply = append(append(reply, '\n'), reply...)
		}
		return reply
	}
	os.Exit(serveGuest(os.Stdin, os.Stdout, fx.Stream, &watchdog{scale: fx.Watchdog}))
}

// guestCommand starts the test guest for the reader's exact arguments.
func guestCommand(ctx context.Context, fx guestFixture, args ...string) *exec.Cmd {
	if !IsGuestReader(args) {
		panic(fmt.Sprintf("not the reader's arguments: %q", args))
	}
	fx.Stream = len(args) == 3
	encoded, err := json.Marshal(fx)
	if err != nil {
		panic(err)
	}
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestGuestReaderChild$")
	cmd.Env = append(os.Environ(), guestChildEnv+"="+string(encoded))
	return cmd
}

func guestCommandWith(fx guestFixture) Command {
	return func(ctx context.Context, args ...string) *exec.Cmd { return guestCommand(ctx, fx, args...) }
}

func TestGuestReaderArgumentsAreExact(t *testing.T) {
	for _, args := range [][]string{GuestReaderArgs(false), GuestReaderArgs(true)} {
		if !IsGuestReader(args) {
			t.Fatalf("own form refused: %q", args)
		}
	}
	for _, args := range [][]string{
		{"follow"}, {"follow", "--internal-vm-reader", "--stream", "x"}, {"follow", "--internal-vm-reader", "x"},
		{"follow", "x", "--internal-vm-reader"}, {"--internal-vm-reader"}, {"follow", "--stream"},
	} {
		if IsGuestReader(args) {
			t.Fatalf("accepted %q", args)
		}
	}
}

// One request through the real reader in this process.
func guestCall(t *testing.T, req guestRequest) map[string]any {
	t.Helper()
	data, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if status := serveGuest(bytes.NewReader(data), &out, false, &watchdog{}); status != 0 {
		t.Fatalf("status %d", status)
	}
	var reply map[string]any
	if err := json.Unmarshal(out.Bytes(), &reply); err != nil {
		t.Fatalf("%v: %q", err, out.Bytes())
	}
	return reply
}

func TestGuestRequestsAndRefusals(t *testing.T) {
	root := fixtureDir(t)
	other := fixtureDir(t)
	file := filepath.Join(root, "dir", "doc.md")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, file, []byte("doc"))
	writeFixture(t, filepath.Join(other, "secret"), []byte("outside"))
	if err := os.Symlink(filepath.Join(other, "secret"), filepath.Join(root, "leaf-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, filepath.Join(root, "dir-link")); err != nil {
		t.Fatal(err)
	}
	refused := func(name string, req guestRequest, want string) {
		t.Helper()
		reply := guestCall(t, req)
		text, _ := reply["error"].(string)
		if !strings.Contains(text, want) || !strings.HasSuffix(text, "; use the direct path within a current grant (symlink components are refused)") {
			t.Fatalf("%s: %v", name, reply)
		}
	}
	roots := []string{root}
	refused("unknown operation", guestRequest{Op: "write", Path: file, Roots: roots}, "unknown follow operation")
	refused("revoked grant", guestRequest{Op: "read", Path: file}, "outside the current space grants")
	refused("unclean", guestRequest{Op: "read", Path: root + "/dir/../dir/doc.md", Roots: roots}, "absolute, clean path")
	refused("relative", guestRequest{Op: "read", Path: "dir/doc.md", Roots: roots}, "absolute, clean path")
	refused("navigation root", guestRequest{Op: "read", Path: file, Roots: roots, NavigationRoot: filepath.Join(root, "elsewhere")}, "navigation root")
	refused("linked leaf", guestRequest{Op: "read", Path: filepath.Join(root, "leaf-link"), Roots: roots}, "leaf-link")
	refused("linked ancestor", guestRequest{Op: "read", Path: filepath.Join(root, "dir-link", "secret"), Roots: roots}, "dir-link")
	refused("grant directory", guestRequest{Op: "read", Path: root, Roots: roots}, "not the grant directory")
	refused("directory", guestRequest{Op: "read", Path: filepath.Dir(file), Roots: roots}, "regular file")
	refused("picture directory", guestRequest{Op: "read-image", Path: filepath.Dir(file), Roots: roots}, "regular file")
	fifo := filepath.Join(root, "fifo")
	if err := unix.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	refused("FIFO", guestRequest{Op: "read", Path: fifo, Roots: roots}, "regular file")

	// A newer host may send fields this reader does not know.
	data := fmt.Appendf(nil, `{"op":"read","path":%q,"roots":[%q],"future":{"x":1}}`, file, root)
	var out bytes.Buffer
	if serveGuest(bytes.NewReader(data), &out, false, &watchdog{}) != 0 || !bytes.Contains(out.Bytes(), []byte(`"changed":true`)) {
		t.Fatalf("unknown field: %s", out.Bytes())
	}
	// The longest grant decides, also when a shorter one contains it.
	if reply := guestCall(t, guestRequest{Op: "read", Path: file, Roots: []string{"/", root}}); reply["error"] != nil {
		t.Fatal(reply)
	}
	// Probes: each path on its own, no content.
	probe := guestCall(t, guestRequest{Op: "probe", Path: file, Roots: roots, NavigationRoot: root,
		Paths: []string{file, filepath.Join(root, "leaf-link"), filepath.Join(root, "missing"), filepath.Join(other, "secret")}})
	probes, _ := probe["probes"].(map[string]any)
	if len(probes) != 4 || probes[file] != "" || probes[filepath.Join(root, "leaf-link")] == "" ||
		probes[filepath.Join(root, "missing")] == "" || !strings.Contains(fmt.Sprint(probes[filepath.Join(other, "secret")]), "navigation root") {
		t.Fatalf("mixed probes: %v", probe)
	}
	many := make([]string, guestProbeLimit+1)
	for i := range many {
		many[i] = file
	}
	refused("too many probes", guestRequest{Op: "probe", Path: file, Roots: roots, Paths: many}, "too many navigation targets")
}

func TestGuestListingDistinguishesReadErrorFromEmptyDirectory(t *testing.T) {
	dir, err := os.Open(fixtureDir(t))
	if err != nil {
		t.Fatal(err)
	}
	entries, listErr := guestListEntries(dir, "")
	if err := dir.Close(); err != nil {
		t.Fatal(err)
	}
	if listErr != nil || len(entries) != 0 {
		t.Fatalf("empty directory: entries=%v, err=%v", entries, listErr)
	}
	if entries, err := guestListEntries(dir, ""); err == nil || entries != nil {
		t.Fatalf("closed directory: entries=%v, err=%v", entries, err)
	}
}

func TestGuestListing(t *testing.T) {
	root := fixtureDir(t)
	for _, name := range []string{"b.md", "a.md", ".hidden", "tab\tname"} {
		writeFixture(t, filepath.Join(root, name), nil)
	}
	if err := os.Mkdir(filepath.Join(root, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("a.md", filepath.Join(root, "link.md")); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(filepath.Join(root, "fifo"), 0o600); err != nil {
		t.Fatal(err)
	}
	list := func(prefix string) string {
		t.Helper()
		reply := guestCall(t, guestRequest{Op: "list", Path: root, Roots: []string{root}, Prefix: prefix})
		if reply["error"] != nil {
			t.Fatal(reply)
		}
		return fmt.Sprint(reply["entries"])
	}
	// The grant itself can be listed; links, specials and odd names are not.
	if got := list(""); got != "[a.md b.md sub/]" {
		t.Fatal(got)
	}
	if got := list("."); got != "[.hidden]" {
		t.Fatal(got)
	}
	if got := list("s"); got != "[sub/]" {
		t.Fatal(got)
	}
	big := filepath.Join(root, "sub")
	for i := range guestListLimit + 40 {
		writeFixture(t, filepath.Join(big, fmt.Sprintf("f%04d", i)), nil)
	}
	reply := guestCall(t, guestRequest{Op: "list", Path: big, Roots: []string{root}})
	entries, _ := reply["entries"].([]any)
	if len(entries) != guestListLimit {
		t.Fatalf("listed %d entries", len(entries))
	}
}

func TestGuestPictureLimit(t *testing.T) {
	root := fixtureDir(t)
	exact := bytes.Repeat([]byte{7}, imageBytes)
	writeFixture(t, filepath.Join(root, "exact.png"), exact)
	writeFixture(t, filepath.Join(root, "over.png"), append(exact, 7))
	reply := guestCall(t, guestRequest{Op: "read-image", Path: filepath.Join(root, "exact.png"), Roots: []string{root}})
	data, err := base64.StdEncoding.DecodeString(fmt.Sprint(reply["image"]))
	sum := sha256.Sum256(exact)
	if err != nil || !bytes.Equal(data, exact) || reply["size"] != float64(imageBytes) || reply["hash"] != hex.EncodeToString(sum[:]) {
		t.Fatalf("exact-limit picture: size %v err %v", reply["size"], err)
	}
	reply = guestCall(t, guestRequest{Op: "read-image", Path: filepath.Join(root, "over.png"), Roots: []string{root}})
	if text := fmt.Sprint(reply["error"]); !strings.HasPrefix(text, imageTooLargeText) {
		t.Fatalf("oversized picture: %s", text)
	}
}

// A framed reply echoes its request's number, a refusal included; a
// request that is not JSON still gets a framed refusal.
func TestGuestStreamFraming(t *testing.T) {
	root := fixtureDir(t)
	writeFixture(t, filepath.Join(root, "f"), []byte("x"))
	in := fmt.Sprintf("{\"number\":7,\"op\":\"read\",\"path\":%q,\"roots\":[%q]}\n{\"number\":8,\"op\":\"nope\"}\n{\n", filepath.Join(root, "f"), root)
	var out bytes.Buffer
	if status := serveGuest(strings.NewReader(in), &out, true, &watchdog{}); status != 0 {
		t.Fatal(status)
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("%d replies: %q", len(lines), out.String())
	}
	for i, want := range []string{`"number":7`, `"number":8`, `"number":0`} {
		var reply guestResponse
		if err := decodeResponseLine(lines[i]); err != nil || !strings.Contains(lines[i], want) {
			t.Fatalf("reply %d: %s (%v)", i, lines[i], err)
		}
		_ = json.Unmarshal([]byte(lines[i]), &reply)
		if (i == 0) != (reply.Error == "") {
			t.Fatalf("reply %d: %s", i, lines[i])
		}
	}
}

// decodeResponseLine is the host's own check of one reply.
func decodeResponseLine(line string) error {
	_, err := decodeResponse([]byte(line))
	return err
}

func TestGuestWatchdogBudgets(t *testing.T) {
	for op, want := range map[string]time.Duration{
		"read": 5 * time.Second, "list": 5 * time.Second, "": 5 * time.Second,
		"probe": 2 * time.Minute, "read-image": 2 * time.Minute,
	} {
		if got := guestBudget(op); got != want {
			t.Fatalf("%q: %v, want %v", op, got, want)
		}
	}
	// A request that outlives its budget ends the reader; a finished one,
	// and the wait for the next request, end nothing.
	fired := make(chan string, 4)
	old := guestExit
	t.Cleanup(func() { guestExit = old })
	guestExit = func(op string, budget time.Duration) { fired <- fmt.Sprint(op, " ", budget) }
	dog := &watchdog{scale: 20 * time.Millisecond}
	dog.arm("read")
	dog.disarm()
	time.Sleep(60 * time.Millisecond)
	select {
	case got := <-fired:
		t.Fatalf("a disarmed request fired: %s", got)
	default:
	}
	dog.arm("probe")
	select {
	case got := <-fired:
		if got != "probe 2m0s" {
			t.Fatal(got)
		}
	case <-time.After(time.Minute):
		t.Fatal("a stuck request was not ended")
	}
}

// The real process ends on a stuck request, and a retained reader waiting
// for its next request outlives a budget.
func TestGuestWatchdogEndsTheProcess(t *testing.T) {
	root := fixtureDir(t)
	path := filepath.Join(root, "f")
	writeFixture(t, path, []byte("x"))
	r := VMReader{Path: path, ReadBudget: readerFailSafe,
		Authority: func(context.Context) (VMAccess, error) {
			return VMAccess{Roots: []string{root}, Backend: "firecracker", Disk: "A"}, nil
		},
		Command: guestCommandWith(guestFixture{Watchdog: time.Second, HangOp: "probe"}),
	}.ForView()
	t.Cleanup(r.Close)
	if _, err := r.Read(t.Context(), Query{}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2500 * time.Millisecond) // idle well past the shrunken budget
	if _, err := r.Read(t.Context(), Query{}); err != nil || r.session.process == nil {
		t.Fatalf("idle retained reader: %v", err)
	}
	started := time.Now()
	_, _, err := r.call(t.Context(), guestRequest{Op: "probe", Path: path, Paths: []string{path}}, replyLimit)
	if err == nil || !strings.Contains(err.Error(), "probe did not finish within 2m0s") || time.Since(started) > time.Minute {
		t.Fatalf("stuck probe: %v after %v", err, time.Since(started))
	}
}

// Execute-only ancestors: the reader walks with search-only handles.
func TestGuestSearchOnlyAncestor(t *testing.T) {
	if runtime.GOOS != "linux" || os.Geteuid() == 0 {
		t.Skip("search-only directory handles are Linux O_PATH; root ignores the mode")
	}
	root := fixtureDir(t)
	dir := filepath.Join(root, "x")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(dir, "f"), []byte("ok"))
	if err := os.Chmod(dir, 0o100); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if reply := guestCall(t, guestRequest{Op: "read", Path: filepath.Join(dir, "f"), Roots: []string{root}}); reply["error"] != nil {
		t.Fatal(reply)
	}
}

// guestCalls counts the requests a test guest answered.
func guestCalls(t *testing.T, path string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return len(data)
}

// A space that selects another build names the remedy only when a reader
// attempt ended without a valid reply: not on success, not for a file
// refusal, not for the caller's cancellation, and never for the same build.
func TestReaderRemedyOnlyWithoutAValidReply(t *testing.T) {
	const remedy = "space s selects controller bundle old; this CLI is new; run yoloctl space start s --update-controller"
	root := fixtureDir(t)
	path := filepath.Join(root, "file")
	writeFixture(t, path, []byte("ok"))
	writeFixture(t, filepath.Join(root, "target"), []byte("t"))
	if err := os.Symlink(filepath.Join(root, "target"), filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	oldBuild := func(ctx context.Context, _ ...string) *exec.Cmd {
		return exec.CommandContext(ctx, "sh", "-c", `echo 'Error: unknown flag: --internal-vm-reader' >&2; exit 1`)
	}
	for _, backend := range []string{"lima", "firecracker"} {
		for _, tc := range []struct {
			name    string
			remedy  string
			command Command
			path    string
			want    string // "" means success
			resolve bool
		}{
			{"other build, valid reply", remedy, guestCommandWith(guestFixture{}), path, "", false},
			{"other build, no reply", remedy, oldBuild, path, "unknown flag: --internal-vm-reader", true},
			{"other build, invalid reply", remedy, guestCommandWith(guestFixture{Reply: "{"}), path, "reader response", true},
			{"same or unknown build, no reply", "", oldBuild, path, "unknown flag: --internal-vm-reader", true},
			{"other build, file refusal", remedy, guestCommandWith(guestFixture{}), filepath.Join(root, "link"), "direct path", false},
		} {
			t.Run(backend+"/"+tc.name, func(t *testing.T) {
				resolutions := 0
				r := VMReader{Path: tc.path, ReadBudget: readerFailSafe, Command: tc.command,
					Authority: func(context.Context) (VMAccess, error) {
						return VMAccess{Roots: []string{root}, Backend: backend, Disk: "A", Remedy: func() string {
							resolutions++
							return tc.remedy
						}}, nil
					}}.ForView()
				defer r.Close()
				check := func(op string, err error) {
					t.Helper()
					if tc.want == "" {
						if err != nil {
							t.Fatalf("%s: %v", op, err)
						}
					} else if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), remedy) != (tc.resolve && tc.remedy != "") {
						t.Fatalf("%s: %v", op, err)
					}
					if want := boolInt(tc.resolve); resolutions != want {
						t.Fatalf("%s: resolved identity %d times, want %d", op, resolutions, want)
					}
				}
				_, err := r.Read(t.Context(), Query{})
				check("read", err)
				resolutions = 0
				listPath := root
				if tc.path != path {
					listPath = tc.path
				}
				_, err = r.List(t.Context(), listPath, "")
				check("list", err)
			})
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	r := VMReader{Path: path, Command: func(c context.Context, _ ...string) *exec.Cmd {
		cancel()
		return exec.CommandContext(c, "sh", "-c", "exit 1")
	}, Authority: func(context.Context) (VMAccess, error) {
		return VMAccess{Roots: []string{root}, Remedy: func() string {
			t.Error("resolved identity after cancellation")
			return remedy
		}}, nil
	}}
	if _, err := r.Read(ctx, Query{}); !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), remedy) {
		t.Fatalf("cancelled: %v", err)
	}
}

func TestReaderRemedyForRejectedPayload(t *testing.T) {
	const remedy = "run yoloctl space start work --update-controller"
	root := fixtureDir(t)
	path := filepath.Join(root, "image.png")
	image := func(r VMReader) error {
		_, err := r.ReadImage(t.Context(), path)
		return err
	}
	list := func(r VMReader) error {
		_, err := r.List(t.Context(), root, "")
		return err
	}
	target := filelink.Target{Mode: "vm", Space: "work", Path: path, Root: root}
	probe := func(r VMReader) error {
		return r.Probe(t.Context(), []filelink.Target{target})[target]
	}
	for _, tc := range []struct {
		name, reply, diagnostic string
		call                    func(VMReader) error
		invalid                 bool
	}{
		{"picture hash", `{"image":"YQ==","size":1,"hash":"wrong"}`, "size or hash mismatch", image, true},
		{"completion entry", `{"entries":["foo/bar"]}`, "invalid follow completion entry", list, true},
		{"missing probe", `{"probes":{}}`, "readability was not measured", probe, true},
		{"picture refusal", `{"error":"picture is not readable"}`, "picture is not readable", image, false},
		{"listing refusal", `{"error":"directory is not readable"}`, "directory is not readable", list, false},
		{"path refusal", fmt.Sprintf(`{"probes":{%q:"path is not readable"}}`, path), "path is not readable", probe, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			grants, remedies := 0, 0
			r := VMReader{
				Authority: func(context.Context) (VMAccess, error) {
					grants++
					return VMAccess{Roots: []string{root}, Remedy: func() string {
						remedies++
						return remedy
					}}, nil
				},
				Command: guestCommandWith(guestFixture{Reply: tc.reply}),
			}
			err := tc.call(r)
			if err == nil || !strings.Contains(err.Error(), tc.diagnostic) || strings.Contains(err.Error(), remedy) != tc.invalid {
				t.Errorf("diagnostic: %v", err)
			}
			if grants != 1 || remedies != boolInt(tc.invalid) {
				t.Errorf("grant lookups=%d, remedy lookups=%d", grants, remedies)
			}
		})
	}
}

// An empty file and an unchanged reply pass the host's own checks.
func TestGuestEmptyAndUnchangedReplies(t *testing.T) {
	root := fixtureDir(t)
	path := filepath.Join(root, "empty")
	writeFixture(t, path, nil)
	r := guestReader(path, func() []string { return []string{root} })
	first, err := r.Read(t.Context(), Query{})
	if err != nil || !first.Changed || len(first.Data) != 0 || first.Size != 0 {
		t.Fatalf("empty: %+v %v", first, err)
	}
	again, err := r.Read(t.Context(), Query{Previous: first.Key})
	if err != nil || again.Changed || again.Data != nil {
		t.Fatalf("unchanged: %+v %v", again, err)
	}
}
