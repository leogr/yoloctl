//go:build libkrun && (linux || darwin)

package libkrun

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/leogr/yoloctl/internal/rotatelog"
)

func TestHelperLogRotation(t *testing.T) {
	// Only the dedicated helper process can take over stdout and stderr.
	const failure = "libkrun child guest reset"
	const tail = "console\nhelper out\nhelper err\n"
	block := bytes.Repeat([]byte("x"), 64)
	if mode := os.Getenv("YOLO_TEST_LIBKRUN_LOG"); mode != "" {
		w, finish, err := openHelperLog("vm.log", int64(len(block)))
		if err != nil {
			t.Fatal(err)
		}
		rotations := map[string]int{"unrotated": 0, "once": 1, "twice": 2, "clean": 2}
		for range rotations[mode] {
			if _, err := w.Write(block); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := fmt.Fprintln(w, "console"); err != nil {
			t.Fatal(err)
		}
		_, _ = fmt.Fprintln(os.Stdout, "helper out")
		_, _ = fmt.Fprintln(os.Stderr, "helper err")
		if mode == "clean" {
			finish(nil)
			os.Exit(0)
		}
		err = errors.New(failure)
		finish(err)
		// vm-internal prints the returned error and exits nonzero.
		_, _ = fmt.Fprintln(os.Stderr, "VM:", err)
		os.Exit(1)
	}

	for _, mode := range []string{"unrotated", "once", "twice", "clean"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "vm.log")
			startup, err := rotatelog.OpenStartupFile(path)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = startup.Close() }()
			cmd := exec.Command(os.Args[0], "-test.run=^TestHelperLogRotation$")
			cmd.Dir, cmd.Stdout, cmd.Stderr = dir, startup, startup
			cmd.Env = append(os.Environ(), "YOLO_TEST_LIBKRUN_LOG="+mode)
			want, code := tail+"VM: "+failure+"\n", 1
			if mode == "clean" {
				want, code = tail, 0
			}
			if err := cmd.Run(); cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != code {
				t.Fatalf("helper exit: %v", err)
			}
			if got, err := os.ReadFile(path); err != nil || string(got) != want {
				t.Errorf("current log %q, want %q: %v", got, want, err)
			}
			if mode == "unrotated" {
				return
			}
			if got, err := os.ReadFile(path + ".1"); err != nil || !bytes.Equal(got, block) {
				t.Errorf("previous log %q: %v", got, err)
			}
		})
	}
}
