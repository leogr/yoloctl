// archyAstra's and archyAstra2's review fixtures for B2b-2b e129fa71, kept as
// regression tests.

package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/boxexport"
	"github.com/leogr/yoloctl/internal/controller"
)

func TestPresenterReviewRound2CopyDialogForMissingParent(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, parentExists := range []bool{false, true} {
		dir := "new-folder"
		if parentExists {
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
		}
		dest := filepath.Join(dir, "report.txt")
		line := "box cp review:/tmp/report.txt " + dest + " --space dev"
		d, dialogErr := presentRunForTUI(line, "dev", testDisk, testBoxID, controller.PresentConfirm, []string{warnHostFile})
		readStarted := false
		copyErr := boxexport.Copy(t.Context(), dest, boxexport.Options{}, func(context.Context, io.Writer) error { readStarted = true; return io.EOF })
		t.Logf("parent exists=%t, popup=%q, popup error=%v, exporter reached source=%t, exporter error=%v", parentExists, d.Detail, dialogErr, readStarted, copyErr)
		if parentExists && (dialogErr != nil || !readStarted || !strings.Contains(strings.Join(d.Detail, " "), "Creates ")) {
			t.Error("valid destination lost its Create prompt")
		}
		if !parentExists && (dialogErr == nil || readStarted) {
			t.Error("popup offers to create a path whose parent is missing")
		}
	}
}
