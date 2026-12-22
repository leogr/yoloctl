package agentbox

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/boxcache"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

func TestCacheCreationPreparesOnlyFeatureDeclaredDirectories(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	saveEnsure, saveDirs := ensureCacheDirectory, prepareFeatureCacheDirectories
	t.Cleanup(func() { ensureCacheDirectory = saveEnsure; prepareFeatureCacheDirectories = saveDirs })
	var order []string
	ensureCacheDirectory = func(string, int, int) error { order = append(order, "leaf"); return nil }
	prepareFeatureCacheDirectories = func(_ context.Context, name string, uid, gid int, dirs []string) error {
		if name != "coder" || uid != 1000 || gid != 1001 || strings.Join(dirs, ",") != "cargo/git,cargo/registry" {
			t.Fatal(name, uid, gid, dirs)
		}
		order = append(order, "dirs")
		return nil
	}
	c := validConfig()
	c.Features = []string{"cargo"}
	var opts container.RunOptions
	if err := addCacheOptions(c, &opts, 1000, 1001); err != nil {
		t.Fatal(err)
	}
	if strings.Join(order, ",") != "leaf,dirs" || len(opts.Mounts) != 1 {
		t.Fatal(order, opts.Mounts)
	}
	// rust adds its manager and toolchain directories to the same single bind.
	for _, features := range [][]string{{"rust"}, {"cargo", "rust"}} {
		c.Features = features
		order = nil
		opts = container.RunOptions{}
		prepareFeatureCacheDirectories = func(_ context.Context, _ string, _, _ int, dirs []string) error {
			if strings.Join(dirs, ",") != "cargo/bin,cargo/git,cargo/registry,rustup" {
				t.Fatal(features, dirs)
			}
			order = append(order, "dirs")
			return nil
		}
		if err := addCacheOptions(c, &opts, 1000, 1001); err != nil {
			t.Fatal(err)
		}
		if strings.Join(order, ",") != "leaf,dirs" || len(opts.Mounts) != 1 || opts.Mounts[0].Destination != "/home/sandbox/.cache" {
			t.Fatal(features, order, opts.Mounts)
		}
	}
	c.Features = []string{"go"}
	order = nil
	opts = container.RunOptions{}
	if err := addCacheOptions(c, &opts, 1000, 1001); err != nil {
		t.Fatal(err)
	}
	if strings.Join(order, ",") != "leaf" {
		t.Fatal("created unrequested cargo directories", order)
	}
	c.Features = []string{"no-such-feature"}
	order = nil
	if err := addCacheOptions(c, &container.RunOptions{}, 1000, 1001); err == nil || len(order) != 0 {
		t.Fatal("prepared cache before resolving feature paths", order, err)
	}
}

