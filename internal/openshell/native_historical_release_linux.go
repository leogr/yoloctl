package openshell

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"runtime"
	"sync"

	"golang.org/x/sys/unix"
)

const nativeHistoricalManifestLimit = 1 << 20

type nativeHistoricalReleaseIdentity struct {
	file     pinFileIdentity
	mode     uint32
	uid, gid uint32
	links    uint64
	size     int64 // regular manifest ONLY; directory growth is not source replacement
}
type nativeHistoricalReleaseNode struct {
	file      *os.File // OWNED, including each separately retained mounted ancestor
	name      string   // one fixed child; first name is fixed "/" in production
	directory bool
	identity  nativeHistoricalReleaseIdentity
}

// Primary installed DOCUMENT observation only, NOT independent launch,
// historical-operation, original publication/custody, receipt or ACK authority.
// The private caller must pass the EXACT original checked origin copy while
// its catalog dir/file remain retained, and retain this independent reader
// through aggregate finalization. No active-scope requirement/circular resolver.
// This object borrows only context/boundary, and closes no origin/scope FD.
type nativeHistoricalRelease struct {
	mu                sync.Mutex
	lifetime          context.Context
	origin            containerOrigin
	uid, gid          int
	verifyCurrent     func(context.Context) error // original external storage/owner callback
	checkBoundary     func() error                // pure original context/layout mapping, no external callback
	nodes             []nativeHistoricalReleaseNode
	raw               []byte
	release           QualifiedRelease
	complete, closed  bool
	failure, closeErr error
}

func (*nativeHistoricalRelease) String() string {
	return "historical qualification document [not authority]"
}
func (p *nativeHistoricalRelease) GoString() string { return p.String() }

func nativeHistoricalReleaseID(file *os.File, uid, gid int, directory bool) (nativeHistoricalReleaseIdentity, error) {
	if file == nil {
		return nativeHistoricalReleaseIdentity{}, errors.New("lost historical original descriptor")
	}
	var sx unix.Statx_t
	const need = unix.STATX_MNT_ID | unix.STATX_INO | unix.STATX_TYPE | unix.STATX_MODE | unix.STATX_UID | unix.STATX_GID | unix.STATX_NLINK | unix.STATX_SIZE
	if err := unix.Statx(int(file.Fd()), "", unix.AT_EMPTY_PATH|unix.AT_SYMLINK_NOFOLLOW, need, &sx); err != nil {
		return nativeHistoricalReleaseIdentity{}, err
	}
	dev := unix.Mkdev(sx.Dev_major, sx.Dev_minor)
	if sx.Mask&need != need || dev == 0 || sx.Ino == 0 || sx.Mnt_id == 0 || sx.Uid != uint32(uid) || sx.Gid != uint32(gid) {
		return nativeHistoricalReleaseIdentity{}, errors.New("historical object has incomplete identity/owner")
	}
	mode := uint32(sx.Mode)
	if directory {
		if mode&unix.S_IFMT != unix.S_IFDIR || mode&07022 != 0 {
			return nativeHistoricalReleaseIdentity{}, errors.New("historical ancestor has invalid type/protection")
		}
	} else if mode != unix.S_IFREG|0444 || sx.Nlink != 1 || sx.Size == 0 || sx.Size > nativeHistoricalManifestLimit {
		return nativeHistoricalReleaseIdentity{}, errors.New("historical manifest has invalid type/mode/links/size")
	}
	flags, err := unix.FcntlInt(file.Fd(), unix.F_GETFD, 0)
	if err != nil || flags&unix.FD_CLOEXEC == 0 {
		return nativeHistoricalReleaseIdentity{}, errors.Join(errors.New("historical descriptor lost CLOEXEC"), err)
	}
	id := nativeHistoricalReleaseIdentity{file: pinFileIdentity{dev, sx.Ino, sx.Mnt_id}, mode: mode, uid: sx.Uid, gid: sx.Gid}
	if !directory {
		id.links = uint64(sx.Nlink)
		id.size = int64(sx.Size)
	}
	return id, nil
}
func readNativeHistoricalManifest(file *os.File) ([]byte, error) {
	if file == nil {
		return nil, errors.New("historical manifest is unavailable")
	}
	raw, err := io.ReadAll(io.NewSectionReader(file, 0, nativeHistoricalManifestLimit+1))
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 || len(raw) > nativeHistoricalManifestLimit {
		return nil, errors.New("historical manifest exceeds bound")
	}
	return raw, nil
}
func validateNativeHistoricalManifest(raw []byte, origin containerOrigin) (QualifiedRelease, error) {
	release, err := LoadRecordedRelease(raw, origin.Qualification, nil)
	if err != nil {
		return QualifiedRelease{}, err
	}
	if release.Identity() != origin.Qualification {
		return QualifiedRelease{}, errors.New("historical qualification differs from original origin")
	}
	if _, err := release.Platform(runtime.GOARCH); err != nil {
		return QualifiedRelease{}, err
	}
	helper, err := release.Helper(runtime.GOARCH)
	if err != nil {
		return QualifiedRelease{}, err
	}
	if helper.BinarySHA256 != origin.HelperSHA256 {
		return QualifiedRelease{}, errors.New("historical helper differs from original origin")
	}
	return release, nil // NO ValidateHelperSource/current HelperLaunch fabrication
}

