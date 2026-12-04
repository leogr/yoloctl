//go:build linux

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/spacetelemetry"
)

// accountStateDir holds native account state on the data disk, one directory
// per account and agent. /var/lib/yoloctl/account-state is a bind of it and
// is never visited.
const accountStateDir = "account-state"

// dataStorageSource reads the data disk. Tests replace the system calls.
type dataStorageSource struct {
	setupErr     error
	mount        string   // the verified data disk mount
	config       string   // the declarations' directory, a child of mount
	declarations []string // its children that are declarations
	statfs       func(string) (spacetelemetry.Usage, error)
	statAt       func(dirfd int, name string, flags int) (unix.Statx_t, error)
	openAt       func(dirfd int, name string) (int, error)
}

func nativeDataStorageSource(space string) dataStorageSource {
	src := dataStorageSource{statfs: spacetelemetry.StatfsUsage}
	c := spaceenv.Current()
	if c == nil {
		src.setupErr = errors.New("native runtime context is unavailable")
		return src
	}
	src.mount = c.DiskMount
	child := func(parent, path string) (string, error) {
		rel, err := filepath.Rel(parent, path)
		if err != nil || rel == "." || rel == ".." || strings.ContainsRune(rel, filepath.Separator) {
			return "", errors.New("declarations are not where the data disk keeps them")
		}
		return rel, nil
	}
	var err error
	if src.config, err = child(c.DiskMount, c.ConfigDir); err != nil {
		src.setupErr = err
		return src
	}
	for _, path := range []func(string) (string, error){layout.SpaceConfigPath, layout.BoxesDir, layout.AccountsDir} {
		p, err := path(space)
		if err == nil {
			p, err = child(c.ConfigDir, p)
		}
		if err != nil {
			src.setupErr = err
			return src
		}
		src.declarations = append(src.declarations, p)
	}
	return src
}

var dataStorageSourceFor = nativeDataStorageSource

func runDataStorageView(ctx context.Context, space string, out io.Writer) error {
	report := collectDataStorage(ctx, dataStorageSourceFor(space), time.Now())
	if err := ctx.Err(); err != nil {
		return err
	}
	return encodeDataStorage(out, report)
}

const dataStatFields = unix.STATX_TYPE | unix.STATX_INO | unix.STATX_BLOCKS | unix.STATX_MNT_ID

func dataStatAt(dirfd int, name string, flags int) (unix.Statx_t, error) {
	var st unix.Statx_t
	err := unix.Statx(dirfd, name, flags|unix.AT_SYMLINK_NOFOLLOW|unix.AT_NO_AUTOMOUNT, dataStatFields, &st)
	if err == nil && st.Mask&dataStatFields != dataStatFields {
		err = errDataMetadata
	}
	return st, err
}

func dataOpenAt(dirfd int, name string) (int, error) {
	return unix.Openat(dirfd, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
}

// Walk errors never carry a file name: names below a leaf are the account's.
var (
	errDataOtherMount = errors.New("another filesystem is mounted there")
	errDataChanged    = errors.New("it changed while it was measured")
	errDataMetadata   = errors.New("file metadata unavailable")
	errDataEntries    = fmt.Errorf("more than %d entries", diskUsageEntries)
)

func describeDataError(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "not measured within its share of the one-minute budget"
	case errors.Is(err, context.Canceled):
		return "measurement canceled"
	}
	var errno unix.Errno
	if errors.As(err, &errno) {
		return "could not read it: " + errno.Error()
	}
	return err.Error()
}

type dataInode struct {
	major, minor uint32
	number       uint64
}

// dataWalk is one owner's allocated bytes, inode by inode, so an inode
// shared with another owner is credited once after the walks.
type dataWalk map[dataInode]uint64

func (w dataWalk) add(st unix.Statx_t) {
	key := dataInode{st.Dev_major, st.Dev_minor, st.Ino}
	if _, ok := w[key]; !ok {
		w[key] = st.Blocks * 512
	}
}

type dataLeafRef struct{ account, agent string }

