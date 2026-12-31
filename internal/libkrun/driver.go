//go:build libkrun && (linux || darwin)

package libkrun

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/resources"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/vmapi"
	"golang.org/x/sys/unix"
)

// Driver holds no running VM. Its per-instance helper owns the child.
type Driver struct{}

var _ vmapi.Driver = Driver{}

type vmConfig struct {
	Schema int        `json:"schema"`
	Name   string     `json:"name"`
	Spec   vmapi.Spec `json:"spec"`
	UID    int        `json:"uid"`
	GID    int        `json:"gid"`
	Image  Image      `json:"image"`
}

func decodeRecord(raw []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if err := d.Decode(new(any)); !errors.Is(err, io.EOF) {
		return errors.New("trailing VM record data")
	}
	return nil
}

func readConfig(dir string) (vmConfig, error) {
	var c vmConfig
	raw, err := safepath.ReadFile(dir, "vm.json", 1<<20)
	if err != nil {
		return c, err
	}
	if err = decodeRecord(raw, &c); err != nil {
		return c, err
	}
	if c.Schema != 1 || c.Name != filepath.Base(dir) || c.UID < 1 || c.GID < 1 || layout.ValidateIdentity(c.Spec.DiskID) != nil || !filepath.IsAbs(c.Spec.Image) || filepath.Clean(c.Spec.Image) != c.Spec.Image {
		return c, errors.New("invalid libkrun VM identity")
	}
	// Inventory checks the pinned identity without reading any media.
	// Create and Helper both verify compatibility and hash the actual files.
	if c.Image.ID() != filepath.Base(c.Spec.Image) || c.Image.HostOS != runtime.GOOS || c.Image.HostArch != runtime.GOARCH {
		return c, errors.New("libkrun image identity differs from the saved selection or host")
	}
	return c, nil
}

func writeRecord(dir, name string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return safepath.WriteFile(dir, name, raw, 0600)
}

func home() (string, error) {
	root, err := layout.ConfigRoot()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "libkrun"), nil
}

func (Driver) Kind() string { return "libkrun" }

func (Driver) InstanceDir(name string) (string, error) {
	if err := layout.ValidateExistingSpaceName(name); err != nil {
		return "", err
	}
	base, err := home()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "instances", name), nil
}

func (Driver) AccountDiskDir(id string) (string, error) {
	if err := layout.ValidateIdentity(id); err != nil {
		return "", err
	}
	base, err := home()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "disks", id), nil
}

func (d Driver) ConfigPath(name string) (string, error) {
	p, e := d.InstanceDir(name)
	return filepath.Join(p, "vm.json"), e
}

func (d Driver) LogPath(name string) (string, error) {
	p, e := d.InstanceDir(name)
	return filepath.Join(p, "vm.log"), e
}

func (d Driver) List(ctx context.Context) ([]vmapi.Instance, error) {
	return d.list(ctx, d.readInstance)
}

// ListForDisplay is List for a view: a VM that can't be read is a row that says
// why, and hides no other VM. It proves nothing about that VM, so effects and
// totals use List.
func (d Driver) ListForDisplay(ctx context.Context) ([]vmapi.Instance, error) {
	return d.list(ctx, func(ctx context.Context, name, dir string) (vmapi.Instance, error) {
		row, e := d.readInstance(ctx, name, dir)
		if e != nil && ctx.Err() == nil {
			return vmapi.Instance{Name: name, Status: "Unavailable", StatusDetail: e.Error(), VMType: d.Kind(), Dir: dir}, nil
		}
		return row, e
	})
}

func (d Driver) list(ctx context.Context, read func(context.Context, string, string) (vmapi.Instance, error)) ([]vmapi.Instance, error) {
	root, e := home()
	if e != nil {
		return nil, e
	}
	items, e := os.ReadDir(filepath.Join(root, "instances"))
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	var rows []vmapi.Instance
	for _, item := range items {
		if !item.IsDir() {
			return nil, errors.New("invalid libkrun instance directory")
		}
		dir, e := d.InstanceDir(item.Name())
		if e != nil {
			return nil, e
		}
		row, e := read(ctx, item.Name(), dir)
		if e != nil {
			return nil, e
		}
		rows = append(rows, row)
	}

	return rows, nil
}

