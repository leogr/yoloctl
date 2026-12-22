package controller

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"slices"
	"sync"
	"time"
)

const (
	ExecAttachMethod = "box.exec-attach"
	ExecListMethod   = "box.exec-list"
	execMirrorMethod = "box.exec-mirror"
	execQueue        = 32 // disconnect a lagging consumer instead of stalling exec
)

// ExecTarget ties discovery and attachment to one actual container run.
type ExecTarget struct {
	Declaration, Container, Started string
	PID                             int
}

func (t ExecTarget) valid() bool {
	return t.Container != "" && t.Started != "" && t.PID > 1
}

type ExecInfo struct {
	ID      string    `json:"id"`
	Started time.Time `json:"started"`
	PTY     bool      `json:"pty"`
	Replay  bool      `json:"replay"`
}

type execRegistry struct {
	mu   sync.Mutex
	runs map[string]*execRun
}

type execRun struct {
	owner                 Principal
	space                 string
	box, token, requestID string
	target                ExecTarget
	ctx                   context.Context
	info                  ExecInfo
	size                  Size
	shared                bool
	mu                    sync.Mutex
	attached              bool // the producer connection is single-use
	active                bool // mirroring requested
	boundary              uint64
	marker                uint64
	failed                bool
	ended                 bool
	finished              bool
	status                Frame
	final                 bool
	producerClosed        bool
	offset                uint64
	endOffset             uint64
	changed               chan struct{}
	control               chan Frame
	readers               map[*execReader]struct{}
	spool                 *os.File
	length                int64
	inputID               uint64
	inputPending          map[uint64]*execReader
}

type execReader struct {
	live        chan Frame
	ready       bool
	boundary    uint64
	gap         bool
	size        Size
	inputID     uint64
	inputResult *Frame
	inputClosed bool
}