// dataWalker reads one data disk without following symlinks or leaving the
// disk's mount. Every directory is opened relative to its parent with
// O_NOFOLLOW, so a name replaced by a symlink is never followed. Every read
// goes through stat, open or dirNames, which start none once ctx has ended.
type dataWalker struct {
	ctx     context.Context
	mnt     uint64 // the data disk's mount ID
	entries int    // in the current measurement
	statAt  func(int, string, int) (unix.Statx_t, error)
	openAt  func(int, string) (int, error)
}

func (k *dataWalker) stat(dir int, name string, flags int) (unix.Statx_t, error) {
	if err := k.ctx.Err(); err != nil {
		return unix.Statx_t{}, err
	}
	return k.statAt(dir, name, flags)
}

func (k *dataWalker) open(dir int, name string) (int, error) {
	if err := k.ctx.Err(); err != nil {
		return -1, err
	}
	return k.openAt(dir, name)
}

func isDir(st unix.Statx_t) bool { return st.Mode&unix.S_IFMT == unix.S_IFDIR }

// dirNames lists an open directory, in name order.
func (k *dataWalker) dirNames(fd int) ([]string, error) {
	buf := make([]byte, 32<<10)
	var names []string
	for {
		if err := k.ctx.Err(); err != nil {
			return nil, err
		}
		n, err := unix.Getdents(fd, buf)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if n <= 0 {
			break
		}
		_, _, names = unix.ParseDirent(buf[:n], -1, names)
	}
	slices.Sort(names)
	return names, nil
}

// self is an open directory's own metadata, on the disk's mount.
func (k *dataWalker) self(fd int) (unix.Statx_t, error) {
	st, err := k.stat(fd, "", unix.AT_EMPTY_PATH)
	if err == nil && st.Mnt_id != k.mnt {
		err = errDataOtherMount
	}
	return st, err
}

// tree adds name under dir, and everything below it, to w. A name that is
// gone holds nothing.
func (k *dataWalker) tree(dir int, name string, w dataWalk) error {
	st, err := k.stat(dir, name, 0)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err != nil {
		return err
	}
	return k.entry(dir, name, st, w, false)
}

// entry adds one listed name. Below an owner, another mount is skipped: its
// files are on another filesystem. An owner's own root on another mount is
// unknown instead, whichever look sees it first.
func (k *dataWalker) entry(dir int, name string, st unix.Statx_t, w dataWalk, root bool) error {
	if k.entries++; k.entries > diskUsageEntries {
		return errDataEntries
	}
	if st.Mnt_id != k.mnt {
		if root {
			return errDataOtherMount
		}
		return nil
	}
	if !isDir(st) {
		w.add(st)
		return nil
	}
	fd, err := k.open(dir, name)
	switch {
	case errors.Is(err, unix.ENOENT):
		return nil
	case errors.Is(err, unix.ENOTDIR), errors.Is(err, unix.ELOOP):
		// Replaced since it was listed: count what is there now, unfollowed.
		now, err := k.stat(dir, name, 0)
		switch {
		case errors.Is(err, unix.ENOENT):
			return nil
		case err != nil:
			return err
		case isDir(now):
			return errDataChanged
		case now.Mnt_id == k.mnt:
			w.add(now)
		}
		return nil
	case err != nil:
		return err
	}
	defer func() { _ = unix.Close(fd) }()
	self, err := k.stat(fd, "", unix.AT_EMPTY_PATH)
	if err != nil {
		return err
	}
	if self.Mnt_id != k.mnt {
		if root {
			return errDataOtherMount
		}
		return nil
	}
	w.add(self)
	names, err := k.dirNames(fd)
	if err != nil {
		return err
	}
	for _, n := range names {
		if err := k.tree(fd, n, w); err != nil {
			return err
		}
	}
	return nil
}

