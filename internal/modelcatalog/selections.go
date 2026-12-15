package modelcatalog

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"

	digest "github.com/opencontainers/go-digest"
	"golang.org/x/sys/unix"
)

type imageIdentity struct{ image, platform string }

// ImageSelections is the controller's restored index of exact image choices.
// It retains read-only projection inputs so warm allocations reuse the
// catalogs that the controller has already verified.
type ImageSelections struct {
	registry Registry
	mu       sync.RWMutex
	// A present nil value records a completed inspection with no metadata.
	saved map[imageIdentity]*PreparedModels
}

func (r Registry) RestoreSelections(ctx context.Context) *ImageSelections {
	cache := &ImageSelections{registry: r, saved: make(map[imageIdentity]*PreparedModels)}
	files, err := r.imageRecords()
	if err != nil {
		return cache
	}
	tables := make(map[string]*Catalog)
	for _, file := range files {
		if ctx.Err() != nil {
			break
		}
		if !strings.HasSuffix(file.Name(), ".json") {
			continue
		}
		path := filepath.Join(imageDirectory, file.Name())
		entry, err := r.readRecord(path)
		if err != nil || entry.Platform == "" || imageRegistrationPath(entry.Digest, entry.Platform) != path {
			continue
		}
		if _, err := digest.Parse(entry.Digest); err != nil {
			continue
		}
		models := ImageModels{
			CodexVersion: entry.CodexVersion, AgyVersion: entry.AgyVersion,
			CodexSystemRequirements: entry.CodexSystemRequirements,
		}
		if entry.CodexTable != "" {
			table, seen := tables[entry.CodexTable]
			if !seen {
				table, _ = r.LoadCodexTable(entry.CodexTable)
				tables[entry.CodexTable] = table
			}
			if !entry.matchesTable(table) {
				continue // A subsequent preparation can recapture this image.
			}
			models.Codex = table
		}
		cache.saved[imageIdentity{entry.Digest, entry.Platform}] = models.Prepared(entry.Platform)
	}
	return cache
}

func (s *ImageSelections) Lookup(image, platform string) (*PreparedModels, bool) {
	s.mu.RLock()
	selection, ok := s.saved[imageIdentity{image, platform}]
	s.mu.RUnlock()
	if selection == nil {
		return nil, ok
	}
	snapshot := *selection
	return &snapshot, true
}

// LookupRegistration checks the retained record when its in-memory selection
// lacks inputs required by the pinned image.
func (s *ImageSelections) LookupRegistration(image, platform string) (*ImageModels, error) {
	return s.registry.Lookup(image, platform)
}

func (s *ImageSelections) Register(image, platform string, models ImageModels) error {
	if err := s.registry.Save(image, platform, models); err != nil {
		return err
	}
	s.mu.Lock()
	s.saved[imageIdentity{image, platform}] = models.Prepared(platform)
	s.mu.Unlock()
	return nil
}

// imageRecords only lists the registry's fixed cache directory, following
// no symlinks. The records themselves are opened through safepath.
func (r Registry) imageRecords() ([]os.DirEntry, error) {
	const flags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_NOFOLLOW
	fd, err := unix.Open(r.Root, flags, 0)
	if err != nil {
		return nil, err
	}
	for _, name := range []string{registryDirectory, "images"} {
		child, err := unix.Openat(fd, name, flags, 0)
		_ = unix.Close(fd)
		if err != nil {
			return nil, err
		}
		fd = child
	}
	dir := os.NewFile(uintptr(fd), filepath.Join(r.Root, imageDirectory))
	defer func() { _ = dir.Close() }()
	return dir.ReadDir(-1)
}
