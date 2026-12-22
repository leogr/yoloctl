package managedchat

import (
	"crypto/sha256"
	"encoding/hex"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/pelletier/go-toml/v2"
)

// An operator box is stopped and started again. The stop takes its role from
// the room, so the start publishes it again. aircd gives operator mode only
// at a JOIN: a role published before the box's client joins is in effect, and
// one published after it waits for the next JOIN.
func TestRealAIRCOperatorRoleNeedsPublicationBeforeTheJoin(t *testing.T) {
	bin := os.Getenv("YOLOCTL_TEST_AIRC_BIN_DIR")
	if bin == "" {
		t.Skip("set YOLOCTL_TEST_AIRC_BIN_DIR to the directory holding aircd")
	}
	s, inventory := fixture(t)
	r, err := s.StartRoomWithInvites(ensure(t, s, inventory))
	if err != nil {
		t.Fatal(err)
	}
	if r, err = s.EnableRuntime(r.Generation, inventory); err != nil {
		t.Fatal(err)
	}
	if r, err = s.Enroll(Box{Name: "coder", ID: inventory.Declarations["coder"]}, r.Generation, inventory); err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("", "yc-op-") // short enough for a socket path
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	for _, name := range []string{"endpoint", "control"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	base, err := layout.ChatRoomRelative(r.ID)
	if err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(dir, "server.toml")
	socket, controlSocket := filepath.Join(dir, "endpoint", "irc.sock"), filepath.Join(dir, "control", "control.sock")
	// The production document, with only the container paths relocated.
	render := func() Rendered {
		t.Helper()
		proof, err := s.Render(r)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(filepath.Join(s.Disk, base, "server/config", ServerConfigFile))
		if err != nil {
			t.Fatal(err)
		}
		var doc serverDocument
		if err := toml.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		doc.ListenUnix, doc.ControlUnix, doc.Database = socket, controlSocket, filepath.Join(dir, "airc.sqlite3")
		doc.Artifacts.ListenUnix = filepath.Join(dir, "endpoint", "artifacts.sock")
		if raw, err = toml.Marshal(doc); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(config, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(raw)
		proof.ConfigSHA256 = hex.EncodeToString(sum[:])
		return proof
	}
	render()
	server := exec.Command(filepath.Join(bin, "aircd"), "serve", "--config", config)
	server.Stderr = os.Stderr
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Process.Kill(); _ = server.Wait() })
	control := Control{Socket: controlSocket, VerifyPeer: func(*net.UnixConn) error {
		return nil // Local test stub only; this is not live-service proof.
	}}
	var initial Applied
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if initial, err = control.Call(t.Context(), "status"); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
	}
	coder := r.Members[0]
	nicks, err := RoomNicknames(r)
	if err != nil {
		t.Fatal(err)
	}
	join := func(id string) *ircPeer {
		t.Helper()
		account, err := AuthAccount(id)
		if err != nil {
			t.Fatal(err)
		}
		_, token := credential(t, s, r, id)
		return dialIRC(t, socket, account, token, nicks[id], DefaultChannel)
	}
	publish := func(operators map[string]bool) {
		t.Helper()
		if r, err = s.SetOperators(operators, r.Generation, inventory); err != nil {
			t.Fatal(err)
		}
		want := render()
		ack, err := control.Call(t.Context(), "reload")
		if err != nil {
			t.Fatal(err)
		}
		if err := ack.MatchesReload(want, initial); err != nil {
			t.Fatal(err)
		}
	}
	human := join(r.Human.ID)
	stop := func(box *ircPeer) {
		t.Helper()
		box.send("QUIT")
		human.until(" QUIT ")
		publish(map[string]bool{})
	}

	publish(map[string]bool{coder.ID: true})
	box := join(coder.ID)
	human.role(DefaultChannel, box.nick, true)
	stop(box)

	publish(map[string]bool{coder.ID: true}) // the start: first the role, then the client
	box = join(coder.ID)
	human.role(DefaultChannel, box.nick, true)
	stop(box)

	box = join(coder.ID) // the other order
	publish(map[string]bool{coder.ID: true})
	human.role(DefaultChannel, box.nick, false)
	box.send("PART " + DefaultChannel)
	box.until(" PART " + DefaultChannel)
	box.send("JOIN " + DefaultChannel)
	box.until(" 366 " + box.nick + " " + DefaultChannel + " ")
	human.role(DefaultChannel, box.nick, true)
	publish(map[string]bool{}) // a connected client loses its role at once
	box.until(" MODE " + DefaultChannel + " -o " + box.nick)
	human.role(DefaultChannel, box.nick, false)
}