// Lookup reads just this instance. Missing metadata inside an existing
// directory is an error for the requested VM.
func (d Driver) Lookup(ctx context.Context, name string) (vmapi.Instance, bool, error) {
	dir, err := d.InstanceDir(name)
	if err != nil {
		return vmapi.Instance{}, false, err
	}
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return vmapi.Instance{}, false, nil
	}
	if err != nil {
		return vmapi.Instance{}, false, err
	}
	if !info.IsDir() {
		return vmapi.Instance{}, false, errors.New("invalid libkrun instance directory")
	}
	inst, err := d.readInstance(ctx, name, dir)
	return inst, err == nil, err
}

func (d Driver) readInstance(ctx context.Context, name, dir string) (vmapi.Instance, error) {
	c, e := readConfig(dir)
	if e != nil {
		return vmapi.Instance{}, e
	}

	live, e := running(dir)
	if e != nil {
		return vmapi.Instance{}, e
	}
	status := "Stopped"
	detail := ""
	if live {
		status = "Running"
		s, err := readState(dir)
		if err != nil {
			return vmapi.Instance{}, err
		}
		if err := checkHostStoragePause(ctx, s); err != nil {
			if !errors.Is(err, vmapi.ErrHostStoragePaused) {
				return vmapi.Instance{}, err
			}
			status, detail = "Paused", err.Error()
		}
	}
	mem, e := resources.VMBytes(c.Spec.Memory)
	if e != nil {
		return vmapi.Instance{}, e
	}
	disk, e := resources.VMBytes(c.Spec.Disk)
	if e != nil {
		return vmapi.Instance{}, e
	}
	return vmapi.Instance{Name: c.Name, Status: status, StatusDetail: detail, VMType: d.Kind(), Arch: guestArch(), CPUs: c.Spec.CPUs, Memory: mem, Disk: disk, Dir: dir}, nil
}

func guestArch() string {
	if runtime.GOARCH == "arm64" {
		return "aarch64"
	}
	return "x86_64"
}

// Do not allocate an instance until the selected media and bootstrap agree.
func (d Driver) Create(ctx context.Context, name string, spec vmapi.Spec) error {
	dir, err := d.InstanceDir(name)
	if err != nil {
		return err
	}
	b, err := spaceconfig.LoadBootstrap(name)
	if err != nil {
		return err
	}
	if b.DiskID != spec.DiskID || b.VM.Backend != d.Kind() || b.VM.Image != spec.Image {
		return errors.New("libkrun VM differs from the saved disk or image")
	}
	if err = vmapi.ValidateResources(d.Kind(), vmapi.Resources{CPUs: spec.CPUs, Memory: spec.Memory}); err != nil {
		return err
	}
	size, err := spaceconfig.VMDiskBytes(spec.Disk)
	if err != nil {
		return err
	}
	files, err := openImage(ctx, spec.Image, filepath.Base(spec.Image))
	if err != nil {
		return err
	}
	defer func() { _ = files.Close() }()
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
		return err
	}
	if err = requireHostStorageFor(vmapi.FormatAllocation(d.Kind(), size), filepath.Dir(dir)); err != nil {
		return err
	}
	if err = os.Mkdir(dir, 0700); err != nil {
		return err
	}
	c := vmConfig{Schema: 1, Name: name, Spec: spec, UID: b.UID, GID: b.GID, Image: files.Image}
	if err = prepareInstance(ctx, dir, c, int64(size)); err != nil {
		return errors.Join(err, removeInstanceDir(dir))
	}
	return nil
}

func prepareInstance(ctx context.Context, dir string, c vmConfig, size int64) error {
	if err := writeRecord(dir, "vm.json", c); err != nil {
		return err
	}
	path := filepath.Join(dir, "system.ext4")
	if err := sparse(path, size); err != nil {
		return err
	}
	f, err := openLocked(path, unix.O_RDWR)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if err = formatDisk(ctx, f); err != nil {
		return err
	}
	if err = createKeys(dir); err != nil {
		return err
	}
	return syncDir(filepath.Dir(dir))
}

