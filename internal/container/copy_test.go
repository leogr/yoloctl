package container

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCopyArchiveUsesOnlyFullCIDAndPreservesStreamAndExit(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	t.Setenv("COPY_LOG", log)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$COPY_LOG\"\nprintf 'tar\\000payload'\nprintf 'copy diagnostic' >&2\nexit 23\n"
	if err := os.WriteFile(filepath.Join(dir, "limactl"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	var out, notice bytes.Buffer
	c := NewWithOutput("test", &out, &notice)
	cid := strings.Repeat("a", 64)
	if err := c.CopyArchive(t.Context(), &Details{ID: "box"}, "/tmp", &out); err == nil {
		t.Fatal("name accepted")
	}
	if _, err := os.Stat(log); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("invalid selector executed")
	}
	if err := c.CopyArchive(t.Context(), &Details{ID: cid}, "/home/sandbox/.secrets; echo unsafe", &out); err == nil {
		t.Fatal("producer exit discarded")
	}
	if out.String() != "tar\x00payload" || notice.String() != "copy diagnostic" {
		t.Fatal(out.String(), notice.String())
	}
	argv, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	want := "shell\nyolo-test\n--\nsudo\nnerdctl\ncp\n--\n" + cid + ":/home/sandbox/.secrets; echo unsafe\n-\n"
	if string(argv) != want {
		t.Fatalf("argv %q", argv)
	}
}

// nerdctl reports tar's status 1, "some files differ", like a failure. Such an
// archive is complete: a file changed, grew or went away while tar read it.
func TestCopyArchiveAcceptsFilesThatChangedWhileRead(t *testing.T) {
	const changed = "tar: d/log: file changed as we read it\n"
	fatal := func(what string) string {
		return `time="2026-12-22T21:00:00Z" level=fatal msg="` + what + `"` + "\n"
	}
	tar := "failed to wait [/usr/bin/tar -C /proc/42/root/tmp -c -f - d]: exit status "
	for _, tc := range []struct {
		name, stderr, notice string
		ok                   bool
	}{
		{"changed file", changed + fatal(tar+"1"), changed, true},
		{"tar failed", "tar: d/x: Cannot open\n" + fatal(tar+"2"), "tar: d/x: Cannot open\n" + fatal(tar+"2"), false},
		{"tar ended by a signal", fatal("failed to wait [/usr/bin/tar -C / -c -f - d]: signal: killed"), fatal("failed to wait [/usr/bin/tar -C / -c -f - d]: signal: killed"), false},
		{"another step", fatal("failed to execute [cp -a /x /y]: exit status 1 (out=)"), fatal("failed to execute [cp -a /x /y]: exit status 1 (out=)"), false},
		{"a folder with that name", fatal("no such file: " + tar + "1"), fatal("no such file: " + tar + "1"), false},
		{"no reason", "", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			dir := t.TempDir()
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			if err := os.WriteFile(filepath.Join(dir, "stderr"), []byte(tc.stderr), 0600); err != nil {
				t.Fatal(err)
			}
			script := "#!/bin/sh\nprintf 'archive'\ncat '" + dir + "/stderr' >&2\nexit 1\n"
			if err := os.WriteFile(filepath.Join(dir, "limactl"), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			var out, notice bytes.Buffer
			err := NewWithOutput("test", &out, &notice).CopyArchive(t.Context(), &Details{ID: strings.Repeat("a", 64)}, "/tmp/d", &out)
			if (err == nil) != tc.ok || out.String() != "archive" || notice.String() != tc.notice {
				t.Fatalf("err %v, archive %q, notice %q", err, out.String(), notice.String())
			}
		})
	}
}
