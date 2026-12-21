package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/followview"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/termio"
	vmhost "github.com/leogr/yoloctl/internal/vm"
)

func TestFileNavigationWritesTypedPinnedContextAndTarget(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "a.md")
	if err := os.WriteFile(path, []byte("file"), 0600); err != nil {
		t.Fatal(err)
	}
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = read.Close() }()
	defer func() { _ = write.Close() }()
	c := filelink.Context{Mode: "host", Base: root, Root: root}
	n, open, err := fileNavigation(context.Background(), c, write, fileNavigationSource{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	scanner := bufio.NewScanner(read)
	next := func() termio.TabRequest {
		t.Helper()
		if !scanner.Scan() {
			t.Fatal(scanner.Err())
		}
		var r termio.TabRequest
		if e := json.Unmarshal(scanner.Bytes(), &r); e != nil {
			t.Fatal(e)
		}
		return r
	}
	registration := next()
	got, e := registration.NavigationContext()
	if e != nil || got != c || registration.FollowPath != path {
		t.Fatal(registration, e)
	}
	target, e := c.Resolve("a.md")
	if e != nil {
		t.Fatal(e)
	}
	if e := n.Check(context.Background(), target); e != nil {
		t.Fatal(e)
	}
	bad := target
	bad.Root = "/"
	if e := open(bad); e == nil {
		t.Fatal("opener widened boundary")
	}
	if e := open(target); e != nil {
		t.Fatal(e)
	}
	r := next()
	if got, e := r.FollowTarget(); e != nil || got != target {
		t.Fatal(r, e)
	}
	_, standalone, e := fileNavigation(context.Background(), c, nil)
	if e != nil {
		t.Fatal(e)
	}
	if e := standalone(target); e == nil || !strings.Contains(e.Error(), "TUI") {
		t.Fatal(e)
	}
}

func TestChatFileSearchRechecksSelectedGrantEvenUnderParent(t *testing.T) {
	followSeams(t)
	roots := []string{"/default", "/shared", "/shared/nested"}
	followGrants = func(_ context.Context, space string) (followview.VMAccess, error) {
		if space != "dev" {
			t.Fatalf("search used space %q", space)
		}
		return followview.VMAccess{Roots: roots}, nil
	}
	var calls int
	followCommand = func(ctx context.Context, _ string, _ ...string) *exec.Cmd {
		calls++
		return exec.CommandContext(ctx, "sh", "-c", `printf '%s\n' '{"probes":{"/shared/nested/a.md":""}}'`)
	}
	s := chatFileSearch(filelink.Context{Mode: "vm", Space: "dev", Root: "/default", Base: "/default"})
	result := s.Find(t.Context(), []string{"/workdir/shared/nested/a.md"})["/workdir/shared/nested/a.md"]
	if result.Err != nil || len(result.Matches) != 1 || result.Matches[0].Root != "/shared/nested" || calls != 1 {
		t.Fatalf("selected %+v, read %d times", result, calls)
	}
	roots = roots[:2]
	if unavailable, err := s.Check(t.Context(), result.Matches[0]); !unavailable || err != filelink.ErrSearchRootUnavailable || calls != 1 {
		t.Fatalf("removed selected root: unavailable %t, %v, read %d times", unavailable, err, calls)
	}
}

func TestVerifyFileOriginUsesPinnedDefaultAndExactWorkdir(t *testing.T) {
	followSeams(t)
	followGrants = func(context.Context, string) (followview.VMAccess, error) {
		return followview.VMAccess{Roots: []string{"/parent"}}, nil
	}
	workdirs := []string{"/parent/project"}
	followWorkdirs = func(context.Context, string) ([]string, error) { return workdirs, nil }
	c := filelink.Context{Mode: "vm", Space: "dev", Root: "/parent/project", Base: "/parent/project/docs", SpaceDefault: "/parent"}
	reg := termio.NavigationRegistration(c)
	if decoded, err := reg.NavigationContext(); err != nil || decoded != c {
		t.Fatal(decoded, err)
	}
	target := filelink.Target{Mode: "vm", Space: "dev", Root: "/parent", Path: "/parent/README.md", Origin: filelink.DefaultOrigin}
	if _, err := verifyFileOrigin(t.Context(), c, target); err != nil {
		t.Fatal(err)
	}
	target.Root, target.Path, target.Origin = "/parent/project", "/parent/project/README.md", filelink.WorkdirOrigin
	if _, err := verifyFileOrigin(t.Context(), c, target); err != nil {
		t.Fatal(err)
	}
	workdirs = nil
	if _, err := verifyFileOrigin(t.Context(), c, target); err == nil {
		t.Fatal("removed workdir accepted under surviving grant")
	}
	target.Origin = filelink.GrantOrigin
	if _, err := verifyFileOrigin(t.Context(), c, target); err == nil {
		t.Fatal("nonexistent exact grant accepted")
	}
}

func TestWorkdirProjectionReportsUnreadableDeclaration(t *testing.T) {
	readWorkdirs := followWorkdirs
	followSeams(t)
	saveSpaceLookupFixture(t, "dev")
	oldLookup, oldCall := controllerSpaceLookup, callControllerView
	t.Cleanup(func() { controllerSpaceLookup, callControllerView = oldLookup, oldCall })
	controllerSpaceLookup = func(_ context.Context, name string) (vmhost.Instance, bool, error) {
		return vmhost.Instance{Name: name, Status: "Running"}, true, nil
	}
	callControllerView = func(ctx context.Context, _ *spaceconfig.Bootstrap, req controller.Request, streams controller.ClientIO) error {
		handled, err := runControllerView(ctx, req, streams.Out)
		if !handled {
			t.Fatal(req.Method)
		}
		return err
	}
	saveCompletionBoxAt(t, "dev", "one", "/parent/project")
	saveCompletionBoxAt(t, "dev", "two", "/parent/project")
	groups, err := workdirsForSpaceShowMode("dev", true)
	if err != nil || len(groups) != 1 || groups[0].Workdir != "/parent/project" || len(groups[0].Agentboxes) != 2 {
		t.Fatal(groups, err)
	}
	roots, err := readWorkdirs(t.Context(), "dev")
	if err != nil || len(roots) != 1 || roots[0] != "/parent/project" {
		t.Fatal(roots, err)
	}
	path, err := layout.BoxPath("dev", "two")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte("invalid: ["), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = workdirsForSpaceShowMode("dev", true)
	if err == nil || !strings.Contains(err.Error(), "Could not read the workdir for box two in space dev. Use follow with the full file path.") {
		t.Fatal(err)
	}
	roots, err = readWorkdirs(t.Context(), "dev")
	var unreadable filelink.WorkdirReadError
	if len(roots) != 0 || !errors.As(err, &unreadable) || unreadable.Box != "two" || unreadable.Space != "dev" {
		t.Fatalf("RPC result: roots %v, error %v", roots, err)
	}
	groups, err = workdirsForSpaceShow("dev")
	if err != nil || len(groups) != 1 || len(groups[0].Agentboxes) != 1 {
		t.Fatal(groups, err)
	}
}

func TestFollowDiscoveryKeepsControllerDiagnosticsOffTheTerminal(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	saveSpaceLookupFixture(t, "dev")
	oldLookup, oldCall := controllerSpaceLookup, callControllerView
	t.Cleanup(func() { controllerSpaceLookup, callControllerView = oldLookup, oldCall })
	controllerSpaceLookup = func(_ context.Context, name string) (vmhost.Instance, bool, error) {
		return vmhost.Instance{Name: name, Status: "Running"}, true, nil
	}
	failure := errors.New("bridge unavailable")
	for _, tc := range []struct {
		method string
		call   func() error
	}{
		{"space.workdirs", func() error { _, err := followWorkdirs(t.Context(), "dev"); return err }},
		{"space.settings", func() error { _, err := followDefault(t.Context(), "dev"); return err }},
	} {
		t.Run(tc.method, func(t *testing.T) {
			callControllerView = func(_ context.Context, _ *spaceconfig.Bootstrap, req controller.Request, streams controller.ClientIO) error {
				if req.Method != tc.method {
					t.Fatal(req.Method)
				}
				if streams.Err != io.Discard {
					t.Error("discovery diagnostic would overwrite the live terminal")
				}
				return failure
			}
			if err := tc.call(); !errors.Is(err, failure) {
				t.Fatal(err)
			}
		})
	}
}
