package openshell

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Both sides use a temporary generation. The Rust listener performs its normal
// socket, credential, on-disk proof and cleanup checks with this fixture owner.
// Its namespace provider offers a regular test FD. Live namespace validation
// belongs to the disposable-space test.
func TestRustGenerationActivation(t *testing.T) {
	peer := os.Getenv("YOLOCTL_RUST_LIBRARY_TEST")
	if peer == "" {
		t.Skip("requires the Rust library test executable")
	}
	for _, testCase := range []string{"confined", "unconfined", "proof-generation", "proof-namespace", "proof-bytes", "cancel", "key-digest", "occupied-name", "replaced-name"} {
		t.Run(testCase, func(t *testing.T) {
			f := newMaterialFixture(t)
			f.record.Launch.UnconfinedNetwork = testCase == "unconfined"
			f.writeRecords(t)
			out := t.TempDir()
			cancelRead, cancelWrite, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = cancelRead.Close() }()
			defer func() { _ = cancelWrite.Close() }()
			fixture, err := os.CreateTemp(out, "offered")
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = fixture.Close() }()
			status, err := os.Open(f.path("status"))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = status.Close() }()
			socket := f.path("status/activation.sock")
			if testCase == "occupied-name" {
				if err := os.WriteFile(socket, []byte("successor"), 0600); err != nil {
					t.Fatal(err)
				}
			}

			if testCase == "key-digest" {
				if err := os.WriteFile(f.path("status/activation.key"), bytes.Repeat([]byte{2}, 32), 0600); err != nil {
					t.Fatal(err)
				}
			}

			var log bytes.Buffer
			ctx, cancel := context.WithTimeout(t.Context(), runtimeFailSafe)
			defer cancel()
			cmd := exec.CommandContext(ctx, peer, "--exact", "activation_server::tests::controller_generation", "--ignored")
			cmd.Dir = out
			cmd.Env = append(os.Environ(), "YOLOCTL_TEST_NATIVE="+f.root.Name())
			cmd.ExtraFiles = []*os.File{cancelRead, fixture}
			cmd.Stdout, cmd.Stderr = &log, &log
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			dialing, stopDial := context.WithCancel(ctx)
			done := make(chan struct{})
			var waitErr error
			go func() { waitErr = cmd.Wait(); close(done); stopDial() }()
			defer func() { cancel(); <-done }()
			if testCase != "occupied-name" && testCase != "key-digest" {
				conn, _, err := dialNativeActivation(dialing, int(status.Fd()), uint32(os.Geteuid()), uint32(os.Getegid()))
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = conn.Close() }()
				if err := conn.SetDeadline(time.Now().Add(runtimeFailSafe)); err != nil {
					t.Fatal(err)
				}
				runRustGenerationExchange(t, conn, f, fixture, cancelWrite, testCase)
			}
			<-done
			if waitErr != nil {
				t.Fatalf("Rust peer: %v\n%s", waitErr, log.Bytes())
			}
			answer, err := os.ReadFile(filepath.Join(out, "rust-result"))
			if err != nil {
				t.Fatal(err)
			}
			want := "refused"
			if testCase == "confined" || testCase == "unconfined" {
				want = testCase
			}
			if string(answer) != want {
				t.Fatalf("Rust returned %q, want %q", answer, want)
			}
			switch testCase {
			case "occupied-name", "replaced-name":
				raw, err := os.ReadFile(socket)
				if err != nil || string(raw) != "successor" {
					t.Fatal("pre-existing or replacement entry changed", err)
				}
			default:
				if _, err := os.Lstat(socket); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("owned socket remains", err)
				}
			}
		})
	}
}

func runRustGenerationExchange(t *testing.T, conn *net.UnixConn, f materialFixture, fixture, cancelWrite *os.File, testCase string) {
	t.Helper()
	var key activationKey
	copy(key[:], bytes.Repeat([]byte{1}, 32))
	msg, err := f.record.activationHello(strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	if err := sendActivationPacket(conn, key.authenticate(msg), nil); err != nil {
		t.Fatal(err)
	}
	var offer activationEnvelope
	fds, err := activationPacket(conn, &offer, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = fds[0].Close() }()
	sent, err := fixture.Stat()
	if err != nil {
		t.Fatal(err)
	}
	received, err := fds[0].Stat()
	if err != nil || !os.SameFile(sent, received) {
		t.Fatal("wrong offered file", err)
	}
	st, ok := received.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatal("missing descriptor identity")
	}
	msg.Kind = "offer"
	msg.Namespace = namespaceIdentity{Device: uint64(st.Dev), Inode: st.Ino}
	msg.ServerNonce = offer.Message.ServerNonce
	if !lowerHex(msg.ServerNonce, 32) {
		t.Fatal("malformed server challenge")
	}
	if err := key.verify(offer, msg); err != nil {
		t.Fatal(err)
	}

	if testCase == "replaced-name" {
		socket := f.path("status/activation.sock")
		if err := os.Rename(socket, socket+".old"); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(socket, []byte("successor"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	proof := controllerProofFixture(t, f.record, msg.Namespace)
	if testCase == "proof-generation" {
		proof.RecordSHA256 = strings.Repeat("b", 64)
	}
	if testCase == "proof-namespace" {
		proof.Namespace.Inode++
	}
	raw, err := json.MarshalIndent(proof, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.path("status/activation.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	msg.Kind = "authorize"
	msg.ProofSHA256 = sha256Hex(raw)
	if testCase == "proof-bytes" {
		compact, err := json.Marshal(proof)
		if err != nil {
			t.Fatal(err)
		}
		msg.ProofSHA256 = sha256Hex(compact)
	}
	if testCase == "cancel" {
		if _, err := cancelWrite.Write([]byte{1}); err != nil {
			t.Fatal(err)
		}
	}
	if err := sendActivationPacket(conn, key.authenticate(msg), nil); err != nil && testCase != "cancel" {
		t.Fatal(err)
	}
	var ack activationEnvelope
	_, err = activationPacket(conn, &ack, 0)
	// Cleanup follows the acknowledgement and must preserve a replacement entry.
	if testCase == "confined" || testCase == "unconfined" || testCase == "replaced-name" {
		if err != nil {
			t.Fatal(err)
		}
		msg.Kind = "activated"
		if err := key.verify(ack, msg); err != nil {
			t.Fatal(err)
		}
	} else if err == nil {
		t.Fatal("acknowledged rejected activation")
	}
}

func controllerProofFixture(t *testing.T, record RuntimeRecord, ns namespaceIdentity) activationProof {
	t.Helper()
	var in *EgressInputs
	var readback []byte
	if record.Launch.UnconfinedNetwork {
		in = &EgressInputs{OwnerSHA256: egressOwner(record),
			TrustedResolvers: []netip.Addr{netip.MustParseAddr("192.168.127.1")},
			LocalPrefixes:    []netip.Prefix{netip.MustParsePrefix("10.4.0.0/24")}}
		plan, err := prepareEgress(*in)
		if err != nil {
			t.Fatal(err)
		}
		readback, err = json.Marshal(map[string]any{"nftables": plan.expectedObjects()})
		if err != nil {
			t.Fatal(err)
		}
	}
	proof, err := checkedActivationProof(record, ns, in, readback)
	if err != nil {
		t.Fatal(err)
	}
	return proof
}
