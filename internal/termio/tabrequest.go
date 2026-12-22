package termio

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/layout"
)

// TabRequestFDEnv names the private channel a TUI gives only to `space view`
// and native `chat`/`follow` tabs, or an attaching CLI child for input readiness
// and its lifecycle resume target.
// The view uses it to ask for a new attach tab
// instead of taking over its own tab. Requests are typed. They carry a space
// and box name (plus, from chat, the participant's immutable identities),
// or a pinned file mode/path/root. From native chat and Follow only, they
// can instead carry one visible yoloctl command line the person activated,
// with the target its chip showed (`present`). The TUI validates every
// request before opening anything. It parses and classifies a `present`
// line itself, never takes the view's verdict, and accepts it only in a
// host TUI.
const TabRequestFDEnv = "YOLOCTL_TUI_REQUEST_FD"

// SetupInputEnv marks a CLI child whose frontend holds setup input until the
// child explicitly opens it through its inherited tab-request channel.
const SetupInputEnv = "YOLOCTL_TUI_SETUP_INPUT"

const (
	InputHold      = "input-hold"
	InputRead      = "input-read"
	InputAck  byte = 1
)

// WindowDiskEnv names the disk a host TUI window entered for its space,
// given to its children beside the space. A chat or Follow view offers a
// chip's ▶ Run only for a source on that disk; a box's TUI never sets it.
const WindowDiskEnv = "YOLOCTL_TUI_SPACE_DISK"

// maxTabRequest bounds one request line.
const maxTabRequest = 1024

type TabRequest struct {
	FollowBounded bool   `json:"follow_bounded,omitempty"`
	FollowMode    string `json:"follow_mode,omitempty"`
	FollowPath    string `json:"follow_path,omitempty"`
	FollowRoot    string `json:"follow_root,omitempty"`
	FollowBase    string `json:"follow_base,omitempty"`
	FollowOrigin  string `json:"follow_origin,omitempty"`
	FollowDefault string `json:"follow_default,omitempty"`
	Op            string `json:"op"` // attach, resume-target, follow-context or follow
	Space         string `json:"space"`
	Box           string `json:"box"`
	// A chat participant attach names the room, member and box identities
	// the click resolved; `box attach` re-validates them under the native
	// lock, so revocation or name reuse cannot redirect it. ChatAllowStart
	// records the human's confirmation to start a stopped box.
	ChatRoomID     string `json:"chat_room_id,omitempty"`
	ChatMemberID   string `json:"chat_member_id,omitempty"`
	ChatBoxID      string `json:"chat_box_id,omitempty"`
	ChatAllowStart bool   `json:"chat_allow_start,omitempty"`
	// ChatGeneration and ChatHolder name the exact running launch a terminal
	// wait was observed on: the attach joins only that holder and never
	// starts a session. Both or neither.
	ChatGeneration uint64 `json:"chat_generation,omitempty"`
	ChatHolder     string `json:"chat_holder,omitempty"`
	// ChatDiskID and ChatDeclarationID name a box outside the chat by its
	// exact running session instead of a room membership: the space's disk,
	// the box's declaration ID when it has one, and the launch generation and
	// holder above. Never with room, member or box identities, nor start
	// consent (ValidateExactSession).
	ChatDiskID        string `json:"chat_disk_id,omitempty"`
	ChatDeclarationID string `json:"chat_declaration_id,omitempty"`
	NoAutoupdate      bool   `json:"no_autoupdate,omitempty"`
	Passthrough       bool   `json:"passthrough,omitempty"`
	// A present request is one chip activation: the card's pinned line, the
	// disk and box ID its chip showed, and the view's activation count, which
	// the TUI consumes once per view session. A ⚠ Confirm chip adds its
	// class and the losses it names (short tokens); the TUI asks first. A
	// present-withdraw carries only the count of a Confirm activation whose
	// card changed: the TUI closes that popup.
	PresentLine  string `json:"present_line,omitempty"`
	PresentDisk  string `json:"present_disk,omitempty"`
	PresentBoxID string `json:"present_box_id,omitempty"`
	// PresentSourceDisk is the disk of what the view shows, sent when the
	// line names another space: the TUI checks it against its own space.
	PresentSourceDisk string `json:"present_source_disk,omitempty"`
	PresentGesture    uint64 `json:"present_gesture,omitempty"`
	PresentClass      string `json:"present_class,omitempty"`
	// PresentWarning is the tokens joined by commas (the request stays a
	// comparable value).
	PresentWarning string `json:"present_warning,omitempty"`
}

