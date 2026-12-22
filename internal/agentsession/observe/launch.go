package observe

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/safepath"

	"golang.org/x/sys/unix"
)

// EnvLaunch selects a private untracked launch directory. The holder token
// itself is never put into the agent's environment.
const EnvLaunch = "YOLOCTL_AGENT_LAUNCH"

func LaunchSelector(token string) string {
	if len(token) != 32 || strings.Trim(token, "0123456789abcdef") != "" {
		return ""
	}
	digest := sha256.Sum256([]byte("yoloctl agent launch\x00" + token))
	return hex.EncodeToString(digest[:])
}

func ValidLaunchSelector(selector string) bool {
	return len(selector) == sha256.Size*2 && strings.Trim(selector, "0123456789abcdef") == ""
}

func launchName(selector string) string { return "launch-" + selector }

// PrepareLaunch creates an untracked report leaf. The caller has ruled out
// a running holder and keeps the identified previous leaf until its evidence
// has been folded. Failed allocations do not disturb that retained evidence.
func PrepareLaunch(dir, selector, retain string, uid, gid int) error {
	if !ValidLaunchSelector(selector) || retain != "" && !ValidLaunchSelector(retain) {
		return unavailable("invalid launch selector")
	}
	root, err := openRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(root) }()
	names, err := readNames(root, RootInodes)
	if err != nil {
		return unavailable("list observation root: %v", err)
	}
	for _, name := range names {
		if old, ok := strings.CutPrefix(name, "launch-"); ok && ValidLaunchSelector(old) && old != selector && old != retain {
			if err := removeAt(root, name, 0); err != nil {
				return unavailable("prune %s: %v", name, err)
			}
		}
	}
	return createGeneration(root, launchName(selector), uid, gid)
}

// LaunchSnapshot contains only sanitized events for the most recent report
// groups in one untracked launch. It has no conversation IDs or authority.
type LaunchSnapshot struct {
	Selection *Observation
	Version   *Observation
	Context   *Observation
	State     *Observation
	Plan      *Observation
	Session   *Observation
	Turn      *Observation
	EndedAt   time.Time
}

// RecipeForeground is the holder-scoped private evidence read only by a
// recipe and its pre-stop checks. It is never included in the report sample.
type RecipeForeground struct {
	Session             string    `json:"session"`
	ForegroundAt        time.Time `json:"foreground_at"`
	State               string    `json:"state"`
	StateAt             time.Time `json:"state_at"`
	Home                bool      `json:"home"`
	Directory           string    `json:"directory"`
	CompactionStartedAt time.Time `json:"compaction_started_at"`
	CompactedAt         time.Time `json:"compacted_at"`
}

func readLaunchFile(dir, selector, name string, uid int, limit int64) ([]byte, error) {
	if !ValidLaunchSelector(selector) {
		return nil, ErrUnavailable
	}
	root, err := openRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = unix.Close(root) }()
	leaf, err := unix.Openat(root, launchName(selector), dirFlags, 0)
	if err != nil {
		return nil, unavailable("launch observation directory: %v", err)
	}
	defer func() { _ = unix.Close(leaf) }()
	var st unix.Stat_t
	if err := unix.Fstat(leaf, &st); err != nil || st.Uid != uint32(uid) || st.Mode&0o7777 != 0o700 {
		return nil, unavailable("the launch observation directory is not private")
	}
	raw, info, err := safepath.ReadFileInfo(dir, filepath.Join(launchName(selector), name), limit)
	if err != nil {
		return nil, err
	}
	if !singleOwned(info, uid) || info.Mode().Perm() != 0o600 {
		return nil, unavailable("the launch observation report is not private")
	}
	return raw, nil
}

type launchWitness struct {
	V        int    `json:"v"`
	Revision uint64 `json:"revision"`
	RecipeForeground
	EndedAt        time.Time `json:"ended_at"`
	Prompt         string    `json:"prompt"`
	PromptAt       time.Time `json:"prompt_at"`
	IdentityAt     time.Time `json:"identity_at"`
	FinalAt        time.Time `json:"final_at"`
	OpenCodePID    int       `json:"opencode_pid"`
	OpenCodeSample uint64    `json:"opencode_sample"`
	OpenCodeAt     time.Time `json:"opencode_at"`
}

