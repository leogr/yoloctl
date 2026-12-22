// Package controller implements the VM-owned space control protocol. Public
// methods are explicitly registered; the wire protocol is not a shell or a
// filesystem proxy.
package controller

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/leogr/yoloctl/internal/termio"
)

// Protocol 3 adds the structured "log" frame and Request.Log.
const ProtocolVersion = 3
const MaxFrame = 4 << 20
const MaxDocument = 1 << 20

// StorageWarningFlag opts an admin ping into the cheap startup disk notice.
// It is internal request metadata, not a public CLI option or read method.
const StorageWarningFlag = "storage-warning"

// Request identifies one registered operation. Flags preserve repeated values
// and the distinction between omitted and explicitly empty CLI options.
type Request struct {
	ID       string              `json:"id"`
	Method   string              `json:"method"`
	Space    string              `json:"space"`
	Args     []string            `json:"args,omitempty"`
	Flags    map[string][]string `json:"flags,omitempty"`
	Cwd      string              `json:"cwd,omitempty"`
	Terminal bool                `json:"terminal,omitempty"`
	View     bool                `json:"view,omitempty"`
	Cols     uint16              `json:"cols,omitempty"`
	Rows     uint16              `json:"rows,omitempty"`
	Term     string              `json:"term,omitempty"`
	Payload  json.RawMessage     `json:"payload,omitempty"`
	Session  *SessionPreferences `json:"session,omitempty"`
	// Dash preserves the positional boundary for box exec and space ssh.
	Dash int `json:"dash"`
	// Log is the host's --log-level (LogDebug, LogWarn, LogError; empty is
	// info). The worker filters with it; the host still decides format,
	// colour and folding.
	Log string `json:"log,omitempty"`
	// Present marks a command a person ran from a ```yoloctl chip: it only
	// adds refusals (see Present).
	Present *Present `json:"present,omitempty"`

	ExecMirror bool `json:"exec_mirror,omitempty"`

	// HostTerminal says that Terminal is the person's own shell, not a TUI
	// tab: a session that ends mid-frame must give the shell its screen back.
	HostTerminal bool `json:"host_terminal,omitempty"`
}

// The classes of a presented command: a one-click Run, capped to what a
// box operator of the space could run, and a Confirm the person approved in
// the TUI's popup, which runs with their own host authority.
const (
	PresentRun     = "run"
	PresentConfirm = "confirm"
)

// Present is what a chip showed when the person clicked it: the class, the
// disk, the box and, for a Confirm, the losses the popup named (Warning,
// short tokens). Whoever sends the request, the controller admits a Run
// only as a box operator of this space could run it, from the fixed list,
// and a Confirm only as one of the confirmed lines, on the disk and box the
// chip showed and with the same losses under the lock. It carries no
// authority: a forged or copied value makes a request stricter, never
// stronger.
type Present struct {
	Class   string   `json:"class"`
	DiskID  string   `json:"disk_id"`
	BoxID   string   `json:"box_id,omitempty"`
	Warning []string `json:"warning,omitempty"`
}

func (p *Present) validate() error {
	if p == nil {
		return nil
	}
	if p.Class != PresentRun && p.Class != PresentConfirm || len(p.DiskID) != 32 || len(p.BoxID) > 128 || !utf8.ValidString(p.BoxID) || bytes.ContainsRune([]byte(p.BoxID), 0) {
		return errors.New("invalid presented command")
	}
	if p.Class == PresentRun && len(p.Warning) > 0 || len(p.Warning) > 8 {
		return errors.New("invalid presented command")
	}
	for _, w := range p.Warning {
		if len(w) == 0 || len(w) > 32 || strings.TrimFunc(w, func(r rune) bool { return r >= 'a' && r <= 'z' || r == '-' }) != "" {
			return errors.New("invalid presented command")
		}
	}
	return nil
}

// Holder tuning and terminal identity travel to the VM. Host integration policy
// stays host-owned; these fields grant no clipboard or browser access.
type SessionPreferences struct {
	Terminal      termio.TerminalIdentity `json:"terminal,omitempty"`
	RingBytes     int                     `json:"ring_bytes,omitempty"`
	TitleTemplate string                  `json:"title_template,omitempty"`
	// AgentIcons maps agent name to the {agent-icon} title text.
	AgentIcons map[string]string `json:"agent_icons,omitempty"`
}

type Hello struct {
	Protocol   int    `json:"protocol"`
	Bundle     string `json:"bundle"`
	Space      string `json:"space"`
	Generation string `json:"generation"`
}