func TestReplacementCachePreflightUsesReadOnlyVerification(t *testing.T) {
	const child = "YOLOCTL_TEST_REPLACEMENT_CACHE_NATIVE"
	if os.Getenv(child) != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestReplacementCachePreflightUsesReadOnlyVerification$")
		cmd.Env = append(os.Environ(), child+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("native fixture: %v\n%s", err, out)
		}
		return
	}
	disk := t.TempDir()
	config := filepath.Join(disk, "config")
	if err := os.Mkdir(config, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := spaceenv.Configure(spaceenv.Context{Schema: 1, Space: "work", DiskID: NewIdentity(), DiskUUID: "fixture", DiskMount: disk,
		ConfigDir: config, CatalogDir: spaceenv.CatalogRoot, HostConfigRoot: filepath.Join(disk, "host"), UID: 1000, GID: 1001, Bundle: "fixture", Generation: "fixture"}); err != nil {
		t.Fatal(err)
	}
	spaceenv.UseCatalogSnapshot(filepath.Join(disk, "catalogs"))
	oldBrowser := installBrowserPeersFn
	t.Cleanup(func() { installBrowserPeersFn = oldBrowser })
	installBrowserPeersFn = func(context.Context) (string, error) { return "", nil }
	cfg := validConfig()
	cfg.Space = "work"
	cfg.Features = []string{"cargo"}
	oldVerify, oldVerifyDirs := verifyCacheDirectory, verifyFeatureCacheDirectories
	oldEnsure, oldPrepare := ensureCacheDirectory, prepareFeatureCacheDirectories
	t.Cleanup(func() {
		verifyCacheDirectory, verifyFeatureCacheDirectories = oldVerify, oldVerifyDirs
		ensureCacheDirectory, prepareFeatureCacheDirectories = oldEnsure, oldPrepare
	})
	ensureCacheDirectory = func(string, int, int) error { t.Fatal("preflight prepared cache leaf"); return nil }
	prepareFeatureCacheDirectories = func(context.Context, string, int, int, []string) error {
		t.Fatal("preflight prepared feature directories")
		return nil
	}
	badLeaf := errors.New("cache leaf is not a private directory")
	badDir := errors.New("feature cache directory ownership or mode differs from the space user")
	var leafErr, dirErr error
	var calls []string
	verifyCacheDirectory = func(name string, uid, gid int) error {
		if name != cfg.Name || uid != 1000 || gid != 1001 {
			t.Fatal(name, uid, gid)
		}
		calls = append(calls, "leaf")
		return leafErr
	}
	verifyFeatureCacheDirectories = func(_ context.Context, name string, uid, gid int, dirs []string) error {
		if name != cfg.Name || uid != 1000 || gid != 1001 {
			t.Fatal(name, uid, gid)
		}
		calls = append(calls, "dirs:"+strings.Join(dirs, ","))
		if len(dirs) == 0 {
			return leafErr
		}
		return dirErr
	}
	for _, tc := range []struct {
		name              string
		leaf, dir, want   error
		clear, privileged bool
		calls             string
	}{
		{"bad leaf", badLeaf, nil, fmt.Errorf("prepare box cache: %w", badLeaf), false, false, "leaf"},
		{"bad directory", nil, badDir, badDir, false, false, "leaf;dirs:cargo/git,cargo/registry"},
		{"valid or absent", nil, nil, nil, false, false, "leaf;dirs:cargo/git,cargo/registry"},
		{"clear bad leaf", badLeaf, nil, fmt.Errorf("clear replacement cache: %w", badLeaf), true, false, "dirs:"},
		{"clear bad child", nil, badDir, nil, true, false, "dirs:"},
		{"privileged", badLeaf, badDir, nil, false, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			leafErr, dirErr, calls = tc.leaf, tc.dir, nil
			cfg.Privileged = tc.privileged
			ctx := t.Context()
			if tc.clear {
				ctx = WithRecreateCacheClear(ctx, nil)
			}
			err := (LiveApplier{}).PreflightRecreate(ctx, cfg, nil)
			if fmt.Sprint(err) != fmt.Sprint(tc.want) || strings.Join(calls, ";") != tc.calls {
				t.Fatalf("preflight: got %v, %v; want %v, %s", err, calls, tc.want, tc.calls)
			}
		})
	}
	cfg.Privileged = false
	leafErr, dirErr, calls = badLeaf, nil, nil
	source, _ := boxcache.Path(cfg.Name)
	bound := &container.Details{Mounts: []container.DetailMount{{Source: source, Destination: boxcache.Target}}}
	if err := VerifyCacheRuntime(t.Context(), cfg, bound); !errors.Is(err, badLeaf) || strings.Join(calls, ";") != "leaf" {
		t.Fatalf("retained restart check: got %v, %v", err, calls)
	}
	calls = nil
	if err := VerifyCacheRuntime(t.Context(), cfg, &container.Details{}); err != nil || len(calls) != 0 {
		t.Fatalf("old unbound container: got %v, %v", err, calls)
	}
}
