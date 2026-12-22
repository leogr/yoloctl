package agentbox

import (
	"context"
	"errors"
	"fmt"
	"path"

	"github.com/leogr/yoloctl/internal/boxcache"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

var ensureCacheDirectory = boxcache.Ensure
var verifyCacheDirectory = boxcache.VerifyExisting
var removeCacheDirectory = boxcache.Remove

// ValidateCacheDeclaration checks only cache-target conflicts, without I/O.
// Existing manifests stay readable for explicit stop/destroy recovery.
func ValidateCacheDeclaration(c *Config) error {
	if c == nil || c.Privileged {
		return nil
	}
	for _, m := range c.Mounts {
		if chatTargetsOverlap(path.Clean(m.Target), boxcache.Target) {
			return fmt.Errorf("mount target %s overlaps the box cache %s; change or remove that mount before creating or recreating the box", m.Target, boxcache.Target)
		}
	}
	return nil
}

func addCacheRunOptions(c *Config, opts *container.RunOptions) error {
	if c.Privileged || !spaceenv.Native() {
		return nil
	}
	if err := spaceenv.RequireSpace(c.Space); err != nil {
		return err
	}
	native := spaceenv.Current()
	return addCacheOptions(c, opts, native.UID, native.GID)
}

func addCacheOptions(c *Config, opts *container.RunOptions, uid, gid int) error {
	if c.Privileged {
		return nil
	}
	if err := ValidateCacheDeclaration(c); err != nil {
		return err
	}
	for _, m := range opts.Mounts {
		if chatTargetsOverlap(path.Clean(m.Destination), boxcache.Target) {
			return errors.New("runtime mount overlaps the box cache " + boxcache.Target)
		}
	}
	source, err := boxcache.Path(c.Name)
	if err != nil {
		return err
	}
	dirs, err := requiredCacheDirectories(c)
	if err != nil {
		return err
	}
	if err := ensureCacheDirectory(c.Name, uid, gid); err != nil {
		return fmt.Errorf("prepare box cache: %w", err)
	}
	if len(dirs) > 0 {
		if err := prepareFeatureCacheDirectories(context.Background(), c.Name, uid, gid, dirs); err != nil {
			return err
		}
	}
	opts.Mounts = append(opts.Mounts, container.Mount{Source: source, Destination: boxcache.Target})
	return nil
}

// CacheBound recognises only this box's read-write controller-derived leaf.
// A legacy container without one is left unchanged and does not need recreate.
func CacheBound(name string, details *container.Details) (bool, error) {
	source, err := boxcache.Path(name)
	if err != nil {
		return false, err
	}
	found := false
	for _, m := range details.Mounts {
		if m.Destination != boxcache.Target {
			continue
		}
		if found || m.Source != source || m.ReadOnly {
			return false, errors.New("box cache bind differs from its controller-owned leaf")
		}
		found = true
	}
	return found, nil
}

// RemoveCacheRuntime runs only after authoritative container removal. It is
// separate from normal stop/restart/recreate, which preserve this directory.
func RemoveCacheRuntime(name string) error {
	if _, err := boxcache.Path(name); err != nil {
		return err
	}
	native := spaceenv.Current()
	if native == nil {
		// Non-native legacy callers never provision these controller roots.
		return nil
	}
	return removeCacheDirectory(name, native.UID, native.GID)
}

// PrepareCacheRuntime verifies retained cache storage before starting a bound
// container. A pre-D1 container is not changed or retrofitted.
func PrepareCacheRuntime(c *Config, details *container.Details) error {
	return prepareOrVerifyCacheRuntime(context.Background(), c, details, true)
}

// VerifyCacheRuntime checks a retained bind before the restart stops its run.
// Missing directories are provisioned by the unchanged start path.
func VerifyCacheRuntime(ctx context.Context, c *Config, details *container.Details) error {
	return prepareOrVerifyCacheRuntime(ctx, c, details, false)
}

func prepareOrVerifyCacheRuntime(ctx context.Context, c *Config, details *container.Details, prepare bool) error {
	if c.Privileged {
		return nil
	}
	bound, err := CacheBound(c.Name, details)
	if err != nil || !bound {
		return err
	}
	native := spaceenv.Current()
	if native == nil {
		return errors.New("box cache preparation requires the native space controller")
	}
	if err := spaceenv.RequireSpace(c.Space); err != nil {
		return err
	}
	dirs, err := requiredCacheDirectories(c)
	if err != nil {
		return err
	}
	leaf, directories := verifyCacheDirectory, verifyFeatureCacheDirectories
	if prepare {
		leaf, directories = ensureCacheDirectory, prepareFeatureCacheDirectories
	}
	if err := leaf(c.Name, native.UID, native.GID); err != nil {
		return err
	}
	if len(dirs) > 0 {
		return directories(ctx, c.Name, native.UID, native.GID, dirs)
	}
	return nil
}

// Check the cache that creation would retain. An explicitly cleared cache
// only needs its leaf verified; its feature directories are being replaced.
func preflightReplacementCache(ctx context.Context, c *Config) error {
	clear := RecreateCacheClearRequested(ctx)
	if !spaceenv.Native() || (c.Privileged && !clear) {
		return nil
	}
	if err := spaceenv.RequireSpace(c.Space); err != nil {
		return err
	}
	native := spaceenv.Current()
	dirs, err := requiredCacheDirectories(c)
	if clear {
		if err == nil {
			err = verifyFeatureCacheDirectories(ctx, c.Name, native.UID, native.GID, nil)
		}
		if err != nil {
			return fmt.Errorf("clear replacement cache: %w", err)
		}
		return nil
	}
	if err != nil {
		return err
	}
	if err := verifyCacheDirectory(c.Name, native.UID, native.GID); err != nil {
		return fmt.Errorf("prepare box cache: %w", err)
	}
	if len(dirs) > 0 {
		return verifyFeatureCacheDirectories(ctx, c.Name, native.UID, native.GID, dirs)
	}
	return nil
}
