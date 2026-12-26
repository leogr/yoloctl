package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/container"
)

// The devcontainer merge skips a forward whose published listener an
// explicit --port already claims — previously the duplicate tuple failed
// Config.Validate at Save.
func TestBuildAgentboxConfig_DevcontainerPortDedupe(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	wd := canonicalTempDir(t)
	saveSpaceForTest(t, "default", wd)
	if err := os.MkdirAll(filepath.Join(wd, ".devcontainer"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(wd, ".devcontainer", "devcontainer.json"),
		[]byte(`{"forwardPorts": [3000, 9090]}`), 0o644); err != nil {
		t.Fatalf("write devcontainer.json: %v", err)
	}
	workdir, _, err := agentbox.NewHostWorkdir(wd)
	if err != nil {
		t.Fatalf("NewHostWorkdir: %v", err)
	}
	opts := agentboxCreateOptions{
		Space:   "default",
		Name:    "coder",
		Image:   "img:1",
		Ports:   []agentbox.Port{{Published: 3000, Target: 3000}},
		workdir: workdir,
	}
	cfg, _, err := buildAgentboxConfig(t.Context(), opts)
	if err != nil {
		t.Fatalf("buildAgentboxConfig: %v", err)
	}
	want := []agentbox.Port{{Published: 3000, Target: 3000}, {Published: 9090, Target: 9090}}
	if !slices.Equal(cfg.Ports, want) {
		t.Errorf("ports = %v, want deduped %v", cfg.Ports, want)
	}
	if err := cfg.Validate(); err != nil {
		t.Errorf("deduped config must validate: %v", err)
	}
}

// A port of another container is left out with a warning; the valid ports on
// either side stay.
func TestCreateKeepsTheValidDevcontainerPorts(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	wd := canonicalTempDir(t)
	saveSpaceForTest(t, "default", wd)
	if err := os.WriteFile(filepath.Join(wd, ".devcontainer.json"), []byte(`{"forwardPorts": [3000, "db:5432", "8080:80"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	workdir, _, err := agentbox.NewHostWorkdir(wd)
	if err != nil {
		t.Fatal(err)
	}
	opts := agentboxCreateOptions{Space: "default", Name: "coder", Image: "img:1", workdir: workdir}
	cfg, _, err := buildAgentboxConfig(t.Context(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if want := []agentbox.Port{{Published: 3000, Target: 3000}, {Published: 8080, Target: 80}}; !slices.Equal(cfg.Ports, want) {
		t.Errorf("ports = %v, want %v", cfg.Ports, want)
	}
	var logs bytes.Buffer
	t.Cleanup(bindCLITestLogger(t, &logs))
	warnSkippedDevcontainerPorts(t.Context(), opts)
	if want := `devcontainer.json: skipped forwardPorts[1]; only port numbers such as 3000 or "8080:3000" work. The other ports are kept.`; strings.Count(logs.String(), want) != 1 {
		t.Errorf("warning = %q", logs.String())
	}
	opts.skipDevcontainerPorts = true // box copy reads no devcontainer.json
	logs.Reset()
	if warnSkippedDevcontainerPorts(t.Context(), opts); logs.Len() != 0 {
		t.Errorf("a copy warned: %q", logs.String())
	}
}

// Entries with an impossible port must not stop the creation: it saves the
// declaration only after this validation.
func TestCreateSkipsImpossibleDevcontainerPorts(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	wd := canonicalTempDir(t)
	saveSpaceForTest(t, "default", wd)
	workdir, _, err := agentbox.NewHostWorkdir(wd)
	if err != nil {
		t.Fatal(err)
	}
	for _, entries := range []string{`[3000, "db:5432", "8080:0"]`, `[3000, "0:80", "65536:80"]`} {
		if err := os.WriteFile(filepath.Join(wd, ".devcontainer.json"), []byte(`{"forwardPorts": `+entries+`}`), 0o644); err != nil {
			t.Fatal(err)
		}
		opts := agentboxCreateOptions{Space: "default", Name: "coder", Image: "img:1", workdir: workdir}
		cfg, _, err := buildAgentboxConfig(t.Context(), opts)
		if err != nil {
			t.Fatal(err)
		}
		if want := []agentbox.Port{{Published: 3000, Target: 3000}}; !slices.Equal(cfg.Ports, want) {
			t.Errorf("%s: ports = %v, want %v", entries, cfg.Ports, want)
		}
		if err := cfg.Validate(); err != nil {
			t.Errorf("%s: %v", entries, err)
		}
		var logs bytes.Buffer
		restore := bindCLITestLogger(t, &logs)
		warnSkippedDevcontainerPorts(t.Context(), opts)
		restore()
		if n := strings.Count(logs.String(), "devcontainer.json: skipped forwardPorts["); n != 2 {
			t.Errorf("%s: %d warnings: %q", entries, n, logs.String())
		}
	}
}

// The refusal of an edit names the command that corrects the entry.
func TestEditedPortsAreTCPOnLoopback(t *testing.T) {
	saved := &agentbox.Config{Name: "coder", Space: "work"}
	edited := &agentbox.Config{Name: "coder", Space: "work", Ports: []agentbox.Port{{Published: 53, Target: 53, Protocol: "udp"}}}
	const want = "ports[0]: a box port is always TCP on 127.0.0.1; remove protocol and host_ip from this entry with yoloctl box edit coder --space work"
	if err := checkEditedPorts(saved, edited); err == nil || err.Error() != want {
		t.Fatalf("got %v", err)
	}
	if err := checkEditedPorts(edited, edited); err != nil {
		t.Fatalf("a saved entry blocks another edit: %v", err)
	}
}

// box show and box inspect describe an unconfined network with one line.
func TestUnconfinedNetworkIsShownByShowAndInspect(t *testing.T) {
	const want = "⚠ UNCONFINED — no allow-list/L7 proxy; new connections to private networks stay restricted (other confinement layers intact)\n"
	var show, inspect, confined bytes.Buffer
	if err := writeAgentboxShow(&show, &container.Details{Name: "coder"}, "work", landlockState{}, agentStateMount{}, agentboxShowMetadata{UnconfinedNetwork: true}, sessionStatus{}, nil); err != nil {
		t.Fatal(err)
	}
	writeInspectManifest(&inspect, &inspectManifest{UnconfinedNetwork: true})
	writeInspectManifest(&confined, &inspectManifest{})
	if !strings.Contains(show.String(), "Network:  "+want) || !strings.Contains(inspect.String(), "  Network:      "+want) || strings.Contains(confined.String(), "Network:") {
		t.Fatalf("show:\n%s\ninspect:\n%s\nconfined:\n%s", show.String(), inspect.String(), confined.String())
	}
}