type Frame struct {
	ImageRetryJob string   `json:"image_retry_job,omitempty"`
	Type          string   `json:"type"`
	Hello         *Hello   `json:"hello,omitempty"`
	Request       *Request `json:"request,omitempty"`
	Data          []byte   `json:"data,omitempty"`
	Status        int      `json:"status,omitempty"`
	Error         string   `json:"error,omitempty"`
	Cols          uint16   `json:"cols,omitempty"`
	Rows          uint16   `json:"rows,omitempty"`
	Signal        int      `json:"signal,omitempty"`
	// Owned marks a "detached" frame whose authorized setup continues.
	Owned bool `json:"owned,omitempty"`
	// State on an "exit" frame is the durable receipt state when the
	// outcome is not known: "uncertain" or "command-uncertain"; or
	// "interrupted" for a box start or stop that did not finish.
	State string `json:"state,omitempty"`

	Offset     uint64      `json:"offset,omitempty"`
	ExecTarget *ExecTarget `json:"exec_target,omitempty"`
	ExecID     string      `json:"exec_id,omitempty"`
	ExecToken  string      `json:"exec_token,omitempty"`
	PTY        bool        `json:"pty,omitempty"`
	// TriggerRefusal is used on the private client route for a known refusal.
	TriggerRefusal TriggerRefusal `json:"trigger_refusal,omitempty"`
}

type Wire struct {
	r  io.Reader
	w  io.Writer
	mu sync.Mutex
}

func NewWire(r io.Reader, w io.Writer) *Wire { return &Wire{r: r, w: w} }

func (w *Wire) Read() (Frame, error) {
	var f Frame
	var header [4]byte
	if _, err := io.ReadFull(w.r, header[:]); err != nil {
		return f, err
	}
	n := binary.BigEndian.Uint32(header[:])
	if n == 0 || n > MaxFrame {
		return f, errors.New("invalid controller frame size")
	}
	raw := make([]byte, n)
	if _, err := io.ReadFull(w.r, raw); err != nil {
		return f, err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&f); err != nil {
		return f, errors.New("invalid controller frame")
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return f, errors.New("trailing controller frame data")
	}
	return f, nil
}

