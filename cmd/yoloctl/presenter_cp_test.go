package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/boxexport"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
)

// box cp asks first: host-file when it writes on the host, host-stdout for
// a tar stream, bound to the source box.
func TestCPChips(t *testing.T) {
	reply := runTargetReply{DiskID: testDisk, Boxes: []runTarget{{Name: "review", ID: testBoxID}}}
	for line, want := range map[string]string{
		"box cp review:/tmp/report.txt ./out":             warnHostFile,
		"box cp review:/tmp/report.txt ./out --overwrite": warnHostFile,
		"box cp review:/tmp/report.txt -":                 warnHostStdout,
	} {
		card := runCard(t, answeredRun(reply, nil), line, testDisk)
		if card.Label != "⚠ Confirm · dev/review · 4f2a91c0" || !strings.Contains(card.Chip.Extra, want) {
			t.Errorf("%s: %+v", line, card)
		}
	}
}

// The popup names what the copy will actually do to the host path, from
// the working directory the tab runs in; the claim keeps it on the host.
func TestCPPopupNamesTheResolvedDestination(t *testing.T) {
	project := t.TempDir()
	t.Chdir(project)
	if err := os.Mkdir(filepath.Join(project, "dir"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "file"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		line, words, kind string
	}{
		{"box cp review:/tmp/report.txt ./out --space dev", "Creates " + filepath.Join(project, "out") + ".", "create"},
		{"box cp review:/tmp/report.txt ./dir --space dev", "Creates " + filepath.Join(project, "dir", "report.txt") + ".", "create"},
		{"box cp review:/tmp/report.txt ./dir --space dev --overwrite", "Creates " + filepath.Join(project, "dir", "report.txt") + ".", "create"},
		{"box cp review:/tmp/results/. ./dir --space dev --overwrite", "Merges into the existing directory " + filepath.Join(project, "dir") + " and may replace existing regular files there.", "merge"},
		{"box cp review:/tmp/results/. ./dir --space dev", "an existing file of the same name stops the copy.", "merge"},
		{"box cp review:/tmp/report.txt ./file --space dev --overwrite", "If the source is a file, replaces the regular file " + filepath.Join(project, "file") + " (--overwrite); a directory is refused.", "replace"},
	} {
		warning := []string{warnHostFile}
		d, err := presentRunForTUI(tc.line, "dev", testDisk, testBoxID, controller.PresentConfirm, warning)
		if err != nil {
			t.Errorf("%s: %v", tc.line, err)
			continue
		}
		if len(d.Detail) != 1 || !strings.Contains(d.Detail[0], tc.words) {
			t.Errorf("%s: %q", tc.line, d.Detail)
		}
		c, err := decodePresent(strings.TrimPrefix(d.Env, presentEnv+"="))
		if err != nil || c.DestKind != tc.kind || !filepath.IsAbs(c.Dest) {
			t.Errorf("%s: claim %+v %v", tc.line, c, err)
		}
	}
	// The copy itself would refuse: no popup, the reason instead.
	if _, err := presentRunForTUI("box cp review:/tmp/report.txt ./file --space dev", "dev", testDisk, testBoxID, controller.PresentConfirm, []string{warnHostFile}); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatal("an existing file without --overwrite:", err)
	}
	// A final slash names a folder, for the popup as for the copy.
	for _, dest := range []string{"./missing/", "./missing/.", "./file/ --overwrite", "./file/. --overwrite"} {
		if _, err := presentRunForTUI("box cp review:/tmp/report.txt "+dest+" --space dev", "dev", testDisk, testBoxID, controller.PresentConfirm, []string{warnHostFile}); err == nil || !strings.Contains(err.Error(), "destination directory must already exist") {
			t.Errorf("%s: %v", dest, err)
		}
	}
	d, err := presentRunForTUI("box cp review:/tmp/report.txt ./dir/ --space dev", "dev", testDisk, testBoxID, controller.PresentConfirm, []string{warnHostFile})
	if err != nil || len(d.Detail) != 1 || !strings.Contains(d.Detail[0], "Creates "+filepath.Join(project, "dir", "report.txt")+".") {
		t.Errorf("a folder with a final slash: %q %v", d.Detail, err)
	}
}

