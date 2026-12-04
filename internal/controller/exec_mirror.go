package controller

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net"
	"sync"
)

// The secondary connection never owns command I/O. Its queue is best effort
// and its writer may finish after Call returns, until the caller process exits.
type execMirror struct {
	mu     sync.Mutex
	ctx    context.Context
	cancel context.CancelFunc
	queue  chan Frame
	input  chan Frame
	active bool
	offset uint64
	size   Size
}

func startExecMirror(parent context.Context, dial func(context.Context) (io.ReadWriteCloser, error), hello Hello, req Request, id, secret string, input func([]byte) bool, unavailable func()) *execMirror {
	ctx, cancel := context.WithCancel(context.WithoutCancel(parent))
	m := &execMirror{ctx: ctx, cancel: cancel, queue: make(chan Frame, execQueue), input: make(chan Frame, execQueue), active: len(req.Flags["share"]) == 1 && req.Flags["share"][0] == "true", size: Size{req.Cols, req.Rows}}
	go func() {
		m.run(dial, hello, Request{ID: rand.Text(), Method: execMirrorMethod, Space: req.Space, Args: []string{id, secret, req.ID}, Dash: -1})
		// If setup failed before the secondary registered, the controller
		// cannot discover that from the secondary connection's lifetime.
		unavailable()
	}()
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case f := <-m.input:
				status := 0
				if !input(f.Data) {
					status = 1
				}
				m.enqueue(Frame{Type: "exec-input-result", Offset: f.Offset, Status: status})
			}
		}
	}()
	return m
}

func (m *execMirror) run(dial func(context.Context) (io.ReadWriteCloser, error), hello Hello, req Request) {
	defer m.cancel()
	conn, err := dial(m.ctx)
	if err != nil {
		return
	}
	defer func() { _ = conn.Close() }()
	stop := context.AfterFunc(m.ctx, func() { _ = conn.Close() })
	defer stop()
	wire := NewWire(conn, conn)
	if wire.Write(Frame{Type: "hello", Hello: &hello}) != nil {
		return
	}
	f, err := wire.Read()
	if err != nil || f.Type != "hello" || f.Hello == nil || MatchHello(hello, *f.Hello) != nil {
		return
	}
	if wire.Write(Frame{Type: "request", Request: &req}) != nil {
		return
	}
	go func() {
		defer m.cancel()
		for {
			f, err := wire.Read()
			if err != nil {
				return
			}
			switch f.Type {
			case "exec-enable":
				m.mu.Lock()
				m.active = true
				m.enqueue(Frame{Type: "exec-boundary", Offset: f.Offset, Cols: m.size.Cols, Rows: m.size.Rows})
				m.mu.Unlock()
			case "exec-disable":
				m.mu.Lock()
				m.active = false
				m.mu.Unlock()
			case "exec-input":
				select {
				case m.input <- f:
				default:
					m.enqueue(Frame{Type: "exec-input-result", Offset: f.Offset, Status: 1})
				}
			default:
				return
			}
		}
	}()
	for {
		select {
		case <-m.ctx.Done():
			return
		case f := <-m.queue:
			if wire.Write(f) != nil || f.Type == "exec-final" {
				return
			}
		}
	}
}

func (m *execMirror) enqueue(f Frame) {
	select {
	case m.queue <- f:
	default:
		m.cancel() // prefix remains readable, completion is incomplete
	}
}

func (m *execMirror) capture(f Frame) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if f.Type == "exec-size" {
		m.size = Size{f.Cols, f.Rows}
	}
	if !m.active || m.ctx.Err() != nil {
		return
	}
	m.offset++
	f.Offset = m.offset
	m.enqueue(f)
}

func (m *execMirror) finish() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.enqueue(Frame{Type: "exec-final", Offset: m.offset})
}

