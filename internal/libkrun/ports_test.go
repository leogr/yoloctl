//go:build libkrun && (linux || darwin)

package libkrun

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/vmwire"
)

// Exercise the private host-to-engine socket. The first bytes are JSON,
// and the guest can send a TCP reply after the host closes its write side.
func TestDirectForward(t *testing.T) {
	for _, protocol := range []string{"tcp", "udp"} {
		t.Run(protocol, func(t *testing.T) {
			dir := privateDir(t)
			p := vmwire.Port{Protocol: protocol, Number: 3456}
			ln, err := net.Listen("unix", filepath.Join(dir, "forward"))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = ln.Close() }()
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			deadline, _ := ctx.Deadline()
			done := make(chan error, 1)
			go func() { done <- guestReply(ln, deadline, p) }()
			c, err := dialPort(ctx, dir, p, portSetupTimeout)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = c.Close() }()
			if err = c.SetDeadline(deadline); err != nil {
				t.Fatal(err)
			}
			if protocol == "tcp" {
				if _, err = c.Write([]byte("request")); err != nil {
					t.Fatal(err)
				}
				if err = c.(*vmwire.TCPStream).CloseWrite(); err != nil {
					t.Fatal(err)
				}
			} else if _, err = c.Write([]byte{0, 1, 'Q'}); err != nil {
				t.Fatal(err)
			}
			got, err := io.ReadAll(c)
			if err != nil {
				t.Fatal(err)
			}
			want := []byte("reply")
			if protocol == "udp" {
				want = []byte{0, 1, 'A'}
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("reply %q", got)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		})
	}
}

func guestReply(ln net.Listener, deadline time.Time, p vmwire.Port) error {
	c, err := ln.Accept()
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()
	if err = c.SetDeadline(deadline); err != nil {
		return err
	}
	r := bufio.NewReader(c)
	raw, err := r.ReadBytes('\n')
	if err != nil {
		return err
	}
	var req vmwire.ForwardRequest
	if err = json.Unmarshal(raw, &req); err != nil {
		return err
	}
	if req.Port != p || req.TCPStream != (p.Protocol == "tcp") {
		return fmt.Errorf("unexpected request %+v", req)
	}
	if p.Protocol == "udp" {
		if _, err = c.Write([]byte{vmwire.ForwardOK}); err != nil {
			return err
		}
		var b [3]byte
		if _, err = io.ReadFull(r, b[:]); err != nil {
			return err
		}
		if b != [3]byte{0, 1, 'Q'} {
			return errors.New("bad datagram")
		}
		_, err = c.Write([]byte{0, 1, 'A'})
		return err
	}
	if _, err = c.Write([]byte{vmwire.ForwardStreamOK}); err != nil {
		return err
	}
	s := vmwire.NewTCPStream(c, r)
	data, err := io.ReadAll(s)
	if err != nil {
		return err
	}
	if string(data) != "request" {
		return fmt.Errorf("request %q", data)
	}
	if _, err = s.Write([]byte("reply")); err != nil {
		return err
	}
	return s.CloseWrite()
}