// The copy resolves its destination again before it starts: a different
// effect than the one confirmed writes nothing.
func TestPresentedCPRechecksTheDestination(t *testing.T) {
	project := t.TempDir()
	previous := presented
	t.Cleanup(func() { presented = previous })
	out := filepath.Join(project, "out")
	presented = &presentClaim{Class: controller.PresentConfirm, Space: "dev", DiskID: testDisk, BoxID: testBoxID, Warning: []string{warnHostFile}, Dest: out, DestKind: "create"}
	if err := checkPresentedCPDestination(out, boxexport.Options{}, "report.txt"); err != nil {
		t.Fatal("unchanged:", err)
	}
	if err := os.Mkdir(out, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := checkPresentedCPDestination(out, boxexport.Options{}, "report.txt"); err == nil || !strings.Contains(err.Error(), "Nothing was copied") {
		t.Fatal("now a directory:", err)
	}
}

// The export request carries the chip's claim with no host path, and the
// worker admits only a box cp's own class.
func TestCPExportRequestCarriesTheClaim(t *testing.T) {
	previous := presented
	t.Cleanup(func() { presented = previous })
	presented = &presentClaim{Class: controller.PresentConfirm, Space: "dev", DiskID: testDisk, BoxID: testBoxID, Warning: []string{warnHostFile}, Dest: "/project/out", DestKind: "create"}
	req := controller.Request{Method: "box.files.export", Space: "dev"}
	if err := presentRequest(&req, controllerTarget{Space: "dev", DiskID: testDisk}); err != nil || req.Present == nil || req.Present.BoxID != testBoxID {
		t.Fatalf("%+v %v", req.Present, err)
	}
	if raw := strings.Join(append(req.Present.Warning, req.Present.Class, req.Present.DiskID, req.Present.BoxID), " "); strings.Contains(raw, "/project/out") {
		t.Fatal("a host path reached the controller:", raw)
	}
	if err := admitPresentedRequest(req, testDisk); err != nil {
		t.Fatal(err)
	}
	req.Present = &controller.Present{Class: controller.PresentRun, DiskID: testDisk, BoxID: testBoxID}
	if err := admitPresentedRequest(req, testDisk); err == nil {
		t.Fatal("a one-click export was admitted")
	}
}

// In the worker, the declaration is read once the full container ID is
// selected: a same-name replacement copies nothing.
func TestPresentedCPWorkerChecksTheSelectedContainer(t *testing.T) {
	previous := observeRunTargetsFn
	t.Cleanup(func() { observeRunTargetsFn = previous })
	d := retainedFixture()
	for _, tc := range []struct {
		name string
		t    runTarget
		ok   bool
	}{
		{"the chip's box", runTarget{Name: "work", ID: testBoxID, container: d.ID}, true},
		{"another declaration", runTarget{Name: "work", ID: otherID, container: d.ID}, false},
		{"another container", runTarget{Name: "work", ID: testBoxID, container: strings.Repeat("b", 64)}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			observeRunTargetsFn = func(context.Context, string, []string) ([]runTarget, error) { return []runTarget{tc.t}, nil }
			f := &fileContainerFixture{d: d}
			ctx := withPresentedRequest(t.Context(), &controller.Present{Class: controller.PresentConfirm, DiskID: testDisk, BoxID: testBoxID, Warning: []string{warnHostFile}})
			err := exportRetainedBox(ctx, "test", boxFilesRequest{"work", "/data"}, f, func(context.Context, *container.Details) error { return nil }, io.Discard)
			if (err == nil) != tc.ok || !tc.ok && f.copied != "" {
				t.Fatalf("copied %q: %v", f.copied, err)
			}
		})
	}
}

// A linked source can publish another name than the one typed: the recheck
// compares the staged entry, so a confirmation for the typed name refuses.
func TestPresentedCPRechecksTheStagedEntry(t *testing.T) {
	out := t.TempDir()
	previous := presented
	t.Cleanup(func() { presented = previous })
	presented = &presentClaim{Class: controller.PresentConfirm, Space: "dev", DiskID: testDisk, BoxID: testBoxID, Warning: []string{warnHostFile},
		Dest: filepath.Join(out, "link"), DestKind: "create"}
	if err := checkPresentedCPDestination(out, boxexport.Options{}, "link"); err != nil {
		t.Fatal("the typed entry:", err)
	}
	if err := checkPresentedCPDestination(out, boxexport.Options{}, "target.txt"); err == nil || !strings.Contains(err.Error(), "Nothing was copied") {
		t.Fatal("another staged entry:", err)
	}
}