func (r *execRegistry) prepare(ctx context.Context, req Request, p Principal) *execRun {
	if len(req.Args) < 2 {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.runs == nil {
		r.runs = make(map[string]*execRun)
	}
	shared := slices.Equal(req.Flags["share"], []string{"true"})
	// Request IDs are client supplied and may be reused after a receipt
	// settles. A public view ID names one admission even in that case.
	e := &execRun{owner: p, space: req.Space, box: req.Args[0], token: rand.Text(), requestID: req.ID, ctx: ctx,
		info: ExecInfo{ID: req.ID + "-" + rand.Text()}, shared: shared, active: shared,
		changed: make(chan struct{}), control: make(chan Frame, execQueue), readers: make(map[*execReader]struct{})}
	r.runs[e.info.ID] = e
	return e
}

func (r *execRegistry) get(id string) *execRun {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.runs[id]
}

func (r *execRegistry) list(box string, target ExecTarget) []ExecInfo {
	infos := []ExecInfo{}
	if !target.valid() {
		return infos
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range r.runs {
		e.mu.Lock()
		if e.discoverable() && e.box == box && e.target == target {
			info := e.info
			info.Replay = e.shared && !e.failed && !e.producerClosed
			infos = append(infos, info)
		}
		e.mu.Unlock()
	}
	slices.SortFunc(infos, func(a, b ExecInfo) int {
		if order := a.Started.Compare(b.Started); order != 0 {
			return order
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return infos
}

func (e *execRun) discoverable() bool {
	return !e.info.Started.IsZero() && !e.ended && e.ctx.Err() == nil
}

func (e *execRun) notify() {
	close(e.changed)
	e.changed = make(chan struct{})
}

func (e *execRun) start(target ExecTarget, pty bool, size Size) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.ended || !e.info.Started.IsZero() || !target.valid() {
		return
	}
	e.target, e.size = target, size
	e.info.Started, e.info.PTY = time.Now().UTC(), pty
	e.notify()
}

func (r *execRegistry) remove(e *execRun) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e.mu.Lock()
	defer e.mu.Unlock()
	if r.runs[e.info.ID] == e {
		delete(r.runs, e.info.ID)
	}
	if !e.ended {
		e.ended = true
		e.notify()
	}
}

func (e *execRun) finish(f Frame) {
	e.mu.Lock()
	if e.finished {
		e.mu.Unlock()
		return
	}
	e.status, e.finished = f, true
	if !e.attached {
		e.producerClosed = true
	}
	spool := e.takeSpool()
	e.notify()
	e.mu.Unlock()
	// Closing an unlinked file can free disk space. The initiating result
	// never waits for the storage operation.
	if spool != nil {
		go func() { _ = spool.Close() }()
	}
}

// The caller owns the returned descriptor. It is eligible only after all
// writers and admitted readers have left. The registry lock never spans I/O.
func (e *execRun) takeSpool() *os.File {
	if e.producerClosed && e.finished && len(e.readers) == 0 {
		f := e.spool
		e.spool = nil
		return f
	}
	return nil
}

func execGone(space, box string) error {
	return fmt.Errorf("exec is no longer running on this box; check yoloctl box session %s --space %s", box, space)
}

func (e *execRun) subscribe(box string, target ExecTarget, interactive bool) (*execReader, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.discoverable() || box != e.box || target != e.target {
		return nil, execGone(e.space, box)
	}
	if interactive && !e.info.PTY {
		return nil, errors.New("--interactive requires an exec that already has a PTY")
	}
	if e.producerClosed || e.failed {
		return nil, errors.New("exec output mirror is unavailable")
	}
	v := &execReader{size: e.size, ready: e.shared}
	if !e.shared {
		v.live = make(chan Frame, execQueue)
		// Even while already mirroring, acknowledge each new subscriber at
		// an ordered point rather than admitting it into queued old output.
		e.active = true
		e.boundary++
		v.boundary = e.boundary
		if !e.sendControl(Frame{Type: "exec-enable", Offset: e.boundary}) {
			return nil, errors.New("exec output mirror is unavailable")
		}
	}
	e.readers[v] = struct{}{}
	return v, nil
}

func (e *execRun) sendControl(f Frame) bool {
	select {
	case e.control <- f:
		return true
	default:
		e.failed = true
		e.notify()
		return false
	}
}

func (e *execRun) detach(v *execReader) {
	e.mu.Lock()
	delete(e.readers, v)
	delete(e.inputPending, v.inputID)
	if len(e.readers) == 0 && !e.shared && e.active && !e.ended && !e.producerClosed {
		e.active = false
		e.sendControl(Frame{Type: "exec-disable"})
	}
	spool := e.takeSpool()
	e.mu.Unlock()
	if spool != nil {
		_ = spool.Close()
	}
}

func (e *execRun) input(v *execReader, data []byte) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, ok := e.readers[v]; !ok || !v.ready || v.gap || v.inputID != 0 || v.inputClosed {
		return false
	}
	if !e.discoverable() || e.failed || e.producerClosed || len(e.inputPending) >= execQueue {
		e.rejectInput(v, "exec input unavailable")
		return true
	}
	e.inputID++
	id := e.inputID
	select {
	case e.control <- Frame{Type: "exec-input", Offset: id, Data: data}:
		if e.inputPending == nil {
			e.inputPending = make(map[uint64]*execReader)
		}
		v.inputID = id
		e.inputPending[id] = v
	default:
		e.rejectInput(v, "exec input backpressured")
	}
	return true
}

func (e *execRun) rejectInput(v *execReader, message string) {
	v.inputClosed = true
	v.inputResult = &Frame{Type: "exec-input-result", Status: 1, Error: message}
	e.notify()
}

func (e *execRun) settleInput(f Frame) {
	e.mu.Lock()
	defer e.mu.Unlock()
	v := e.inputPending[f.Offset]
	if v == nil {
		return
	} // The viewer already detached.
	delete(e.inputPending, f.Offset)
	v.inputID = 0
	if f.Status != 0 {
		e.rejectInput(v, "exec input was refused; the initiating input may have closed")
		return
	}
	v.inputResult = &Frame{Type: "exec-input-result"}
	e.notify()
}

func openExecSpool(dir string) (*os.File, error) {
	f, err := os.CreateTemp(dir, "yoloctl-exec-")
	if err != nil {
		return nil, err
	}
	if err := os.Remove(f.Name()); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

func (e *execRun) mirrorUnavailable() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.attached {
		e.failed = true
		e.producerClosed = true
		e.notify()
	}
}

func (e *execRun) closeProducer() {
	e.mu.Lock()
	e.producerClosed = true
	spool := e.takeSpool()
	e.notify()
	e.mu.Unlock()
	if spool != nil {
		_ = spool.Close()
	}
}

// append is the only writer to the spool. Publish its byte boundary after
// the whole frame is on disk; readers use independent ReadAt cursors.
func (e *execRun) append(f Frame) error {
	e.mu.Lock()
	if e.failed || e.final || f.Offset != e.offset+1 {
		e.mu.Unlock()
		return errors.New("exec mirror lost its ordered output prefix")
	}
	spool := e.spool
	e.mu.Unlock()
	var length int64
	if spool != nil {
		if err := NewWire(nil, spool).Write(f); err != nil {
			return err
		}
		var err error
		length, err = spool.Seek(0, io.SeekCurrent)
		if err != nil {
			return err
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.offset = f.Offset
	if f.Type == "exec-size" {
		e.size = Size{f.Cols, f.Rows}
	}
	e.length = length
	if !e.shared {
		for v := range e.readers {
			if !v.ready || v.gap {
				continue
			}
			select {
			case v.live <- f:
			default:
				v.gap = true
			}
		}
	}
	e.notify()
	return nil
}

func (e *execRun) mirror(ctx context.Context, conn net.Conn, wire *Wire, spoolDir string) {
	defer e.closeProducer()
	if e.shared {
		f, err := openExecSpool(spoolDir)
		if err != nil {
			_ = wire.Write(Frame{Type: "exit", Status: 2, Error: "exec history spool unavailable"})
			return
		}
		e.mu.Lock()
		e.spool = f
		e.mu.Unlock()
	}
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case f := <-e.control:
				if wire.Write(f) != nil {
					_ = conn.Close()
					return
				}
			}
		}
	}()
	for {
		f, err := wire.Read()
		if err != nil {
			return
		}
		switch f.Type {
		case "exec-boundary":
			e.mu.Lock()
			if f.Offset > e.marker && f.Offset <= e.boundary {
				e.marker = f.Offset
				if e.active {
					for v := range e.readers {
						if !v.ready && v.boundary <= e.marker {
							v.ready, v.size = true, Size{f.Cols, f.Rows}
						}
					}
				}
				e.notify()
			}
			e.mu.Unlock()
		case "exec-input-result":
			e.settleInput(f)
		case "exec-out", "exec-err", "exec-size":
			if len(f.Data) > 32768 || (f.Type == "exec-size" && len(f.Data) != 0) {
				return
			}
			frame := Frame{Type: f.Type, Data: f.Data, Offset: f.Offset, Cols: f.Cols, Rows: f.Rows}
			if e.append(frame) != nil {
				return
			}
		case "exec-final":
			e.mu.Lock()
			e.endOffset, e.final = f.Offset, true
			e.notify()
			e.mu.Unlock()
			return
		default:
			return
		}
	}
}

func (e *execRun) view(ctx context.Context, wire *Wire, v *execReader) {
	defer e.detach(v)
	var cursor int64
	announced := false
	for {
		e.mu.Lock()
		ready, gap, size, pty := v.ready, v.gap, v.size, e.info.PTY
		spool, length := e.spool, e.length
		finished, status, changed := e.finished, e.status, e.changed
		inputResult := v.inputResult
		v.inputResult = nil
		lost := e.producerClosed || e.failed
		complete := e.final && e.endOffset == e.offset && !e.failed && status.State == ""
		e.mu.Unlock()
		if ready && !announced {
			mode := "live from attachment"
			if e.shared {
				mode = "shared exec history"
			}
			f := Frame{Type: "exec-ready", Error: mode, Cols: size.Cols, Rows: size.Rows, PTY: pty}
			if wire.Write(f) != nil {
				return
			}
			announced = true
		}
		if inputResult != nil && wire.Write(*inputResult) != nil {
			return
		}
		if gap {
			_ = wire.Write(Frame{Type: "exit", Status: 2, Error: "exec viewer fell behind live output"})
			return
		}
		if cursor < length {
			section := io.NewSectionReader(spool, cursor, length-cursor)
			reader := NewWire(section, nil)
			for {
				f, err := reader.Read()
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					_ = wire.Write(Frame{Type: "exit", Status: 2, Error: "exec history could not be read"})
					return
				}
				if wire.Write(f) != nil {
					return
				}
			}
			cursor = length
			continue
		}
		// Readiness may change after the snapshot above. Leave newly
		// buffered live output queued until the viewer receives exec-ready.
		if announced {
			select {
			case f := <-v.live:
				if wire.Write(f) != nil {
					return
				}
				continue
			default:
			}
		}
		if lost && (!complete || finished) {
			if !complete || !finished {
				status = Frame{Type: "exit", Status: 2, Error: "exec mirror ended with an incomplete output tail"}
			}
			_ = wire.Write(status)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-changed:
		}
	}
}