func (s *Server) serveExecControl(ctx context.Context, conn net.Conn, wire *Wire, p Principal, req Request) {
	refusal := func(err error) { _ = wire.Write(Frame{Type: "exit", Status: 2, Error: err.Error()}) }
	if _, ok := s.Operations["box.exec"]; !ok || req.Present != nil || (!p.Admin() && operatorScope(s.Operations["box.exec"], req, s.Hello.Space) != nil) {
		refusal(errors.New("exec viewing is unavailable for this request"))
		return
	}
	if req.Method == execMirrorMethod {
		if len(req.Args) != 3 || len(req.Flags) != 0 {
			refusal(errors.New("invalid exec mirror request"))
			return
		}
		e := s.execs.get(req.Args[0])
		if e == nil {
			refusal(errors.New("original exec connection is unavailable"))
			return
		}
		e.mu.Lock()
		allowed := e.token == req.Args[1] && e.requestID == req.Args[2] && e.owner == p && !e.attached && !e.ended && e.ctx.Err() == nil
		if allowed {
			e.attached = true
		}
		e.mu.Unlock()
		if !allowed {
			refusal(errors.New("original exec connection is unavailable"))
			return
		}
		stop := context.AfterFunc(e.ctx, func() {
			e.mu.Lock()
			finished := e.finished && e.status.State == ""
			e.mu.Unlock()
			if !finished {
				_ = conn.Close()
			}
		})
		defer stop()
		e.mirror(ctx, conn, wire, s.ExecSpoolDir)
		return
	}

	want := 1
	if req.Method == ExecAttachMethod {
		want = 2
	}
	if len(req.Args) != want || s.ExecTarget == nil {
		refusal(errors.New("exec inventory unavailable"))
		return
	}
	interactive := false
	for k, vals := range req.Flags {
		if req.Method != ExecAttachMethod || k != "interactive" || len(vals) != 1 || (vals[0] != "false" && vals[0] != "true") {
			refusal(errors.New("invalid exec attachment options"))
			return
		}
		interactive = vals[0] == "true"
	}
	var e *execRun
	if req.Method == ExecAttachMethod {
		e = s.execs.get(req.Args[1])
		if e == nil || e.box != req.Args[0] {
			refusal(errors.New("exec is no longer running on this box; check yoloctl box session"))
			return
		}
	}
	// Read even on a passive connection so a caller deadline or Ctrl+C
	// cancels target validation and lock waits before admission.
	viewCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(viewCtx, func() { _ = conn.Close() })
	defer stop()
	var v *execReader
	admitted := make(chan struct{})
	go func() {
		defer cancel()
		for {
			f, err := wire.Read()
			if err != nil || !interactive {
				return
			}
			select {
			case <-admitted:
			default:
				return
			}
			if f.Type == "eof" {
				continue
			}
			if f.Type != "stdin" || len(f.Data) > 32768 || !e.input(v, f.Data) {
				return
			}
		}
	}()
	if s.VerifyStorage != nil {
		if err := s.VerifyStorage(viewCtx); err != nil {
			refusal(err)
			return
		}
	}
	// The production resolver holds the native setup lock through the
	// target check and subscription. It releases it before streaming.
	var inventory []ExecInfo
	err := s.ExecTarget(viewCtx, p, req.Space, req.Args[0], func(target ExecTarget) error {
		if err := viewCtx.Err(); err != nil {
			return err
		}
		if e == nil {
			inventory = s.execs.list(req.Args[0], target)
			return nil
		}
		var err error
		v, err = e.subscribe(req.Args[0], target, interactive)
		return err
	})
	if err != nil {
		refusal(err)
		return
	}
	if e == nil {
		raw, err := json.Marshal(inventory)
		if err != nil {
			refusal(err)
			return
		}
		if wire.Write(Frame{Type: "stdout", Data: raw}) == nil {
			_ = wire.Write(Frame{Type: "exit"})
		}
		return
	}
	close(admitted)
	e.view(viewCtx, wire, v)
}