// subdirs lists the directories in name under dir; anything else there is
// not an owner. A missing or replaced name has none. An entry that cannot be
// read is reported after the rest are listed; the directories found are kept.
// The listing stops when ctx ends.
func (k *dataWalker) subdirs(dir int, name string) ([]string, error) {
	st, err := k.stat(dir, name, 0)
	if errors.Is(err, unix.ENOENT) {
		return nil, nil
	}
	if err != nil || !isDir(st) {
		return nil, err
	}
	fd, err := k.open(dir, name)
	if errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ENOTDIR) || errors.Is(err, unix.ELOOP) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = unix.Close(fd) }()
	if _, err := k.self(fd); err != nil {
		return nil, err
	}
	names, err := k.dirNames(fd)
	if err != nil {
		return nil, err
	}
	var out []string
	var failed error
	for _, n := range names {
		st, err := k.stat(fd, n, 0)
		switch {
		case errors.Is(err, unix.ENOENT):
		case err != nil && k.ctx.Err() != nil:
			return out, k.ctx.Err()
		case err != nil:
			failed = err
		case isDir(st):
			out = append(out, n)
		}
	}
	return out, failed
}

// leaves lists every account/agent directory, used by a box or not. It keeps
// what it could list when an entry fails, and stops when ctx ends.
func (k *dataWalker) leaves(disk int) ([]dataLeafRef, int, error) {
	state, err := k.open(disk, accountStateDir)
	if errors.Is(err, unix.ENOENT) {
		return nil, -1, nil // no account has native state yet
	}
	if err != nil {
		return nil, -1, err
	}
	if _, err := k.self(state); err != nil {
		_ = unix.Close(state)
		return nil, -1, err
	}
	accounts, err := k.dirNames(state)
	if err != nil {
		_ = unix.Close(state)
		return nil, -1, err
	}
	var out []dataLeafRef
	var failed error
	for _, account := range accounts {
		if layout.ValidateName("account", account) != nil {
			continue // not an account; its bytes stay in the remainder
		}
		agents, err := k.subdirs(state, account)
		for _, agent := range agents {
			if layout.ValidateName("agent", agent) == nil {
				out = append(out, dataLeafRef{account, agent})
			}
		}
		if k.ctx.Err() != nil {
			return out, state, k.ctx.Err()
		}
		if err != nil {
			failed = err
		}
	}
	return out, state, failed
}

// leaf measures one account/agent directory. gone reports that it was
// removed after it was listed.
func (k *dataWalker) leaf(state int, ref dataLeafRef) (w dataWalk, gone bool, err error) {
	account, err := k.open(state, ref.account)
	if errors.Is(err, unix.ENOENT) {
		return nil, true, nil
	}
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = unix.Close(account) }()
	st, err := k.stat(account, ref.agent, 0)
	switch {
	case errors.Is(err, unix.ENOENT):
		return nil, true, nil
	case err != nil:
		return nil, false, err
	case !isDir(st):
		return nil, false, errDataChanged
	}
	w = dataWalk{}
	return w, false, k.entry(account, ref.agent, st, w, true)
}

// declarationTrees measures the space declaration and the box and account
// declaration trees; their enclosing directory stays in the remainder.
func (k *dataWalker) declarationTrees(disk int, config string, names []string) (dataWalk, error) {
	fd, err := k.open(disk, config)
	if err != nil {
		return nil, err
	}
	defer func() { _ = unix.Close(fd) }()
	if _, err := k.self(fd); err != nil {
		return nil, err
	}
	w := dataWalk{}
	for _, n := range names {
		if err := k.tree(fd, n, w); err != nil {
			return nil, err
		}
	}
	return w, nil
}

// sortDataLeaves puts the largest first, then unmeasured rows; ties use the
// displayed name.
func sortDataLeaves(leaves []dataStorageLeaf) {
	slices.SortStableFunc(leaves, func(a, b dataStorageLeaf) int {
		switch {
		case a.Bytes == nil && b.Bytes != nil:
			return 1
		case a.Bytes != nil && b.Bytes == nil:
			return -1
		case a.Bytes != nil && *a.Bytes != *b.Bytes:
			if *a.Bytes > *b.Bytes {
				return -1
			}
			return 1
		}
		return strings.Compare(a.label(), b.label())
	})
}

