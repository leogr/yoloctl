package vmshare

import (
	"encoding/binary"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func wireUint(n uint32) []byte   { return binary.BigEndian.AppendUint32(nil, n) }
func wireString(s string) []byte { return append(wireUint(uint32(len(s))), []byte(s)...) }
func wirePacket(t *testing.T, conn net.Conn, kind byte, data []byte) []byte {
	t.Helper()
	wire := append(wireUint(uint32(len(data)+1)), kind)
	wire = append(wire, data...)
	if _, err := conn.Write(wire); err != nil {
		t.Fatal(err)
	}
	var size [4]byte
	if _, err := io.ReadFull(conn, size[:]); err != nil {
		t.Fatal(err)
	}
	answer := make([]byte, binary.BigEndian.Uint32(size[:]))
	if _, err := io.ReadFull(conn, answer); err != nil {
		t.Fatal(err)
	}
	return answer
}

func TestSFTPCreateModes(t *testing.T) {
	dir := t.TempDir()
	share, err := Open(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = share.Close() }()
	a, b := net.Pipe()
	defer func() { _ = a.Close() }()
	defer func() { _ = b.Close() }()
	go func() { _ = share.Serve(a) }()
	if reply := wirePacket(t, b, 1, wireUint(3)); reply[0] != 2 {
		t.Fatalf("init: %x", reply)
	}
	// Exact SFTP OPEN/MKDIR fields sent by SSHFS 3.7.3: permissions are in
	// the request itself, without a later chmod operation.
	for _, tc := range []struct {
		name string
		kind byte
		mode uint32
	}{{"private-file", 3, 0600}, {"private-dir", 14, 0700}} {
		data := append(wireUint(1), wireString("/"+tc.name)...)
		if tc.kind == 3 {
			data = append(data, wireUint(2|8|32)...)
		}
		data = append(data, wireUint(4)...)
		data = append(data, wireUint(tc.mode)...)
		reply := wirePacket(t, b, tc.kind, data)
		if tc.kind == 3 && reply[0] != 102 || tc.kind == 14 && (reply[0] != 101 || binary.BigEndian.Uint32(reply[5:]) != 0) {
			t.Fatalf("request failed: %x", reply)
		}
		st, err := os.Stat(filepath.Join(dir, tc.name))
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != os.FileMode(tc.mode) {
			t.Errorf("%s requested %04o, host stored %04o", tc.name, tc.mode, st.Mode().Perm())
		}
	}
}

func TestSFTPOpenHandleSurvivesRename(t *testing.T) {
	c, dir := client(t, true)
	f, err := c.Create("/before")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err = f.Write([]byte("original")); err != nil {
		t.Fatal(err)
	}
	if err = c.Rename("/before", "/after"); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "before"), []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = f.Truncate(2); err != nil {
		t.Fatal(err)
	}
	replacement, _ := os.ReadFile(filepath.Join(dir, "before"))
	original, _ := os.ReadFile(filepath.Join(dir, "after"))
	if string(replacement) != "replacement" || string(original) != "or" {
		t.Errorf("ftruncate followed old path: original=%q replacement=%q", original, replacement)
	}
}

func TestSFTPSyncSupported(t *testing.T) {
	c, _ := client(t, true)
	f, err := c.Create("/durable")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err = f.Write([]byte("durable")); err != nil {
		t.Fatal(err)
	}
	if err = f.Sync(); err != nil {
		t.Fatalf("host share cannot fsync: %v", err)
	}
}

func TestSFTPStickyDirectory(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	conn, _ := rawServer(t, s)
	if reply := wirePacket(t, conn, 1, wireUint(3)); reply[0] != 2 {
		t.Fatalf("init: %x", reply)
	}
	// Send raw permission bits, including setuid and setgid, so the client
	// cannot convert or filter the modes before they reach the share.
	request := func(kind byte, pathOrHandle string, mode uint32) {
		t.Helper()
		data := append(wireUint(1), wireString(pathOrHandle)...)
		data = append(data, wireUint(4)...)
		reply := wirePacket(t, conn, kind, append(data, wireUint(mode)...))
		if reply[0] != 101 || binary.BigEndian.Uint32(reply[5:]) != 0 {
			t.Fatalf("request %d mode %04o: %x", kind, mode, reply)
		}
	}
	stat := func(name string) os.FileInfo {
		t.Helper()
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return info
	}
	check := func(name string, want os.FileMode) {
		t.Helper()
		if got := stat(name).Mode(); got != want {
			t.Errorf("%s mode %s, want %s", name, got, want)
		}
	}

	// Compare with a local sibling under the same umask and parent group.
	if err := os.Mkdir(filepath.Join(dir, "local"), os.ModeSticky|0777); err != nil {
		t.Fatal(err)
	}
	local := stat("local")
	request(14, "/group", 07777) // MKDIR
	// macOS ignores the sticky bit in mkdirat. The share runs only in the
	// Firecracker helper, on Linux hosts.
	if runtime.GOOS == "linux" {
		check("group", local.Mode())
	}
	if attributes(stat("group")).GID != attributes(local).GID {
		t.Error("MKDIR changed the inherited group")
	}
	const sticky = os.ModeDir | os.ModeSticky | 0750
	request(9, "/group", 07750) // SETSTAT
	check("group", sticky)
	// A chmod to the existing mode must preserve the sticky bit.
	if err := os.Chmod(filepath.Join(dir, "group"), os.ModeSticky|0750); err != nil {
		t.Fatal(err)
	}
	request(9, "/group", 01750)
	check("group", sticky)
	request(9, "/group", 0700)
	check("group", os.ModeDir|0700)

	reply := wirePacket(t, conn, 11, append(wireUint(1), wireString("/group")...)) // OPENDIR
	if reply[0] != 102 || len(reply) < 9 {
		t.Fatalf("open directory: %x", reply)
	}
	handle := string(reply[9:])
	if err := os.Rename(filepath.Join(dir, "group"), filepath.Join(dir, "moved")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "group"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	replacement := stat("group").Mode()
	request(10, handle, 07750) // FSETSTAT
	check("moved", sticky)
	request(10, handle, 0700)
	check("moved", os.ModeDir|0700)
	check("group", replacement)
	request(9, "/group", 047600) // A directory type in the request cannot turn a file into one.
	check("group", 0600)
}
