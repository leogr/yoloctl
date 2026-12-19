package filelink

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/assets"
)

func TestChatFileSearchRoots(t *testing.T) {
	s := Search{
		Default: Context{Mode: "vm", Space: "dev", Base: "/code", Root: "/code"},
		Grants: func(context.Context) ([]string, error) {
			return []string{"/code", "/read-only/docs", "/code/yoloctl", "/code"}, nil
		},
	}
	files := map[string]bool{
		"/code/README.md": true, "/code/yoloctl/README.md": true,
		"/code/yoloctl/.yolo-team/tmp/x.md": true, "/code/yoloctl/data/report.md": true,
		"/read-only/docs/a b.md": true, "/code/yoloctl/%20.md": true,
	}
	s.Probe = func(_ context.Context, targets []Target) (map[Target]error, error) {
		out := map[Target]error{}
		for _, target := range targets {
			if target.Root != targets[0].Root {
				t.Fatalf("mixed roots: %+v", targets)
			}
			if files[target.Path] {
				out[target] = nil
			} else {
				out[target] = errors.New("unreadable")
			}
		}
		return out, nil
	}
	results := s.Find(t.Context(), []string{
		".yolo-team/tmp/x.md", "yoloctl/.yolo-team/tmp/x.md", "README.md", "missing.md",
		"/workdir/code/yoloctl/README.md", "yoloctl/data/report.md", "a%20b.md#part",
		"%2520.md", "%2e%2e/README.md", "/workdir/code/../code/README.md", "/workdir/outside/README.md",
		"/code/README.md", "/workdir", "file:///code/README.md", "//code/README.md", "a.md?", "%1B.md",
	})
	for dest, paths := range map[string][]string{
		".yolo-team/tmp/x.md":             {"/code/yoloctl/.yolo-team/tmp/x.md"},
		"yoloctl/.yolo-team/tmp/x.md":     {"/code/yoloctl/.yolo-team/tmp/x.md"},
		"README.md":                       {"/code/README.md", "/code/yoloctl/README.md"},
		"/workdir/code/yoloctl/README.md": {"/code/yoloctl/README.md"},
		"yoloctl/data/report.md":          {"/code/yoloctl/data/report.md"},
		"a%20b.md#part":                   {"/read-only/docs/a b.md"},
		"%2520.md":                        {"/code/yoloctl/%20.md"},
	} {
		result := results[dest]
		var got []string
		for _, target := range result.Matches {
			got = append(got, target.Path)
		}
		if result.Err != nil || !reflect.DeepEqual(got, paths) {
			t.Errorf("%s: %+v, want %v", dest, result, paths)
		}
	}
	if got := results["/workdir/code/yoloctl/README.md"].Matches; len(got) != 1 || got[0].Root != "/code" {
		t.Errorf("mirror origin = %+v", got)
	}
	if got := results["missing.md"]; got.Err != nil || len(got.Matches) != 0 || !reflect.DeepEqual(got.Roots, []string{"/code", "/read-only/docs", "/code/yoloctl"}) {
		t.Errorf("miss = %+v", got)
	}
	for _, dest := range []string{"%2e%2e/README.md", "/workdir/code/../code/README.md", "/workdir/outside/README.md", "/code/README.md", "/workdir", "file:///code/README.md", "//code/README.md", "a.md?", "%1B.md"} {
		if got := results[dest]; got.Roots != nil || len(got.Matches) != 0 || got.Err != nil {
			t.Errorf("ineligible %s: %+v", dest, got)
		}
	}
	s.Default.Base, s.Default.Root = "/code/yoloctl", "/code/yoloctl"
	s.Grants = func(context.Context) ([]string, error) { return []string{"/code"}, nil }
	if got := s.Find(t.Context(), []string{"README.md"})["README.md"].Matches; len(got) != 2 || got[0].Root != "/code/yoloctl" || got[1].Root != "/code" {
		t.Errorf("nested default = %+v", got)
	}
	s.Default.Base, s.Default.Root = "/code", "/code"
	if got := s.Find(t.Context(), []string{".yolo-team/tmp/x.md"})[".yolo-team/tmp/x.md"]; len(got.Matches) != 0 {
		t.Errorf("a parent-only grant searched its descendants: %+v", got)
	}
}

func TestChatReceiptExamplesFindReportsInProject(t *testing.T) {
	root := t.TempDir()
	chat, err := assets.BoxTeamSkill.ReadFile("team/yolo-team/references/chat.md")
	if err != nil {
		t.Fatal(err)
	}
	destinations := []string{
		".yolo-team/tasks/x/REVIEW.md",
		".yolo-team/tasks/fix-login-timeout/BUILD.md",
	}
	for i, label := range []string{"REVIEW", "BUILD"} {
		dest := destinations[i]
		if !strings.Contains(string(chat), "["+label+"]("+dest+")") {
			t.Fatalf("packaged skill missing %s example", dest)
		}
		path := filepath.Join(root, dest)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(label), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s := Search{
		Default: Context{Mode: "vm", Space: "dev", Base: root, Root: root},
		Grants:  func(context.Context) ([]string, error) { return []string{root}, nil },
		Probe: func(_ context.Context, targets []Target) (map[Target]error, error) {
			out := make(map[Target]error, len(targets))
			for _, target := range targets {
				_, err := os.Stat(target.Path)
				out[target] = err
			}
			return out, nil
		},
	}
	results := s.Find(t.Context(), destinations)
	for _, dest := range destinations {
		got := results[dest]
		if got.Err != nil || len(got.Matches) != 1 || got.Matches[0].Root != root || got.Matches[0].Path != filepath.Join(root, dest) {
			t.Fatalf("receipt destination %s: %+v", dest, got)
		}
	}
}

func TestChatFileSearchKeepsWholeGroupsAndIncompleteResults(t *testing.T) {
	var dests []string
	for i := range MaxTargets {
		dests = append(dests, fmt.Sprintf("file%d", i))
	}
	missing := errors.New("reader missing reply; use the selected build")
	var groups []string
	s := Search{
		Default: Context{Mode: "vm", Space: "dev", Base: "/a", Root: "/a"},
		Grants:  func(context.Context) ([]string, error) { return []string{"/a", "/b"}, nil },
		Probe: func(_ context.Context, targets []Target) (map[Target]error, error) {
			root := targets[0].Root
			groups = append(groups, root)
			if len(targets) != MaxTargets {
				t.Errorf("group size = %d, want %d", len(targets), MaxTargets)
			}
			out := map[Target]error{}
			for _, target := range targets {
				if target.Root == "/a" && target.Path == "/a/file1" {
					continue
				}
				out[target] = errors.New("file absent")
				if target.Path == "/b/file0" || target.Path == "/b/file1" {
					out[target] = nil
				}
			}
			if root == "/a" {
				return out, missing
			}
			return out, nil
		},
	}
	results := s.Find(t.Context(), dests)
	if !reflect.DeepEqual(groups, []string{"/a", "/b"}) {
		t.Fatalf("groups = %v", groups)
	}
	if got := results["file0"]; got.Err != nil || len(got.Matches) != 1 || got.Matches[0].Path != "/b/file0" {
		t.Errorf("readable second root = %+v", got)
	}
	if got := results["file1"]; got.Err != missing || len(got.Matches) != 0 {
		t.Errorf("incomplete search reported a hit: %+v", got)
	}
}