func (d Driver) Mounts(name string) ([]vmapi.Mount, error) {
	dir, err := d.InstanceDir(name)
	if err != nil {
		return nil, err
	}
	c, err := readConfig(dir)
	return c.Spec.Mounts, err
}

func (d Driver) edit(name string, change func(*vmapi.Spec) error) error {
	dir, err := d.InstanceDir(name)
	if err != nil {
		return err
	}
	c, err := readConfig(dir)
	if err != nil {
		return err
	}
	before := c.Spec
	if err = change(&c.Spec); err != nil {
		return err
	}
	if before.CPUs == c.Spec.CPUs && before.Memory == c.Spec.Memory && before.Format == c.Spec.Format && slices.Equal(before.Mounts, c.Spec.Mounts) {
		return nil
	}
	return writeRecord(dir, "vm.json", c)
}

func (d Driver) SetMounts(name string, m []vmapi.Mount) error {
	return d.stopped(name, func() error {
		return d.edit(name, func(s *vmapi.Spec) error { s.Mounts = m; return nil })
	})
}

func (d Driver) SetResources(ctx context.Context, name string, r vmapi.Resources) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := vmapi.ValidateResources(d.Kind(), r); err != nil {
		return err
	}
	return d.stopped(name, func() error {
		return d.edit(name, func(s *vmapi.Spec) error { s.CPUs, s.Memory = r.CPUs, r.Memory; return nil })
	})
}

// The caller must be able to revoke format authority during a live boot.
func (d Driver) SetAccountDisk(name, id string, format bool) error {
	apply := func() error {
		return d.edit(name, func(s *vmapi.Spec) error {
			if s.DiskID != id {
				return errors.New("cannot replace a VM's owned disk")
			}
			if format {
				b, err := spaceconfig.LoadBootstrap(name)
				if err != nil {
					return err
				}
				if err = allowFormat(b, id); err != nil {
					return err
				}
			}
			s.Format = format
			return nil
		})
	}
	if !format {
		return apply()
	}
	return d.stopped(name, apply)
}

func allowFormat(b *spaceconfig.Bootstrap, id string) error {
	if b.DiskID != id || b.VM.Backend != "libkrun" || !b.Initializing || b.DiskUUID != "" || b.DataDiskGrow != nil {
		return errors.New("data disk initialization authority missing")
	}
	return nil
}

func (d Driver) Delete(ctx context.Context, name string, force bool) error {
	dir, err := d.InstanceDir(name)
	if err != nil {
		return err
	}
	if force {
		if err = d.Stop(ctx, name, true); err != nil {
			return err
		}
	}
	return d.stopped(name, func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		c, err := readConfig(dir)
		if err != nil {
			return err
		}
		// Even if a process record is gone, never unlink a child-held disk.
		dataDir, err := d.AccountDiskDir(c.Spec.DiskID)
		if err != nil {
			return err
		}
		for _, path := range []string{filepath.Join(dir, "system.ext4"), filepath.Join(dataDir, dataDiskFile)} {
			f, err := openLocked(path, unix.O_RDONLY)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return err
			}
			defer func() { _ = f.Close() }()
			if err = checkDiskHandle(f); err != nil {
				return err
			}
		}
		return removeInstanceDir(dir)
	})
}

func removeInstanceDir(dir string) error {
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	return syncDir(filepath.Dir(dir))
}

func (d Driver) ProcessIDs(name string) ([]int, error) {
	dir, e := d.InstanceDir(name)
	if e != nil {
		return nil, e
	}
	s, e := readState(dir)
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	var ids []int
	for _, p := range []process{s.Helper, s.VM} {
		live, e := p.alive()
		if e != nil {
			return nil, e
		}
		if live {
			ids = append(ids, p.PID)
		}
	}
	return ids, nil
}

// Use both saved start times. Bare PIDs from a prior inventory may have
// been recycled since then. Delete independently rechecks writable handles.
func (d Driver) RequireStopped(name, _ string, _ []int) error {
	dir, e := d.InstanceDir(name)
	if e != nil {
		return e
	}
	live, e := running(dir)
	if e != nil {
		return e
	}
	if live {
		return errors.New("VM processes have not terminated")
	}
	return nil
}