func (w *Wire) Write(f Frame) error {
	raw, err := json.Marshal(f)
	if err != nil {
		return err
	}
	if len(raw) > MaxFrame {
		return errors.New("controller frame exceeds limit")
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	var header [4]byte
	binary.BigEndian.PutUint32(header[:], uint32(len(raw)))
	if err := writeAll(w.w, header[:]); err != nil {
		return err
	}
	return writeAll(w.w, raw)
}

func writeAll(w io.Writer, b []byte) error {
	for len(b) > 0 {
		n, err := w.Write(b)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		b = b[n:]
	}
	return nil
}

func MatchHello(local, remote Hello) error {
	if local.Protocol != ProtocolVersion || remote.Protocol != ProtocolVersion {
		return fmt.Errorf("controller protocol mismatch (client %d, controller %d)", local.Protocol, remote.Protocol)
	}
	if local.Space == "" || local.Space != remote.Space {
		return errors.New("controller space identity mismatch")
	}
	if local.Bundle == "" || local.Bundle != remote.Bundle {
		return fmt.Errorf("controller bundle mismatch (client %s, controller %s); use the selected host yoloctl build to update the controller", local.Bundle, remote.Bundle)
	}
	if local.Generation != "" && local.Generation != remote.Generation {
		return errors.New("controller generation changed; reconnect before retrying")
	}
	return nil
}

type Principal struct {
	Box         string `json:"box,omitempty"`
	Incarnation string `json:"incarnation,omitempty"`
}

func (p Principal) Admin() bool { return p.Box == "" }

// Operation is registered by the shared CLI/service layer. No prefix wildcard
// gives future commands authority automatically.
type Operation struct {
	BoxAllowed bool
	Mutates    bool
	// EffectGated requires a durable private checkpoint before any effects.
	// Unconverted operations retain conservative interrupted-outcome handling.
	EffectGated bool
	// OwnedSetup lets an effect-gated setup outlive its client: once effects
	// are authorized, a vanishing client detaches instead of canceling it.
	OwnedSetup bool
	// Footprint is the method's policy for the resource kinds a worker may
	// declare it writes. Zero accepts any kind; a global scope always fits.
	Footprint Footprint
	// Beside is box.stop's admission: a stop happens beside other operations.
	// It is admitted while the controller drains and its gate never waits for
	// running executions; it cancels and refuses nothing. Unresolved holds
	// and receipt-storage failures still apply.
	Beside bool
}

// Footprint is a set of resource kinds.
type Footprint uint8

const (
	FootprintBox Footprint = 1 << iota
	FootprintAccount
	FootprintChat
	FootprintImages
	FootprintPorts
	FootprintAudit
	// FootprintGlobal is a whole-space native settings transaction; it grants
	// no narrower resource write kinds. BeginEffects records its global scope.
	FootprintGlobal
)

var footprintKinds = map[string]Footprint{
	ResourceBox: FootprintBox, ResourceAccount: FootprintAccount, ResourceChat: FootprintChat,
	ResourceImages: FootprintImages, ResourcePorts: FootprintPorts, ResourceAudit: FootprintAudit,
}

// allows checks declared writes against the method policy. A worker cannot
// widen what a method may change by declaring an unrelated resource kind.
func (f Footprint) allows(writes []Resource) error {
	if f == 0 {
		return nil
	}
	for _, w := range writes {
		if footprintKinds[w.Kind]&f == 0 {
			return fmt.Errorf("operation cannot declare a write to %s", w.Kind)
		}
	}
	return nil
}

// operatorScope is what a box operator may ask: an operation open to box
// operators, on this space only, never every space.
func operatorScope(op Operation, req Request, space string) error {
	if !op.BoxAllowed {
		return errors.New("box operator is not authorized for this operation")
	}
	for _, flag := range []string{"space", "from-space"} {
		for _, value := range req.Flags[flag] {
			if value != "" && value != space {
				return errors.New("box operator cannot access another space")
			}
		}
	}
	if values := req.Flags["all-spaces"]; len(values) > 0 && values[len(values)-1] != "false" {
		return errors.New("box operator cannot access all spaces")
	}
	return nil
}

func Authorize(p Principal, req Request, space string, operations map[string]Operation) error {
	if err := req.Validate(); err != nil {
		return err
	}
	if req.Space != space {
		return errors.New("request targets a different space")
	}
	op, ok := operations[req.Method]
	if !ok {
		return fmt.Errorf("unsupported controller operation %q", req.Method)
	}
	if op.EffectGated && !op.Mutates {
		return errors.New("invalid controller effect-gate registration")
	}
	if !p.Admin() {
		if p.Incarnation == "" {
			return errors.New("box operator is not authorized for this operation")
		}
		return operatorScope(op, req, space)
	}
	// A presented Run is admitted as a box operator's would be, whoever
	// sends it: the operation open to operators, this space only. A Confirm
	// keeps the host's own authority; its line, disk, box and losses are
	// checked by the worker.
	if req.Present != nil && req.Present.Class == PresentRun {
		if err := operatorScope(op, req, space); err != nil {
			return fmt.Errorf("a chip runs only what a box operator of space %s could run (%w); nothing was run", space, err)
		}
	}
	return nil
}

func (r Request) Validate() error {
	if r.ExecMirror && r.Method != "box.exec" {
		return errors.New("exec mirroring requires box exec")
	}
	if r.View && !ManagedSessionMethod(r.Method) {
		return errors.New("session view requires a managed attach operation")
	}
	if len(r.ID) < 16 || len(r.ID) > 80 {
		return errors.New("invalid controller request ID")
	}
	for _, ch := range r.ID {
		switch {
		case ch >= 'a' && ch <= 'z', ch >= 'A' && ch <= 'Z', ch >= '0' && ch <= '9', ch == '-':
		default:
			return errors.New("invalid controller request ID")
		}
	}
	if len(r.Method) > 128 || len(r.Args) > 1024 || len(r.Flags) > 128 ||
		len(r.Payload) > 2*MaxDocument || len(r.Term) > 128 || r.Dash < -1 || r.Dash > len(r.Args) {
		return errors.New("controller request exceeds limits")
	}
	if _, err := LogVerbosity(r.Log); err != nil {
		return err
	}
	if err := r.Present.validate(); err != nil {
		return err
	}
	if len(r.Cwd) > 4096 || !utf8.ValidString(r.Cwd) || bytes.ContainsRune([]byte(r.Cwd), 0) ||
		!utf8.ValidString(r.Term) || bytes.ContainsRune([]byte(r.Term), 0) {
		return errors.New("invalid controller working directory or terminal")
	}
	if r.Session != nil && (r.Session.RingBytes < 0 || r.Session.RingBytes > 64<<20 || len(r.Session.TitleTemplate) > 4096) {
		return errors.New("session tuning exceeds limits (replay buffer maximum: 64 MiB)")
	}
	if r.Session != nil {
		if !r.Session.Terminal.Valid() {
			return errors.New("invalid session terminal identity")
		}
		for agent, icon := range r.Session.AgentIcons {
			if len(r.Session.AgentIcons) > 256 || len(agent) > 128 || len(icon) > 64 {
				return errors.New("session agent icons exceed limits")
			}
		}
	}
	for _, arg := range r.Args {
		if len(arg) > 65536 || !utf8.ValidString(arg) || bytes.ContainsRune([]byte(arg), 0) {
			return errors.New("invalid controller argument")
		}
	}
	for name, values := range r.Flags {
		if len(name) > 128 || len(values) > 1024 {
			return errors.New("controller flags exceed limits")
		}
		for _, value := range values {
			if len(value) > 65536 || !utf8.ValidString(value) || bytes.ContainsRune([]byte(value), 0) {
				return errors.New("invalid controller flag")
			}
		}
	}
	return nil
}
