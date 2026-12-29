// Package spaceenv carries the trusted, process-local VM execution context.
// Only controller infrastructure installs it. Box clients never configure
// native execution; they communicate with their provisioned endpoint instead.
package spaceenv

import (
	"errors"
	"fmt"
	"net/netip"
	"os"
	"sync/atomic"

	"github.com/leogr/yoloctl/internal/vmapi"
)

const (
	ContextPath = "/etc/yoloctl/controller.json"
	CatalogRoot = "/etc/yoloctl/catalogs"
	RunRoot     = "/run/yoloctl/controller"
	ContextEnv  = "YOLOCTL_CONTROLLER_CONTEXT"
)

type Mount struct {
	Source   string `json:"source"`
	Writable bool   `json:"writable"`
}

// Context contains host-owned boot inputs, never credentials or user-supplied
// operator identity. Configuration is immutable for the lifetime of a worker.
type Context struct {
	ServiceManager string  `json:"service_manager,omitempty"`
	Schema         int     `json:"schema"`
	Space          string  `json:"space"`
	DiskID         string  `json:"disk_id"`
	DiskUUID       string  `json:"disk_uuid"`
	DiskMount      string  `json:"disk_mount"`
	ConfigDir      string  `json:"config_dir"`
	CatalogDir     string  `json:"catalog_dir"`
	HostConfigRoot string  `json:"host_config_root"`
	UID            int     `json:"uid"`
	GID            int     `json:"gid"`
	Mounts         []Mount `json:"mounts"`
	Bundle         string  `json:"bundle"`
	Generation     string  `json:"generation"`
	// ImageLayerCompression is the host-chosen compression of newly written
	// private image layers: empty (uncompressed) or "gzip".
	ImageLayerCompression string `json:"image_layer_compression,omitempty"`
}

// ResolverSource is installed with the native context. Its zero value reads
// verified guest files on each call, including the recheck before activation.
type ResolverSource struct {
	fixed netip.Addr
}

func (s ResolverSource) Read(verifiedFiles func() ([]netip.Addr, error)) ([]netip.Addr, error) {
	if s.fixed.IsValid() {
		return []netip.Addr{s.fixed}, nil
	}
	return verifiedFiles()
}

// Keep runtime inputs out of the saved schema and publish them together.
type nativeContext struct {
	context   Context
	resolvers ResolverSource
}

var current atomic.Pointer[nativeContext]
var catalogSnapshot atomic.Pointer[string]

func Current() *Context {
	if c := current.Load(); c != nil {
		return &c.context
	}
	return nil
}

func Native() bool { return current.Load() != nil }

func NativeResolvers() (ResolverSource, bool) {
	if c := current.Load(); c != nil {
		return c.resolvers, true
	}
	return ResolverSource{}, false
}

func CatalogDirectory() string {
	if snapshot := catalogSnapshot.Load(); snapshot != nil {
		return *snapshot
	}
	if c := Current(); c != nil {
		return c.CatalogDir
	}
	return ""
}

// UseCatalogSnapshot is called by a trusted worker after copying the catalog
// inputs. It is never selected from client argv or environment.
func UseCatalogSnapshot(path string) { catalogSnapshot.Store(&path) }

// Configure is called once by a trusted controller/worker entry point, after
// validating the root-owned bootstrap. Disk verification follows before any
// declaration or runtime operation. No environment variable
// by itself changes layout or runtime behavior.
func Configure(c Context) error {
	if current.Load() != nil {
		return errors.New("VM execution context already configured")
	}
	if err := c.Validate(); err != nil {
		return err
	}
	c.Mounts = append([]Mount(nil), c.Mounts...)
	native := &nativeContext{context: c}
	// Schema 1 encodes only these two combinations. Decode once, without
	// reading the guest's resolver files or changing the saved context.
	if c.ServiceManager == "microvm" {
		native.resolvers.fixed = netip.MustParseAddr("192.168.127.1")
	}
	if !current.CompareAndSwap(nil, native) {
		return errors.New("VM execution context already configured")
	}
	return nil
}

// GuestPath returns where name, a path on the computer, lies in this VM, or ""
// when no share covers it.
func (c *Context) GuestPath(name string) string {
	shares := make([]string, len(c.Mounts))
	for i, m := range c.Mounts {
		shares[i] = m.Source
	}
	return vmapi.GuestPath(shares, name)
}

func RequireSpace(space string) error {
	if c := Current(); c != nil && c.Space != space {
		return fmt.Errorf("controller is scoped to space %q, not %q", c.Space, space)
	}
	return nil
}

func Identity() (int, int) {
	if c := Current(); c != nil {
		return c.UID, c.GID
	}
	return os.Getuid(), os.Getgid()
}