func (p *nativeHistoricalRelease) usable(ctx context.Context) error {
	if p == nil || p.closed || p.lifetime == nil || p.verifyCurrent == nil || p.checkBoundary == nil {
		return errors.New("historical document observation unavailable/closed")
	}
	if p.failure != nil {
		return p.failure
	}
	if err := nativeHistoricalContextError(p.lifetime); err != nil {
		return errors.Join(errors.New("historical original execution expired"), err)
	}
	if ctx == nil {
		return errors.New("historical check lacks context")
	}
	if err := nativeHistoricalContextError(ctx); err != nil {
		return err
	}
	return p.checkBoundary() // pure original context/layout; never external storage
}
func (p *nativeHistoricalRelease) check(ctx context.Context) error {
	if err := p.usable(ctx); err != nil {
		return err
	}
	if !p.complete || len(p.nodes) < 2 {
		return errors.New("historical document observation incomplete")
	}
	if err := p.verifyCurrent(ctx); err != nil {
		return err
	}
	if err := p.usable(ctx); err != nil {
		return err
	}
	return p.checkOriginal(ctx)
}

// p.mu held. No external storage/history callback occurs here. A composed
// owner may run this phase only AFTER its independent original admission and
// all external verifiers, while every origin/document reader is still LIVE.
// This still supplies only primary installed-document metadata.
func (p *nativeHistoricalRelease) checkOriginal(ctx context.Context) error {
	if err := p.usable(ctx); err != nil {
		return err
	}
	if !p.complete || len(p.nodes) < 2 {
		return errors.New("historical document observation incomplete")
	}
	for pass := 0; pass < 2; pass++ {
		for i, node := range p.nodes {
			id, err := nativeHistoricalReleaseID(node.file, p.uid, p.gid, node.directory)
			if err != nil || id != node.identity {
				return errors.Join(errors.New("historical retained object changed"), err)
			}
			parent := unix.AT_FDCWD
			resolve := uint64(unix.RESOLVE_NO_SYMLINKS)
			if i > 0 {
				parent = int(p.nodes[i-1].file.Fd())
				resolve |= unix.RESOLVE_BENEATH
			}
			flags := uint64(unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NONBLOCK)
			if node.directory {
				flags |= unix.O_DIRECTORY
			}
			fd, err := unix.Openat2(parent, node.name, &unix.OpenHow{Flags: flags, Resolve: resolve})
			if err != nil {
				return err
			}
			named := os.NewFile(uintptr(fd), "historical-release-named-check")
			actual, idErr := nativeHistoricalReleaseID(named, p.uid, p.gid, node.directory)
			closeErr := named.Close()
			if idErr != nil || closeErr != nil || actual != node.identity {
				return errors.Join(errors.New("historical original named mapping replaced"), idErr, closeErr)
			}
		}
		raw, err := readNativeHistoricalManifest(p.nodes[len(p.nodes)-1].file)
		if err != nil || !bytes.Equal(raw, p.raw) {
			return errors.Join(errors.New("historical original manifest bytes changed"), err)
		}
		if _, err := validateNativeHistoricalManifest(raw, p.origin); err != nil {
			return err
		}
	}
	return p.usable(ctx) // context/layout mapping only, no external callback
}
func (p *nativeHistoricalRelease) Check(ctx context.Context) error {
	if p == nil {
		return errors.New("nil historical document observation")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.failure != nil {
		return p.failure
	}
	if ctx == nil {
		p.failure = errors.New("historical check lacks context")
		return p.failure
	}
	ctx, cancel := context.WithTimeout(ctx, nativeOriginReadBudget)
	defer cancel()
	p.failure = p.check(ctx)
	return p.failure
}

// Original-only final phase; private type, no new public authority API.
func (p *nativeHistoricalRelease) CheckOriginal(ctx context.Context) error {
	if p == nil {
		return errors.New("nil historical document observation")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.failure != nil {
		return p.failure
	}
	if ctx == nil {
		p.failure = errors.New("historical original check lacks context")
		return p.failure
	}
	ctx, cancel := context.WithTimeout(ctx, nativeOriginReadBudget)
	defer cancel()
	p.failure = p.checkOriginal(ctx)
	return p.failure
}
func (p *nativeHistoricalRelease) Close() error {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return p.closeErr
	}
	p.closed = true
	for i := len(p.nodes) - 1; i >= 0; i-- {
		if p.nodes[i].file != nil {
			p.closeErr = errors.Join(p.closeErr, p.nodes[i].file.Close())
		}
	}
	return p.closeErr
}

// Preserve the original cause as well as standard cancellation identity.
func nativeHistoricalContextError(ctx context.Context) error {
	if ctx == nil {
		return errors.New("historical context unavailable")
	}
	if err := ctx.Err(); err != nil {
		return errors.Join(err, context.Cause(ctx))
	}
	return nil
}
