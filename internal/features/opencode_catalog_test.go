package features

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentnpm"
	"github.com/leogr/yoloctl/internal/modelcatalog"
)

func TestManagedOpenCodeCatalogRecipe(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	recipe := render(t, AgentNpmRuntime(modelcatalog.OpenCodePackage))
	for _, part := range []string{"USER " + agentnpm.User, "RUN --network=none", "env -i PATH=", OpenCodeCatalogScript, agentnpm.PackageJSON(modelcatalog.OpenCodePackage), "LABEL " + modelcatalog.OpenCodeCatalogLabel + "=1"} {
		if strings.Count(recipe, part) != 1 {
			t.Fatalf("missing or duplicated capture fragment %.35s", part)
		}
	}
	if strings.Contains(render(t, "opencode"), OpenCodeCatalogScript) {
		t.Fatal("tool-only installation captured models")
	}
}

// Exercise the installed program boundary without using an account or
// launching OpenCode. The synthetic lease stays in the child processes.
func TestOpenCodeCatalogServer(t *testing.T) {
	args := os.Args
	if len(args) < 7 || args[len(args)-7] != "--" {
		return
	}
	dir, mode := args[len(args)-6], args[len(args)-5]
	if strings.Join(args[len(args)-4:], " ") != "serve --stdio --port 0" {
		t.Fatal("unexpected server arguments")
	}
	cwd, err := os.Getwd()
	if err != nil || cwd != os.Getenv("HOME") || !strings.HasPrefix(cwd, "/tmp/yoloctl-opencode-models.") || os.Getenv("ACCOUNT_MARKER") != "" {
		t.Fatal("wrong capture environment")
	}
	for _, key := range []string{"XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME"} {
		if filepath.Dir(os.Getenv("SERVER_"+key)) != cwd {
			t.Fatal(key)
		}
	}
	for _, key := range []string{"OPENCODE_DISABLE_AUTOUPDATE", "OPENCODE_DISABLE_PROJECT_CONFIG", "OPENCODE_DISABLE_MODELS_FETCH"} {
		if os.Getenv(key) != "1" {
			t.Fatal(key)
		}
	}
	note := func(name, value string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0600); err != nil {
			t.Error(err)
		}
	}
	note("cwd", cwd)
	var mu sync.Mutex
	plugins, models := 0, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		user, pw, ok := r.BasicAuth()
		if !ok || user != "opencode" || pw == "" || pw != os.Getenv("OPENCODE_PASSWORD") || r.URL.Query().Get("location[directory]") != cwd || r.Method != "GET" {
			w.WriteHeader(http.StatusBadRequest)
			t.Error("not an authenticated read of the temporary directory")
			return
		}
		switch r.URL.Path {
		case "/api/plugin":
			plugins++
			if plugins == 1 {
				_, _ = fmt.Fprint(w, `{"data":[]}`)
				return
			}
			_, _ = fmt.Fprint(w, `{"data":[{"state":{"status":"active"}}]}`)
		case "/api/model":
			models++
			if plugins != 2 || models != 1 {
				t.Error("wrong request order")
			}
			// Do not let server output block the HTTP reply.
			if mode == "success" {
				fmt.Print(strings.Repeat("diagnostic", 1<<17))
			}
			note("read", "yes")
			if mode == "cancel" {
				<-r.Context().Done()
				return
			}
			if mode == "failure" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			data := `[{"providerID":"p","id":"gpt-6.2-sol","name":"Sol","enabled":true,"family":"gpt","variants":[{"id":"high","extra":"unrelated"}]}]`
			if mode == "empty" {
				data = "[]"
			}
			if mode == "mismatch" {
				cwd += "/other"
			}
			_, _ = fmt.Fprintf(w, `{"location":{"directory":%q},"data":%s}`, cwd, data)
		default:
			t.Error("unexpected request")
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	fmt.Printf("{\"url\":%q}\n", srv.URL)
	_, _ = io.Copy(io.Discard, os.Stdin)
	srv.Close()
	note("closed", "yes")
}

func TestOpenCodeCatalogDriver(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux container script")
	}
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("curl unavailable")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"success", "failure", "empty", "mismatch", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			d := t.TempDir()
			manifest := filepath.Join(d, "package.json")
			if err := os.WriteFile(manifest, []byte(`{"name":"@opencode/cli","version":"2.6.6"}`), 0600); err != nil {
				t.Fatal(err)
			}
			program := filepath.Join(d, "opencode")
			// TestMain rewrites XDG_CONFIG_HOME. Keep the four values received by the executable.
			shim := `#!/bin/sh
export SERVER_XDG_CONFIG_HOME=$XDG_CONFIG_HOME SERVER_XDG_CACHE_HOME=$XDG_CACHE_HOME
export SERVER_XDG_DATA_HOME=$XDG_DATA_HOME SERVER_XDG_STATE_HOME=$XDG_STATE_HOME
exec ` + agentnpm.ShellQuote(exe) + " -test.run=^TestOpenCodeCatalogServer$ -- " + agentnpm.ShellQuote(d) + " " + mode + " \"$@\"\n"
			if err := os.WriteFile(program, []byte(shim), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("ACCOUNT_MARKER", "exists")
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, "env", "-i", "PATH=/usr/local/bin:/usr/bin:/bin", "/bin/bash", "-s", "--", program, manifest)
			cmd.Stdin = strings.NewReader(OpenCodeCatalogScript)
			var output bytes.Buffer
			cmd.Stdout = &output

			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			if mode == "cancel" {
				for ctx.Err() == nil {
					if _, err := os.Stat(filepath.Join(d, "read")); err == nil {
						break
					}
					time.Sleep(10 * time.Millisecond)
				}
				if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
					t.Error(err)
				}
			}
			err := cmd.Wait()
			if ctx.Err() != nil || (err != nil) != (mode == "failure" || mode == "cancel") {
				t.Fatalf("driver exit %v, context %v", err, ctx.Err())
			}
			if _, err := os.Stat(filepath.Join(d, "closed")); err != nil {
				t.Fatal("server has not closed", err)
			}
			cwd, err := os.ReadFile(filepath.Join(d, "cwd"))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(string(cwd)); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("temporary state retained")
			}
			c, err := modelcatalog.DecodeOpenCodeCapture(output.Bytes(), "2.6.6", "linux/amd64")
			if mode != "success" {
				if err == nil || c != nil {
					t.Fatal("published incomplete evidence")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			compact, err := json.Marshal(c)
			if err != nil || bytes.Contains(compact, []byte("unrelated")) || !bytes.Contains(compact, []byte(`"variants":["high"]`)) {
				t.Fatal("bad projection", err)
			}
			if _, err := modelcatalog.DecodeOpenCodeCapture(output.Bytes(), "2.6.7", "linux/amd64"); err == nil {
				t.Fatal("other package version accepted")
			}
		})
	}
}