func collectDataStorage(ctx context.Context, src dataStorageSource, now time.Time) *dataStorageReport {
	ctx, cancel := context.WithTimeout(ctx, spaceStorageTimeout)
	defer cancel()
	r := &dataStorageReport{MeasuredAt: now.UTC(), Accounts: []dataStorageLeaf{}, Errors: []storageError{}}
	fail := func(item string, err error) { r.Errors = append(r.Errors, storageError{item, describeDataError(err)}) }
	withhold := func(reason string) {
		if r.OtherReason == "" {
			r.OtherReason = reason
		}
	}
	if src.setupErr == nil && src.mount == "" {
		src.setupErr = errors.New("data disk mount unknown")
	}
	if src.setupErr != nil {
		fail("data", src.setupErr)
		withhold("the data disk could not be read")
		return r
	}
	if u, err := src.statfs(src.mount); err != nil {
		fail("data", err)
		withhold("the disk's size could not be read")
	} else {
		r.Data = storageDiskOf(u)
	}
	k := &dataWalker{ctx: ctx, statAt: src.statAt, openAt: src.openAt}
	if k.statAt == nil {
		k.statAt = dataStatAt
	}
	if k.openAt == nil {
		k.openAt = dataOpenAt
	}
	disk, err := k.open(unix.AT_FDCWD, src.mount)
	if err != nil {
		fail("data", err)
		withhold("the data disk could not be read")
		return r
	}
	defer func() { _ = unix.Close(disk) }()
	top, err := k.stat(disk, "", unix.AT_EMPTY_PATH)
	if err != nil {
		fail("data", err)
		withhold("the data disk could not be read")
		return r
	}
	k.mnt = top.Mnt_id

	refs, state, err := k.leaves(disk)
	if state >= 0 {
		defer func() { _ = unix.Close(state) }()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		err = errors.New("not every account was listed within the one-minute budget")
	}
	if err != nil {
		fail("accounts", err)
		withhold("not every account could be listed")
	}
	// An inode is credited to the first owner, in this order, whose walk
	// finished; a failed walk claims nothing.
	claimed := map[dataInode]bool{}
	commit := func(w dataWalk) uint64 {
		var n uint64
		for key, size := range w {
			if !claimed[key] {
				claimed[key] = true
				n += size
			}
		}
		return n
	}
	// Each owner, then the declarations, gets a share of what remains, so a
	// slow one leaves time for the rest; one share is kept for the reply.
	pending := len(refs) + 1
	measure := func(walk func() error) error {
		deadline, _ := ctx.Deadline()
		budget := max(time.Duration(0), time.Until(deadline)/time.Duration(pending+1))
		mctx, stop := context.WithTimeout(ctx, budget)
		defer stop()
		pending--
		k.ctx, k.entries = mctx, 0
		if err := mctx.Err(); err != nil {
			return err
		}
		return walk()
	}
	for _, ref := range refs {
		var w dataWalk
		var gone bool
		err := measure(func() (err error) {
			w, gone, err = k.leaf(state, ref)
			return err
		})
		if gone {
			continue
		}
		row := dataStorageLeaf{Account: ref.account, Agent: ref.agent}
		if err != nil {
			row.Reason = describeDataError(err)
			withhold("not every part was measured")
		} else {
			n := commit(w)
			row.Bytes = &n
		}
		r.Accounts = append(r.Accounts, row)
	}
	var decl dataWalk
	if err := measure(func() (err error) {
		decl, err = k.declarationTrees(disk, src.config, src.declarations)
		return err
	}); err != nil {
		fail("declarations", err)
		withhold("not every part was measured")
	} else {
		n := commit(decl)
		r.Declarations = &n
	}
	sortDataLeaves(r.Accounts)
	if r.OtherReason != "" || r.Data == nil {
		return r
	}
	sum := *r.Declarations
	for _, l := range r.Accounts {
		sum += *l.Bytes
	}
	// Files written between the walks and statfs can make the parts exceed
	// what is used; the remainder is then unknown, not zero.
	if sum > r.Data.Used {
		withhold("the disk changed while it was measured")
		return r
	}
	other := r.Data.Used - sum
	r.Other = &other
	return r
}
