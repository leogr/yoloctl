package session

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/leogr/yoloctl/internal/atomicfile"
	"github.com/leogr/yoloctl/internal/strictyaml"
)

// Tombstone records the agent's exit when it happens with no client
// attached (and, for uniformity, on every exit): written atomically by
// the holder, reported once by the next attach, then cleared.
type Tombstone struct {
	ExitCode int       `yaml:"exit_code"`
	ExitedAt time.Time `yaml:"exited_at"`
	// LaunchToken repeats the holder's launch correlation token (see
	// Marker.LaunchToken). Empty for holders started without one.
	LaunchToken string `yaml:"launch_token,omitempty"`
	// PiResumeRefusal carries a recovery hint for this launch.
	PiResumeRefusal PiResumeRefusal `yaml:"pi_resume_refusal,omitempty"`
}

// ModelSelection records the inputs sent for one launch and their source.
// An agent report can later describe a different effective pair.
type ModelSelection struct {
	Model    string `yaml:"model,omitempty" json:"model,omitempty"`
	Effort   string `yaml:"effort,omitempty" json:"effort,omitempty"`
	Provider string `yaml:"provider,omitempty" json:"provider,omitempty"`
	Source   string `yaml:"source,omitempty" json:"source,omitempty"`
	Version  string `yaml:"version,omitempty" json:"version,omitempty"`
	Reason   string `yaml:"reason,omitempty" json:"reason,omitempty"`
}

// Marker records that an agent session was started and may still be
// running. Written by the holder at startup, removed when the agent
// exits through the holder. See MarkerPath for how its presence is
// interpreted.
type Marker struct {
	StartedAt time.Time `yaml:"started_at"`
	HolderPID int       `yaml:"holder_pid"`
	// LaunchToken is the correlation token the controller passed for this
	// launch (UnitSpec.LaunchToken). It binds the holder to one conversation
	// reservation; it is not a secret and grants nothing. Empty for holders
	// started without one, including every older build's.
	LaunchToken string `yaml:"launch_token,omitempty"`
	// LaunchPolicy and Tracked describe this launch even after a declaration edit.
	// An empty policy is a marker from a holder with no mode evidence.
	LaunchPolicy   string          `yaml:"launch_policy,omitempty"`
	Tracked        bool            `yaml:"tracked,omitempty"`
	Run            RunIdentity     `yaml:"run,omitempty"`
	ModelSelection *ModelSelection `yaml:"model_selection,omitempty"`
	// ModelStatsSession matches the opaque session in this holder's stats.
	// It binds the marker even when there is no model selection.
	ModelStatsSession string `yaml:"model_stats_session,omitempty"`
}

// Identity names one holder incarnation: its PID and start time, which every
// build writes at holder startup. It is empty for an incomplete marker.
func (m Marker) Identity() string {
	if m.HolderPID <= 0 || m.StartedAt.IsZero() {
		return ""
	}
	return fmt.Sprintf("%d@%s", m.HolderPID, m.StartedAt.UTC().Format(time.RFC3339Nano))
}

// ValidLaunchPolicy checks the mode and tracking bit carried by the holder.
// A legacy or non-agent holder can omit both.
func ValidLaunchPolicy(mode string, tracked bool) bool {
	switch mode {
	case "keep", "new":
		return tracked
	case "", "unmanaged", "unsupported":
		return !tracked
	default:
		return false
	}
}

// ValidLaunchToken reports whether t is a launch correlation token: 32
// lowercase hexadecimal characters (128 bits).
func ValidLaunchToken(t string) bool {
	if len(t) != 32 {
		return false
	}
	for _, c := range t {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// WriteTombstone writes t atomically (tmp + rename), creating the parent
// directory if needed.
func WriteTombstone(path string, t Tombstone) error {
	return writeYAML(path, t)
}

// WriteMarker writes m atomically, creating the parent directory if
// needed.
func WriteMarker(path string, m Marker) error {
	return writeYAML(path, m)
}

// Refusal is the holder's startup refusal record (RefusalPath).
type Refusal struct {
	Reason string `yaml:"reason"`
}

// RefusalNoMkfifo: the box's image has no mkfifo (directive 61).
const RefusalNoMkfifo = "no-mkfifo"

// WriteRefusal writes r atomically, creating the parent directory if needed.
func WriteRefusal(path string, r Refusal) error {
	return writeYAML(path, r)
}

// RemoveMarker removes the marker; missing is fine.
func RemoveMarker(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// writeYAML atomically writes v as YAML at path, mode 0600, parent dirs
// 0700 — session state is root-only on the VM.
func writeYAML(path string, v any) error {
	data, err := strictyaml.Marshal(v)
	if err != nil {
		return fmt.Errorf("session: marshal %s: %w", path, err)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return atomicfile.Write(path, data, 0o600)
}