// The classes a present request names: "" or PresentRun for ▶ Run, and
// PresentConfirm for ⚠ Confirm.
const (
	PresentRun     = "run"
	PresentConfirm = "confirm"
)

// PresentRequestFits reports whether a present request fits one frame; a card
// whose request would not fit offers Copy only, never a Run that vanishes.
func PresentRequestFits(r TabRequest) bool {
	raw, err := json.Marshal(r)
	return err == nil && len(raw) < maxTabRequest
}

// Present reports whether the request carries any present field.
func (r TabRequest) Present() bool {
	return r.PresentLine != "" || r.PresentDisk != "" || r.PresentBoxID != "" || r.PresentGesture != 0 || r.PresentClass != "" || r.PresentWarning != ""
}

// Warning is the tokens of a Confirm's PresentWarning, nil for none.
func (r TabRequest) Warning() []string {
	if r.PresentWarning == "" {
		return nil
	}
	return strings.Split(r.PresentWarning, ",")
}

// ValidateWithdraw accepts only a present-withdraw: a count and nothing else.
func (r TabRequest) ValidateWithdraw() error {
	w := r
	w.Op, w.PresentGesture = "", 0
	if r.Op != "present-withdraw" || r.PresentGesture == 0 || w != (TabRequest{}) {
		return errors.New("invalid present withdrawal")
	}
	return nil
}

// ValidatePresent accepts only a complete present request and nothing else:
// a line, a disk, a gesture, an optional box ID, no other field.
func (r TabRequest) ValidatePresent() error {
	if r.Op != "present" || r.Space != "" || r.Box != "" || r.Follow() || r.Chat() || r.NoAutoupdate || r.Passthrough ||
		r.PresentLine == "" || len(r.PresentLine) > maxTabRequest || !utf8.ValidString(r.PresentLine) || strings.ContainsAny(r.PresentLine, "\x00\n\r") ||
		layout.ValidateIdentity(r.PresentDisk) != nil || r.PresentBoxID != "" && layout.ValidateIdentity(r.PresentBoxID) != nil || r.PresentGesture == 0 ||
		r.PresentSourceDisk != "" && layout.ValidateIdentity(r.PresentSourceDisk) != nil {
		return errors.New("invalid present request")
	}
	switch r.PresentClass {
	case "", PresentRun:
		if r.PresentWarning != "" {
			return errors.New("invalid present request")
		}
	case PresentConfirm:
		tokens := r.Warning()
		if len(tokens) == 0 || len(tokens) > 8 {
			return errors.New("invalid present request")
		}
		for _, w := range tokens {
			if w == "" || len(w) > 32 || strings.TrimFunc(w, func(c rune) bool { return c >= 'a' && c <= 'z' || c == '-' }) != "" {
				return errors.New("invalid present request")
			}
		}
	default:
		return errors.New("invalid present request")
	}
	return nil
}

// ResumeTargetKind is selected by the host from the original command class;
// a resume message can supply names, never select a command or carry argv.
type ResumeTargetKind uint8

const (
	ResumeTargetNone ResumeTargetKind = iota
	ResumeTargetBox
	ResumeTargetSpace
)

func (r TabRequest) ValidateResumeTarget(kind ResumeTargetKind) error {
	if r.Op != "resume-target" || r.Follow() || r.Chat() || r.Present() || layout.ValidateExistingSpaceName(r.Space) != nil {
		return errors.New("invalid resume target")
	}
	switch kind {
	case ResumeTargetBox:
		if layout.ValidateName("agentbox", r.Box) == nil {
			return nil
		}
	case ResumeTargetSpace:
		if r.Box == "" && !r.NoAutoupdate && !r.Passthrough {
			return nil
		}
	}
	return errors.New("resume target does not match command class")
}

