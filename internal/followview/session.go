package followview

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"sync"

	"github.com/leogr/yoloctl/internal/vm"
)

// ForView gives one Follow pane ownership of its guest reader.
// List, probe and picture operations always use a finite command.
func (r VMReader) ForView() VMReader {
	r.session = &viewSession{}
	return r
}

type viewSession struct {
	mu      sync.Mutex
	closed  bool
	stream  vm.ReadStream
	process *viewProcess
}

func (r VMReader) Close() {
	if r.session == nil {
		return
	}
	r.session.mu.Lock()
	defer r.session.mu.Unlock()
	r.session.closed = true
	r.session.drop(context.Background())
}

func (s *viewSession) drop(ctx context.Context) {
	if s.process != nil {
		s.process.stop(ctx)
		s.process = nil
	}
}

type viewProcess struct {
	cmd        *exec.Cmd
	input      io.WriteCloser
	output     io.ReadCloser
	stderr     io.ReadCloser
	lines      *bufio.Reader
	diagnostic *boundedBuffer
	drained    chan struct{}
}

func startViewProcess(command Command, ctx context.Context) (*viewProcess, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cmd := command(context.WithoutCancel(ctx), GuestReaderArgs(true)...)
	ownReaderGroup(cmd)
	input, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		_ = input.Close()
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = input.Close()
		_ = output.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err // Start closes its pipes on error.
	}
	p := &viewProcess{
		cmd: cmd, input: input, output: output, stderr: stderr,
		lines: bufio.NewReader(output), diagnostic: &boundedBuffer{limit: 4096},
		drained: make(chan struct{}),
	}
	go func() {
		defer close(p.drained)
		_, _ = io.Copy(p.diagnostic, stderr)
	}()
	return p, nil
}

func (p *viewProcess) stop(ctx context.Context) {
	_ = p.cmd.Cancel()
	_ = p.input.Close()
	_ = p.output.Close()
	// Wait closes StderrPipe. Let the copier collect the VM diagnostic
	// first, including the bytes queued just before a failed helper exited.
	// A descendant holding the pipe follows the finite reader's drain policy.
	drain, cancel := context.WithTimeout(ctx, vmReaderDrainFailSafe)
	defer cancel()
	select {
	case <-p.drained:
	case <-drain.Done():
		_ = p.stderr.Close()
		<-p.drained
	}
	_ = p.cmd.Wait()
}

// Interrupt both directions even if a descendant holds a pipe. Join the
// cancellation callback before another read can use this connection.
func (p *viewProcess) exchange(ctx context.Context, input []byte, number uint64) (guestResponse, error) {
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(done)
		_ = p.input.Close()
		_ = p.output.Close()
	})
	result, err := p.roundTrip(input, number)
	if !stop() {
		<-done
	}
	if ctx.Err() != nil {
		return guestResponse{}, ctx.Err()
	}
	return result, err
}

func (p *viewProcess) roundTrip(input []byte, number uint64) (guestResponse, error) {
	if _, err := p.input.Write(append(input, '\n')); err != nil {
		return guestResponse{}, err
	}
	var line []byte
	for {
		part, err := p.lines.ReadSlice('\n')
		if len(line)+len(part) > replyLimit+1 {
			return guestResponse{}, errors.New("VM file reader response too large")
		}
		line = append(line, part...)
		if err == bufio.ErrBufferFull {
			continue
		}
		if err != nil {
			return guestResponse{}, fmt.Errorf("VM file reader: %w", err)
		}
		break
	}
	result, err := decodeResponse(line[:len(line)-1])
	if err == nil && result.Number != number {
		return guestResponse{}, errors.New("unexpected VM file reader response number")
	}
	return result, err
}
