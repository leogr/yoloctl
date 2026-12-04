package openshell

import (
	"bytes"
	"encoding/hex"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// The Rust test executable is built for the host by the helper gate. The
// packet socket carries the production Go encoding and descriptor handling.
// This test exercises the exchange only. The disposable VM covers peer and
// namespace verification, the installed release and the complete client.
func TestRustActivationPackets(t *testing.T) {
	peer := os.Getenv("YOLOCTL_RUST_ACTIVATION_TEST")
	if peer == "" {
		t.Skip("requires the static Rust activation_peer test executable")
	}
	for _, name := range []string{"complete", "wrong-proof", "wrong-mac", "truncated", "cancel-before-ack"} {
		t.Run(name, func(t *testing.T) {
			client, server := activationTestPair(t)
			// Use the original exchange allowance for both peers.
			if err := client.SetDeadline(time.Now().Add(runtimeFailSafe)); err != nil {
				t.Fatal(err)
			}
			fd, err := server.File()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = fd.Close() }()
			fixture, err := os.CreateTemp(t.TempDir(), "offered-descriptor")
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = fixture.Close() }()
			cmd := exec.CommandContext(t.Context(), peer, "--ignored", "--exact", "go_peer")
			cmd.Env = append(os.Environ(), "YOLOCTL_ACTIVATION_TEST_CASE="+name)
			cmd.ExtraFiles = []*os.File{fd, fixture}
			var log bytes.Buffer
			cmd.Stdout, cmd.Stderr = &log, &log
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if cmd.ProcessState == nil {
					_ = cmd.Process.Kill()
					_ = cmd.Wait()
				}
			})
			_ = server.Close()
			_ = fd.Close()
			var key activationKey
			for i := range key {
				key[i] = 0x42
			}
			expect := activationMessage{Kind: "hello", Schema: BootstrapSchema, RecordSHA256: strings.Repeat("a", 64), ClientNonce: strings.Repeat("b", 64)}
			if err := sendActivationPacket(client, key.authenticate(expect), nil); err != nil {
				t.Fatal(err)
			}
			var offer activationEnvelope
			fds, err := activationPacket(client, &offer, 1)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = fds[0].Close() }()
			var sent, received unix.Stat_t
			if err := unix.Fstat(int(fixture.Fd()), &sent); err != nil {
				t.Fatal(err)
			}
			if err := unix.Fstat(int(fds[0].Fd()), &received); err != nil {
				t.Fatal(err)
			}
			if sent.Dev != received.Dev || sent.Ino != received.Ino {
				t.Fatal("wrong offered descriptor")
			}
			fl, err := unix.FcntlInt(fds[0].Fd(), unix.F_GETFD, 0)
			if err != nil || fl&unix.FD_CLOEXEC == 0 {
				t.Fatal("Go received an inheritable descriptor", err)
			}
			expect.Kind = "offer"
			expect.Namespace = namespaceIdentity{uint64(sent.Dev), sent.Ino}
			expect.ServerNonce = strings.Repeat("c", 64)
			if err := key.verify(offer, expect); err != nil {
				t.Fatal(err)
			}
			expect.Kind = "authorize"
			expect.ProofSHA256 = sha256Hex([]byte("{ \"mode\": \"confined\" }\n"))
			if name == "wrong-proof" {
				expect.ProofSHA256 = sha256Hex([]byte("{\"mode\":\"confined\"}"))
			}
			auth := key.authenticate(expect)
			if name == "wrong-mac" {
				auth.MAC = hex.EncodeToString(make([]byte, 32))
			}
			if name == "truncated" {
				_, _, err = client.WriteMsgUnix([]byte("{"), nil, nil)
			} else {
				err = sendActivationPacket(client, auth, nil)
			}
			if err != nil {
				t.Fatal(err)
			}
			var ack activationEnvelope
			_, err = activationPacket(client, &ack, 0)
			if name == "complete" {
				if err != nil {
					t.Fatal(err)
				}
				expect.Kind = "activated"
				if err := key.verify(ack, expect); err != nil {
					t.Fatal(err)
				}
			} else if err == nil {
				t.Fatal("unexpected positive acknowledgement")
			}
			if err := cmd.Wait(); err != nil {
				t.Fatalf("Rust peer: %v\n%s", err, log.Bytes())
			}
		})
	}
}
