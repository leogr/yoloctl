//go:build libkrun && (linux || darwin)

package libkrun

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	backendfile "github.com/diskfs/go-diskfs/backend/file"
	"github.com/diskfs/go-diskfs/filesystem/ext4"
	"github.com/leogr/yoloctl/internal/guestbinary"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/vmwire"
	"golang.org/x/crypto/ssh"
)

func createKeys(dir string) error {
	for _, name := range []string{"id_ed25519", "host_ed25519"} {
		pub, key, e := ed25519.GenerateKey(rand.Reader)
		if e != nil {
			return e
		}
		block, e := ssh.MarshalPrivateKey(key, "")
		if e != nil {
			return e
		}
		if e = safepath.WriteFile(dir, name, pem.EncodeToMemory(block), 0600); e != nil {
			return e
		}
		public, e := ssh.NewPublicKey(pub)
		if e != nil {
			return e
		}
		data := ssh.MarshalAuthorizedKey(public)
		leaf := "authorized_keys"
		if name == "host_ed25519" {
			leaf = "known_hosts"
			data = append([]byte("microvm "), data...)
		}
		if e = safepath.WriteFile(dir, leaf, data, 0600); e != nil {
			return e
		}
	}
	return nil
}

const bootScratch = "boot.ext4.tmp"

// The boot volume lives for one launch. Neither the child nor a later boot
// needs a writable handle or a pathname to the volume.
func bootDisk(ctx context.Context, dir string, boot vmwire.Boot, guest guestbinary.Artifact) (disk *os.File, err error) {
	raw, err := json.Marshal(boot)
	if err != nil {
		return nil, err
	}
	// Under the instance lock, reclaim only the fixed name left before unlink.
	if err := clearScratch(dir, bootScratch); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, bootScratch), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	read, err := openLocked(f.Name(), os.O_RDONLY)
	if err != nil {
		return nil, err
	}
	defer func() {
		if disk == nil {
			_ = read.Close()
		}
	}()
	if err = safepath.RemoveFile(dir, bootScratch); err != nil {
		return nil, err
	}
	const size = 256 << 20
	if err = f.Truncate(size); err != nil {
		return nil, err
	}
	params := systemDiskParams()
	params.Features = append(params.Features, ext4.WithFeatureHasJournal(false))
	fs, err := ext4.Create(backendfile.New(&contextDisk{File: f, ctx: ctx}, false), size, 0, 512, params)
	if err != nil {
		return nil, err
	}
	put := func(name string, in io.Reader) error {
		out, err := fs.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_RDWR)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, in)
		if err = errors.Join(err, out.Close()); err != nil {
			return err
		}
		if err = fs.Chmod(name, 0600); err != nil {
			return err
		}
		return fs.Chown(name, 0, 0)
	}
	if err = put("boot.json", bytes.NewReader(raw)); err != nil {
		return nil, err
	}
	for _, name := range []string{"authorized_keys", "host_ed25519"} {
		key, err := safepath.ReadFile(dir, name, 16384)
		if err != nil {
			return nil, err
		}
		if err = put(name, bytes.NewReader(key)); err != nil {
			return nil, err
		}
	}
	in, err := os.Open(guest.Path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = in.Close() }()
	h := sha256.New()
	if err = put("yoloctl", io.TeeReader(in, io.MultiWriter(h, progressFrom(ctx)))); err != nil {
		return nil, err
	}
	if hex.EncodeToString(h.Sum(nil)) != guest.Sum {
		return nil, errors.New("guest binary changed during boot preparation")
	}
	if err = errors.Join(fs.Close(), f.Sync()); err != nil {
		return nil, fmt.Errorf("finish boot volume: %w", err)
	}
	return read, nil
}