func readLaunchWitness(dir, selector string, uid int) (launchWitness, error) {
	var witness launchWitness
	raw, err := readLaunchFile(dir, selector, "recipe.json", uid, LineBytes)
	if err != nil {
		return witness, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var extra any
	if err := dec.Decode(&witness); err != nil || dec.Decode(&extra) != io.EOF || witness.V != 1 || witness.Revision == 0 {
		return launchWitness{}, unavailable("invalid launch observation revision")
	}
	return witness, nil
}

// ReadLaunchSnapshot checks the private witness revision beside the atomic
// sample. If a writer failed partway through publication, the previous
// selection is not presented as the new foreground's report.
func ReadLaunchSnapshot(ctx context.Context, dir, selector string, uid int, readAt time.Time) (LaunchSnapshot, error) {
	var result LaunchSnapshot
	if err := ctx.Err(); err != nil {
		return result, err
	}
	raw, err := readLaunchFile(dir, selector, "snapshot.json", uid, FileBytes)
	if errors.Is(err, fs.ErrNotExist) {
		if _, witnessErr := readLaunchWitness(dir, selector, uid); errors.Is(witnessErr, fs.ErrNotExist) {
			return result, nil
		}
	}
	if err != nil {
		return result, err
	}
	var wire struct {
		V        int                        `json:"v"`
		Revision uint64                     `json:"revision"`
		EndedAt  time.Time                  `json:"ended_at"`
		Groups   map[string]json.RawMessage `json:"groups"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var extra any
	if err := dec.Decode(&wire); err != nil || dec.Decode(&extra) != io.EOF || wire.V != 1 || wire.Revision == 0 || wire.Groups == nil {
		return result, unavailable("invalid launch observation snapshot")
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	witness, err := readLaunchWitness(dir, selector, uid)
	if err != nil || witness.Revision != wire.Revision {
		return result, unavailable("launch observation publication changed")
	}
	if !wire.EndedAt.IsZero() && !StorableTime(wire.EndedAt) {
		return result, unavailable("invalid launch end time")
	}
	result.EndedAt = wire.EndedAt
	groups := map[string]**Observation{"selection": &result.Selection, "version": &result.Version, "context": &result.Context,
		"state": &result.State, "plan": &result.Plan, "session": &result.Session, "turn": &result.Turn}
	for name, raw := range wire.Groups {
		target := groups[name]
		ob, ok := parseLineScoped(raw, 0, 0, 0, readAt, true)
		if target == nil || !ok || !validSnapshotGroup(name, ob) {
			return LaunchSnapshot{}, unavailable("invalid launch observation group")
		}
		*target = &ob
	}
	return result, nil
}

func validSnapshotGroup(name string, ob Observation) bool {
	switch name {
	case "selection":
		return ob.SelectionRead
	case "version":
		return ob.Version != ""
	case "context":
		return ob.Context != nil
	case "state":
		return ob.State != ""
	case "plan":
		return ob.Plan != nil
	case "session":
		return ob.Session != nil
	case "turn":
		return ob.TurnModel != ""
	}
	return false
}

// ReadRecipeForeground reads only the private holder witness used for
// listener handoff. A completed foreground is no longer a current source.
func ReadRecipeForeground(dir, selector string, uid int) (RecipeForeground, error) {
	witness, err := readLaunchWitness(dir, selector, uid)
	if err != nil || !witness.validForeground() {
		return RecipeForeground{}, unavailable("no verified recipe foreground report")
	}
	return witness.RecipeForeground, nil
}

// ReadOpenCodeRecipeForeground uses the same private launch leaf as the
// UUID adapters, with OpenCode's native route and visit requirements.
func ReadOpenCodeRecipeForeground(dir, selector string, uid int) (RecipeForeground, error) {
	witness, err := readLaunchWitness(dir, selector, uid)
	if err != nil || !witness.validOpenCodeForeground() {
		return RecipeForeground{}, unavailable("no verified recipe foreground report")
	}
	return witness.RecipeForeground, nil
}

func (w launchWitness) validOpenCodeForeground() bool {
	if w.OpenCodePID < 1 || w.OpenCodeSample == 0 || !w.EndedAt.IsZero() ||
		w.ForegroundAt.IsZero() || !StorableTime(w.ForegroundAt) || !path.IsAbs(w.Directory) || strings.ContainsAny(w.Directory, "\x00\r\n") ||
		w.Home && w.Session != "" || !w.Home && !agentprofile.ValidSessionID(agentprofile.SessionIDFormatOpenCode, w.Session) ||
		w.State != "" && (!ValidState(w.State) || w.StateAt.IsZero() || !StorableTime(w.StateAt) || w.StateAt.Before(w.ForegroundAt)) {
		return false
	}
	if w.CompactionStartedAt.IsZero() && w.CompactedAt.IsZero() {
		return true
	}
	return !w.Home && !w.CompactionStartedAt.IsZero() && !w.CompactedAt.IsZero() &&
		StorableTime(w.CompactionStartedAt) && StorableTime(w.CompactedAt) &&
		!w.CompactedAt.Before(w.CompactionStartedAt) && !w.CompactedAt.After(w.ForegroundAt)
}

func (w launchWitness) validForeground() bool {
	return w.EndedAt.IsZero() && agentprofile.ValidSessionID(agentprofile.SessionIDFormatUUID, w.Session) && !w.ForegroundAt.IsZero() && StorableTime(w.ForegroundAt) &&
		(w.State == "" || ValidState(w.State) && !w.StateAt.IsZero() && StorableTime(w.StateAt))
}

// ReadLaunchQueryTarget returns the transient thread/turn evidence for an
// independently verified untracked Codex holder. It is never a view field.
func ReadLaunchQueryTarget(dir, selector string, uid int) (thread, turn string) {
	witness, err := readLaunchWitness(dir, selector, uid)
	if err != nil || !witness.validForeground() {
		return "", ""
	}
	if witness.FinalAt.IsZero() && agentprofile.ValidPromptID("", witness.Prompt) && !witness.PromptAt.Before(witness.ForegroundAt) {
		turn = witness.Prompt
	}
	return witness.Session, turn
}