// Chat reports whether the request carries any chat attachment field.
func (r TabRequest) Chat() bool {
	return r.ChatRoomID != "" || r.ChatMemberID != "" || r.ChatBoxID != "" || r.ChatAllowStart || r.ChatGeneration != 0 || r.ChatHolder != "" ||
		r.ChatDiskID != "" || r.ChatDeclarationID != ""
}

// ValidateChat accepts only a complete guarded chat attach: valid names and
// all three identities. A partial guard is never downgraded to a plain attach.
func (r TabRequest) ValidateChat() error {
	if r.Op != "attach" || r.Follow() || r.Present() || r.NoAutoupdate || r.Passthrough || layout.ValidateExistingSpaceName(r.Space) != nil || layout.ValidateName("agentbox", r.Box) != nil {
		return errors.New("invalid chat attach target")
	}
	for _, id := range []string{r.ChatRoomID, r.ChatMemberID, r.ChatBoxID} {
		if layout.ValidateIdentity(id) != nil {
			return errors.New("chat attach requires valid room, member and box identities")
		}
	}
	if r.ChatDiskID != "" || r.ChatDeclarationID != "" {
		return errors.New("chat attach names either a room membership or a box's exact session, not both")
	}
	if (r.ChatGeneration == 0) != (r.ChatHolder == "") || r.ChatHolder != "" && (r.ChatAllowStart || !validHolder(r.ChatHolder)) {
		return errors.New("chat attach to an exact session requires its launch and holder, and never starts one")
	}
	return nil
}

// validHolder accepts a marker identity, PID@RFC3339 time: printable, no
// space, bounded.
func validHolder(s string) bool {
	if len(s) > 64 || !strings.Contains(s, "@") {
		return false
	}
	for _, c := range s {
		if c <= ' ' || c > '~' {
			return false
		}
	}
	return true
}

// ValidateExactSession accepts only a complete guarded attach to the exact
// running session of a box outside the chat: valid names, the space's disk,
// the launch generation and holder, and a valid declaration ID when given.
// No room, member or box identity and no start consent: a partial or mixed
// guard is never downgraded to a plain attach.
func (r TabRequest) ValidateExactSession() error {
	if r.Op != "attach" || r.Follow() || r.Present() || r.NoAutoupdate || r.Passthrough || layout.ValidateExistingSpaceName(r.Space) != nil || layout.ValidateName("agentbox", r.Box) != nil {
		return errors.New("invalid exact-session attach target")
	}
	if r.ChatRoomID != "" || r.ChatMemberID != "" || r.ChatBoxID != "" || r.ChatAllowStart {
		return errors.New("an exact-session attach names no chat membership and never starts a session")
	}
	if layout.ValidateIdentity(r.ChatDiskID) != nil || r.ChatDeclarationID != "" && layout.ValidateIdentity(r.ChatDeclarationID) != nil {
		return errors.New("an exact-session attach requires the space's disk identity and a valid declaration identity")
	}
	if r.ChatGeneration == 0 || !validHolder(r.ChatHolder) {
		return errors.New("an exact-session attach requires its launch and holder")
	}
	return nil
}

// ExactSessionArgs is the guarded `box attach` argv for a request that
// ValidateExactSession accepted.
func (r TabRequest) ExactSessionArgs() []string {
	args := []string{"box", "attach", r.Box, "--space", r.Space, "--chat-disk-id", r.ChatDiskID}
	if r.ChatDeclarationID != "" {
		args = append(args, "--chat-declaration-id", r.ChatDeclarationID)
	}
	return append(args, "--chat-generation", strconv.FormatUint(r.ChatGeneration, 10), "--chat-holder", r.ChatHolder)
}

// ChatAttachArgs is the guarded `box attach` argv for a validated request.
func (r TabRequest) ChatAttachArgs() []string {
	args := []string{"box", "attach", r.Box, "--space", r.Space, "--chat-room-id", r.ChatRoomID, "--chat-member-id", r.ChatMemberID, "--chat-box-id", r.ChatBoxID}
	if r.ChatAllowStart {
		args = append(args, "--chat-allow-start")
	}
	if r.ChatHolder != "" {
		args = append(args, "--chat-generation", strconv.FormatUint(r.ChatGeneration, 10), "--chat-holder", r.ChatHolder)
	}
	return args
}

