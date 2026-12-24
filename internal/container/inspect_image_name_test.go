package container

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// nerdctl 2.4.2 compares a name also with every image's name and with the start of
// its digest, and an image then hides the container, unless it is told to look for
// containers only.
func TestInspectFindsAContainerBehindAnImage(t *testing.T) {
	id := strings.Repeat("a", 64)
	for _, tc := range []struct {
		name, box, image string
		exists           bool
	}{
		{"an image of the same name", "ubuntu", `{"Id":"sha256:` + strings.Repeat("b", 64) + `","RepoTags":["ubuntu:latest"]}`, true},
		{"an image whose digest starts with the name", "ada", `{"Id":"sha256:ada` + strings.Repeat("b", 61) + `","RepoTags":["alpine:3"]}`, true},
		{"every digest starts with the name", "sha256", `{"Id":"sha256:` + strings.Repeat("b", 64) + `","RepoTags":["alpine:3"]}`, true},
		{"only the image exists", "ubuntu", `{"Id":"sha256:` + strings.Repeat("b", 64) + `","RepoTags":["ubuntu:latest"]}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			containers := ""
			if tc.exists {
				containers = `[{"Id":"` + id + `","Name":"` + tc.box + `","State":{"Status":"running","Running":true,"Pid":42},"NetworkSettings":{"IPAddress":"10.4.0.7"}}]`
			}
			dir := t.TempDir()
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			for file, text := range map[string]string{
				"containers": containers,
				"images":     "[" + tc.image + "]",
				"limactl": "#!/bin/sh\ncd '" + dir + "'\ncase \"$*\" in *'nerdctl inspect --type container " + tc.box + "') ;; *) cat images; exit;; esac\n" +
					"if [ -s containers ]; then cat containers; exit; fi\n" +
					`echo 'level=fatal msg="1 errors: [no such object ` + tc.box + `]"' >&2; exit 1` + "\n",
			} {
				if err := os.WriteFile(filepath.Join(dir, file), []byte(text), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			c := NewWithOutput("fixture", io.Discard, io.Discard)
			d, err := c.Inspect(t.Context(), tc.box)
			ip, ipErr := c.ContainerIP(t.Context(), tc.box)
			states, statesErr := c.RuntimeStates(t.Context(), []string{tc.box})
			if !tc.exists {
				if d != nil || err == nil || !strings.Contains(err.Error(), "1 errors: [no such object ubuntu]") || errors.As(err, new(*NoExactMatch)) || ipErr == nil || statesErr == nil {
					t.Fatalf("%+v, %v; %q, %v; %v, %v", d, err, ip, ipErr, states, statesErr)
				}
				return
			}
			if err != nil || d.ID != id || !d.Running || ipErr != nil || ip != "10.4.0.7" || statesErr != nil || states[tc.box].PID != 42 {
				t.Fatalf("%+v, %v; %q, %v; %v, %v", d, err, ip, ipErr, states, statesErr)
			}
		})
	}
}
