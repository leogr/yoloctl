//go:build libkrun && ((linux && (amd64 || arm64)) || (darwin && arm64))

package libkrun

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/vmapi"
)

func TestTrialFolderLimits(t *testing.T) {
	for _, tc := range []struct {
		os, arch string
		want     int
	}{
		{"darwin", "arm64", 120},
		{"linux", "arm64", 56},
		{"linux", "amd64", 12},
	} {
		if got := folderLimit(tc.os, tc.arch); got != tc.want {
			t.Errorf("%s/%s: %d slots, want %d", tc.os, tc.arch, got, tc.want)
		}
		if tc.os == runtime.GOOS && tc.arch == runtime.GOARCH && (Driver{}).FolderLimit() != tc.want {
			t.Errorf("driver on %s/%s: want %d slots", tc.os, tc.arch, tc.want)
		}
	}
}

func TestTrialCheckRetainedImage(t *testing.T) {
	d := Driver{}
	dir := fixtureMedia(t)
	if err := d.CheckRetainedImage(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := d.CheckRetainedImage(ctx, dir); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled check: %v", err)
	}

	wrong := filepath.Join(t.TempDir(), "different-id")
	if err := os.Rename(dir, wrong); err != nil {
		t.Fatal(err)
	}
	if err := d.CheckRetainedImage(t.Context(), wrong); err == nil || !strings.Contains(err.Error(), "image.json") {
		t.Fatalf("wrong directory ID: %v", err)
	}

	dir = fixtureMedia(t)
	launcher := filepath.Join(dir, "launcher")
	if err := os.Truncate(launcher, 1); err != nil {
		t.Fatal(err)
	}
	if err := d.CheckRetainedImage(t.Context(), dir); !errors.Is(err, errImageChanged) || !strings.Contains(err.Error(), launcher) {
		t.Fatalf("damaged launcher: %v", err)
	}
}

func TestTrialCheckBootFolders(t *testing.T) {
	d := Driver{}
	mounts := make([]vmapi.Mount, 6) // one project plus five catalogues
	for i := range mounts {
		mounts[i].Location = t.TempDir()
	}
	if err := d.CheckBootFolders(mounts); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(mounts[0].Location, "link")
	if err := os.Symlink(mounts[1].Location, link); err != nil {
		t.Fatal(err)
	}
	mounts[1].Location = link
	mounts[2].Location = filepath.Join(mounts[0].Location, "missing")
	if err := d.CheckBootFolders(mounts); err == nil || !strings.Contains(err.Error(), link) {
		t.Fatalf("first bad folder in launch order: %v", err)
	}
}

func TestTrialCheckSharedFileMemory(t *testing.T) {
	_, _, c := trialInstance(t)
	d := Driver{}
	if err := d.CheckSharedFileMemory(c.Name, c.Spec.Image); err != nil {
		t.Fatal(err)
	}
	if err := d.CheckSharedFileMemory(c.Name, c.Spec.Image+"-other"); err == nil {
		t.Fatal("accepted a different VM image")
	}
}