// TabRequestPair returns the TUI end and the child end of a new channel.
func TabRequestPair() (*os.File, *os.File, error) { return ViewPair() }

// InheritedTabRequests opens the channel named by TabRequestFDEnv, or returns
// nil when the process was not started by a TUI tab that offers one.
func InheritedTabRequests() (*os.File, error) {
	fd, err := inheritedTabRequestFD()
	if err != nil || fd == 0 {
		return nil, err
	}
	return ViewFile(fd)
}

func inheritedTabRequestFD() (int, error) {
	value := os.Getenv(TabRequestFDEnv)
	if value == "" {
		return 0, nil
	}
	fd, err := strconv.Atoi(value)
	if err != nil || fd < 3 || fd > 1024 {
		return 0, errors.New("invalid tab request descriptor")
	}
	return fd, nil
}

func WriteTabRequest(w io.Writer, r TabRequest) error {
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if len(raw) >= maxTabRequest {
		return errors.New("tab request too large")
	}
	_, err = w.Write(append(raw, '\n'))
	return err
}

// ReadTabRequests delivers requests until the channel closes or a line is
// malformed or oversized.
func ReadTabRequests(r io.Reader, handle func(TabRequest)) error {
	s := bufio.NewScanner(r)
	s.Buffer(make([]byte, maxTabRequest), maxTabRequest)
	for s.Scan() {
		var req TabRequest
		d := json.NewDecoder(bytes.NewReader(s.Bytes()))
		d.DisallowUnknownFields()
		if err := d.Decode(&req); err != nil {
			return err
		}
		if err := d.Decode(new(any)); err != io.EOF {
			return errors.New("invalid tab request framing")
		}
		handle(req)
	}
	return s.Err()
}

// Follow fields are never downgraded to attach or resume metadata.
func (r TabRequest) Follow() bool {
	return r.FollowBounded || r.FollowMode != "" || r.FollowPath != "" || r.FollowRoot != "" || r.FollowBase != "" || r.FollowOrigin != "" || r.FollowDefault != ""
}
func (r TabRequest) NavigationContext() (filelink.Context, error) {
	c := filelink.Context{Mode: r.FollowMode, Space: r.Space, Root: r.FollowRoot, Base: r.FollowBase, SpaceDefault: r.FollowDefault}
	if r.Op != "follow-context" || r.FollowOrigin != "" || r.FollowBounded && r.FollowPath == "" || r.Box != "" || r.Chat() || r.Present() || r.NoAutoupdate || r.Passthrough {
		return c, errors.New("invalid navigation context")
	}
	if r.FollowPath != "" && (!filelink.CleanAbsolute(r.FollowPath) || !filelink.Within(r.FollowPath, c.Root) || filepath.Dir(r.FollowPath) != c.Base) {
		return c, errors.New("invalid source file context")
	}
	return c, c.Validate()
}
func (r TabRequest) FollowTarget() (filelink.Target, error) {
	t := filelink.Target{Mode: r.FollowMode, Space: r.Space, Root: r.FollowRoot, Path: r.FollowPath, Origin: r.FollowOrigin}
	if r.Op != "follow" || r.FollowBounded || r.FollowBase != "" || r.FollowDefault != "" || r.Box != "" || r.Chat() || r.Present() || r.NoAutoupdate || r.Passthrough || !filelink.CleanAbsolute(t.Path) || !filelink.ValidOrigin(t.Origin) {
		return t, errors.New("invalid follow request")
	}
	c := filelink.Context{Mode: t.Mode, Space: t.Space, Root: t.Root, Base: t.Root}
	if !c.Accept(t) {
		return t, errors.New("invalid follow boundary")
	}
	return t, nil
}
func NavigationRegistration(c filelink.Context) TabRequest {
	return TabRequest{Op: "follow-context", Space: c.Space, FollowMode: c.Mode, FollowRoot: c.Root, FollowBase: c.Base, FollowDefault: c.SpaceDefault}
}
func FollowRequest(t filelink.Target) TabRequest {
	return TabRequest{Op: "follow", Space: t.Space, FollowMode: t.Mode, FollowRoot: t.Root, FollowPath: t.Path, FollowOrigin: t.Origin}
}
