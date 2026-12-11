package observe

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"time"

	"github.com/leogr/yoloctl/internal/agentfailure"
	"github.com/leogr/yoloctl/internal/safepath"
	"golang.org/x/sys/unix"
)

const (
	piRecipeDir        = "pi-recipe"
	PiRecipeBindingEnv = "YOLOCTL_PI_RECIPE_BINDING"
)

// PiRecipeEvidence is an untracked Pi holder's foreground session evidence.
// The session value is a fingerprint of Pi's ID.
type PiRecipeEvidence struct {
	Session         string             `json:"session"`
	CompactedAt     time.Time          `json:"compacted_at,omitzero"`
	StartedAt       time.Time          `json:"started_at,omitzero"`
	NewSessionReady bool               `json:"clear_ready,omitempty"`
	ListenerPID     int                `json:"listener_pid,omitempty"`
	ListenerSince   time.Time          `json:"listener_since,omitzero"`
	Failure         *PiFailureEvidence `json:"failure,omitempty"`
}

// PiFailureEvidence describes a settled foreground error. Only a symbolic code
// crosses the boundary, and unclassified errors omit it.
type PiFailureEvidence struct {
	Code string    `json:"code,omitempty"`
	At   time.Time `json:"at"`
}

func PiRecipeBinding(launchToken string) string {
	hash := sha256.Sum256([]byte(launchToken))
	return hex.EncodeToString(hash[:])
}

// PreparePiRecipe replaces only the Pi evidence leaf. Call it when launching
// the next Pi holder, after the existing runtime path has ruled out reattach.
func PreparePiRecipe(dir string, uid, gid int) error {
	fd, err := openRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(fd) }()
	if err := removeAt(fd, piRecipeDir, 0); err != nil {
		return err
	}
	return createGeneration(fd, piRecipeDir, uid, gid)
}

func ReadPiRecipe(dir, launchToken string, uid int) (PiRecipeEvidence, error) {
	var empty PiRecipeEvidence
	if launchToken == "" {
		return empty, ErrUnavailable
	}
	root, err := openRoot(dir)
	if err != nil {
		return empty, err
	}
	defer func() { _ = unix.Close(root) }()
	leaf, err := unix.Openat(root, piRecipeDir, dirFlags, 0)
	if err != nil {
		return empty, err
	}
	defer func() { _ = unix.Close(leaf) }()
	var st unix.Stat_t
	if err := unix.Fstat(leaf, &st); err != nil || st.Uid != uint32(uid) || st.Mode&0o7777 != 0o700 {
		return empty, errors.New("the Pi observation directory is not private")
	}
	raw, info, err := safepath.ReadFileInfo(dir, filepath.Join(piRecipeDir, "session.json"), LineBytes)
	if err != nil {
		return empty, err
	}
	if !singleOwned(info, uid) || info.Mode().Perm() != 0o600 {
		return empty, errors.New("the Pi observation report is not private")
	}
	var report struct {
		PiRecipeEvidence
		Binding string `json:"binding"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&report); err != nil {
		return empty, err
	}
	var extra any
	if dec.Decode(&extra) != io.EOF || report.Binding != PiRecipeBinding(launchToken) {
		return empty, errors.New("the Pi observation does not name this holder")
	}
	if hash, err := hex.DecodeString(report.Session); err != nil || len(hash) != sha256.Size ||
		!report.CompactedAt.IsZero() && !StorableTime(report.CompactedAt) ||
		!report.StartedAt.IsZero() && !StorableTime(report.StartedAt) ||
		!report.ListenerSince.IsZero() && (!report.NewSessionReady || report.ListenerPID < 1 || !StorableTime(report.ListenerSince)) ||
		report.ListenerSince.IsZero() && report.ListenerPID != 0 {
		return empty, errors.New("the Pi observation has invalid conversation evidence")
	}
	if failure := report.Failure; failure != nil &&
		(failure.At.IsZero() || !StorableTime(failure.At) || failure.Code != "" && !agentfailure.ValidCode(failure.Code)) {
		return empty, errors.New("the Pi observation has invalid failure evidence")
	}
	return report.PiRecipeEvidence, nil
}
