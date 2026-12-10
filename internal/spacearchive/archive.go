// Package spacearchive implements portable, versioned backups of declarations
// and native account files, with a separate host definitions part in v2. VM
// disks, runtime receipts and host projects stay outside the archive.
package spacearchive

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/spaceconfig"
)

const MaxState = int64(16 << 30)
const maxDeclarations = 64 << 20
const boxDataArchiveVersion = 3

type Manifest struct {
	Version         int                   `json:"version"`
	Created         time.Time             `json:"created"`
	Bootstrap       spaceconfig.Bootstrap `json:"bootstrap"`
	StateSize       int64                 `json:"state_size"`
	StateSHA256     string                `json:"state_sha256"`
	HostDefinitions *Part                 `json:"host_definitions,omitempty"`
}

// Part describes a separately verified member of the outer archive.
type Part struct {
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

func (m Manifest) Validate() error {
	if m.Version < 1 || m.Version > boxDataArchiveVersion {
		return fmt.Errorf("unsupported space archive version %d; use yoloctl with support for that archive version", m.Version)
	}
	if m.StateSize <= 0 || m.StateSize > MaxState {
		return errors.New("unsupported space archive size")
	}
	sum, err := hex.DecodeString(m.StateSHA256)
	if err != nil || len(sum) != sha256.Size {
		return errors.New("invalid space archive checksum")
	}
	if m.Version == 1 && m.HostDefinitions != nil || m.Version == 2 && m.HostDefinitions == nil {
		return errors.New("invalid space archive host definitions part")
	}
	if p := m.HostDefinitions; p != nil {
		sum, err := hex.DecodeString(p.SHA256)
		if p.Size <= 0 || p.Size > MaxState || err != nil || len(sum) != sha256.Size {
			return errors.New("invalid space archive host definitions size or checksum")
		}
	}
	if m.Bootstrap.Import != nil || m.Bootstrap.Initializing || m.Bootstrap.DiskUUID == "" {
		return errors.New("cannot archive an uninitialized space")
	}
	return m.Bootstrap.Validate()
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

func decode(raw []byte, dst any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(dst); err != nil {
		return err
	}
	if err := d.Decode(new(any)); !errors.Is(err, io.EOF) {
		return errors.New("trailing archive metadata")
	}
	return nil
}

func Write(ctx context.Context, out io.Writer, boot spaceconfig.Bootstrap, state *os.File) error {
	return WriteWithHost(ctx, out, boot, state, nil)
}

// WriteWithHost publishes the verified state and host definitions as separate
// archive members. Version 3 supports the native box-data section and an
// optional separate host part.
func WriteWithHost(ctx context.Context, out io.Writer, boot spaceconfig.Bootstrap, state, host *os.File) error {
	return WriteWithProgress(ctx, out, boot, state, host, nil)
}

// WriteWithProgress writes the same archive with progress over the existing
// checksum and compression passes.
func WriteWithProgress(ctx context.Context, out io.Writer, boot spaceconfig.Bootstrap, state, host *os.File, progress Progress) error {
	var checking func(int64)
	if progress != nil {
		checking = progress.begin(Checking, stagedPayloadSize(state, host))
	}
	digest, size, err := stateDigest(ctx, state, checking)
	if err != nil {
		return err
	}
	m := Manifest{Version: boxDataArchiveVersion, Created: time.Now().UTC(), Bootstrap: boot, StateSize: size, StateSHA256: digest}
	if host != nil {
		digest, size, err := stateDigest(ctx, host, checking)
		if err != nil {
			return fmt.Errorf("host definitions: %w", err)
		}
		m.HostDefinitions = &Part{Size: size, SHA256: digest}
	}
	if err := m.Validate(); err != nil {
		return err
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	gz := gzip.NewWriter(out)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "manifest.json", Mode: 0600, Size: int64(len(raw)), Typeflag: tar.TypeReg}); err != nil {
		return err
	}
	if _, err := tw.Write(raw); err != nil {
		return err
	}
	total := m.StateSize
	if m.HostDefinitions != nil {
		total += m.HostDefinitions.Size
	}
	payload := CountWrites(tw, progress.begin(Writing, total))
	if err := writePart(ctx, tw, payload, "state.tar", state, m.StateSize); err != nil {
		return err
	}
	if host != nil {
		if err := writePart(ctx, tw, payload, "host-definitions.tar", host, m.HostDefinitions.Size); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

func writePart(ctx context.Context, tw *tar.Writer, payload io.Writer, name string, file *os.File, size int64) error {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0600, Size: size, Typeflag: tar.TypeReg}); err != nil {
		return err
	}
	_, err := io.Copy(payload, contextReader{ctx, file})
	return err
}

// Read reads an archive without host definitions. Use ReadWithHost to admit them.
func Read(ctx context.Context, in io.Reader, state *os.File) (Manifest, *controller.StoreBundle, error) {
	return ReadWithHost(ctx, in, state, nil)
}

// ReadWithHost validates the entire gzip/tar and the member digests before the
// caller allocates a VM. state and host are caller-owned private files.
func ReadWithHost(ctx context.Context, in io.Reader, state, host *os.File) (Manifest, *controller.StoreBundle, error) {
	var m Manifest
	gz, err := gzip.NewReader(contextReader{ctx, in})
	if err != nil {
		return m, nil, err
	}
	defer func() { _ = gz.Close() }()
	tr := tar.NewReader(gz)
	h, err := tr.Next()
	if err != nil {
		return m, nil, err
	}
	if h.Name != "manifest.json" || h.Typeflag != tar.TypeReg || h.Size > 1<<20 {
		return m, nil, errors.New("space archive must start with manifest.json")
	}
	raw, err := io.ReadAll(tr)
	if err != nil {
		return m, nil, err
	}
	if err := decode(raw, &m); err != nil {
		return m, nil, err
	}
	if err := m.Validate(); err != nil {
		return m, nil, err
	}
	if m.HostDefinitions != nil && host == nil {
		return m, nil, errors.New("space archive contains host definitions; a separate destination is required")
	}
	if err := readPart(tr, "state.tar", state, Part{Size: m.StateSize, SHA256: m.StateSHA256}, "space archive"); err != nil {
		return m, nil, err
	}
	if m.HostDefinitions != nil {
		if err := readPart(tr, "host-definitions.tar", host, *m.HostDefinitions, "host definitions"); err != nil {
			return m, nil, err
		}
	}
	if _, err := tr.Next(); !errors.Is(err, io.EOF) {
		return m, nil, errors.New("unexpected space archive member")
	}
	if err := zeroTail(gz); err != nil {
		return m, nil, err
	}
	if err := state.Sync(); err != nil {
		return m, nil, err
	}
	if _, err := state.Seek(0, io.SeekStart); err != nil {
		return m, nil, err
	}
	if m.HostDefinitions != nil {
		if _, err := host.Seek(0, io.SeekStart); err != nil {
			return m, nil, err
		}
	}
	bundle, err := inspectState(ctx, state, &m.Bootstrap, nil)
	if err != nil {
		return m, nil, err
	}
	return m, bundle, nil
}

func readPart(tr *tar.Reader, name string, file *os.File, part Part, label string) error {
	h, err := tr.Next()
	if err != nil {
		return err
	}
	if h.Name != name || h.Typeflag != tar.TypeReg || h.Size != part.Size {
		return fmt.Errorf("invalid %s payload", label)
	}
	hash := sha256.New()
	if _, err := io.Copy(io.MultiWriter(file, hash), tr); err != nil {
		return err
	}
	if hex.EncodeToString(hash.Sum(nil)) != part.SHA256 {
		return fmt.Errorf("%s checksum mismatch", label)
	}
	return nil
}

func zeroTail(r io.Reader) error {
	// Accept only bounded tar padding after the logical end, not concatenated
	// archives or unbounded compressed zeros. Reading EOF validates gzip CRC.
	var buf [4096]byte
	total := 0
	for {
		n, err := r.Read(buf[:])
		total += n
		if total > 1<<20 {
			return errors.New("excessive archive padding")
		}
		for _, b := range buf[:n] {
			if b != 0 {
				return errors.New("trailing archive data")
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func StateDigest(ctx context.Context, f *os.File) (string, int64, error) {
	return stateDigest(ctx, f, nil)
}

func stateDigest(ctx context.Context, f *os.File, count func(int64)) (string, int64, error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", 0, err
	}
	h := sha256.New()
	n, err := io.Copy(CountWrites(h, count), contextReader{ctx, io.LimitReader(f, MaxState+1)})
	if err == nil && n > MaxState {
		err = fmt.Errorf("space state exceeds %d bytes", MaxState)
	}
	return hex.EncodeToString(h.Sum(nil)), n, err
}
