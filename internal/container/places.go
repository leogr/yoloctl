package container

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/leogr/yoloctl/internal/spaceenv"
)

// yoloctl opens a box's shared folder itself, once and below its share, mounts
// what it opened at a place only root reaches, and hands that place to the
// container program. The place is needed until the container runs: a running
// container has its own copy of the mount.

// placesRoot cannot be /run/yoloctl/mounts: that is the socket folder of a box
// named mounts.
const placesRoot = spaceenv.RunRoot + "/mounts"

// Place is where an opened folder of a box is mounted for its container.
type Place struct {
	// Folder is the folder's name, its path on the computer. The container's
	// labels record it, see Place.labels.
	Folder string
	box    string
	number int
}

const mountLabel = "yoloctl.mount."

func (p Place) path() string { return filepath.Join(placesRoot, p.box, strconv.Itoa(p.number)) }

// labels are the two labels that record the folder's name, each with half of
// it: a label holds 4096 bytes. The name is encoded, because the engine's list
// of containers joins the labels with commas.
func (p Place) labels() []string {
	name := base64.RawURLEncoding.EncodeToString([]byte(p.Folder))
	first, second := p.labelKeys()
	return []string{first + "=" + name[:len(name)/2], second + "=" + name[len(name)/2:]}
}

func (p Place) labelKeys() (first, second string) {
	key := mountLabel + strconv.Itoa(p.number)
	return key + ".a", key + ".b"
}

// recordedPlace returns the place that a container's mount came from. It is nil
// when the source is none, or one whose folder has no record.
func recordedPlace(source string, labels map[string]string) *Place {
	rest, ok := strings.CutPrefix(source, placesRoot+"/")
	if !ok {
		return nil
	}
	box, last, _ := strings.Cut(rest, "/")
	number, err := strconv.Atoi(last)
	p := Place{box: box, number: number}
	first, second := p.labelKeys()
	a, b := labels[first], labels[second]
	name, invalid := base64.RawURLEncoding.DecodeString(a + b)
	p.Folder = string(name)
	if err != nil || p.path() != source || a == "" || b == "" || invalid != nil || !filepath.IsAbs(p.Folder) || filepath.Clean(p.Folder) != p.Folder {
		return nil
	}
	return &p
}

// places lists the container's recorded places. One created before them has none.
func (d *Details) places() []Place {
	var places []Place
	for _, m := range d.Mounts {
		if m.place != nil {
			places = append(places, *m.place)
		}
	}
	return places
}

// MountAt returns the mount that holds path of the container, or nil.
func (d *Details) MountAt(path string) *DetailMount {
	var found *DetailMount
	path = filepath.Clean("/" + path)
	for i := range d.Mounts {
		m := &d.Mounts[i]
		target := filepath.Clean(m.Destination)
		if (path == target || strings.HasPrefix(path, strings.TrimSuffix(target, "/")+"/")) && (found == nil || len(target) > len(filepath.Clean(found.Destination))) {
			found = m
		}
	}
	return found
}

// Opening a share and mounting need the space's VM. Tests replace these.
var (
	CheckFolderFn = checkFolder
	MakeFolderFn  = makeFolder
	ReadFileFn    = readFile
	MountPlacesFn = mountPlaces
	ClearPlacesFn = clearPlaces
	ownMounts     = withOwnMounts
)

type outlivesClientKey struct{}

// OutlivesClient marks a setup that goes on after its client is gone, so that
// nobody can end it. One opening is then repeated until the fail-safe.
func OutlivesClient(ctx context.Context) context.Context {
	return context.WithValue(ctx, outlivesClientKey{}, true)
}

// A test shortens it.
var openingFailSafe = 2 * time.Minute

var errStillDisturbed = errors.New("files in the space were still being renamed after two minutes. Try again")

// withPlaces runs start while places, all of one box, are mounted. The box's
// lock keeps two starts of one box apart.
func (c *Client) withPlaces(ctx context.Context, places []Place, start func() error) error {
	if len(places) == 0 {
		return start()
	}
	box := places[0].box
	defer func() {
		// What stays is reachable by root only, and the box's next start clears it.
		if err := ClearPlacesFn(box); err != nil {
			slog.Warn(fmt.Sprintf("box %s: its folders' mounts for the start were not cleared: %v", box, err), slog.String("actor", "box"))
		}
	}()
	if err := MountPlacesFn(ctx, c.env, places, nil); err != nil {
		return RefuseFolder(err, c.env, box, "folder")
	}
	return start()
}

// FolderError is a box's shared folder, or file, that yoloctl does not take.
type FolderError struct {
	Space, Box string
	// Path is what is gone, or with NotLive the folder that was asked for. With
	// File, a file lies there.
	Path string
	File bool
	// Link leads out of Share, to Target.
	Link, Target, Share string
	// NotLive says that Share is not mounted in the VM. Label is what Path is
	// to the box.
	NotLive bool
	Label   string
}

func (e *FolderError) Error() string {
	if e.NotLive {
		return fmt.Sprintf(
			"%s (%s) is shared with space %s, but the shared folder %s isn't in the VM. Check that %s is a real folder on this computer, then restart the space: yoloctl space stop %s && yoloctl space start %s",
			e.Label, e.Path, e.Space, e.Share, e.Share, e.Space, e.Space)
	}
	moved := fmt.Sprintf("\n  If you moved the project and the box still has the old path saved, update it for the next start with: yoloctl box edit %s --space %s", e.Box, e.Space)
	if e.Link != "" {
		return fmt.Sprintf("box %s: the symlink %s points to %q. yoloctl follows only relative symlinks that stay inside the shared folder %s. Put the folder back in its place.%s",
			e.Box, e.Link, e.Target, e.Share, moved)
	}
	// The VM keeps the folder that a share had at the space's start, and can't
	// see that the computer has another one there now.
	return fmt.Sprintf("box %[1]s: %[2]q is unavailable in space %[3]s. Check that it's in place on the computer.%[4]s"+
		"\n  If you replaced or restored the shared folder itself while the space was running, restart the space on the computer when it's safe to stop all its boxes: yoloctl space stop %[3]s && yoloctl space start %[3]s",
		e.Box, e.Path, e.Space, moved)
}

// RefuseFolder completes a FolderError in err: whose folder it is, and what the
// folder is to that box.
func RefuseFolder(err error, space, box, label string) error {
	var refused *FolderError
	if errors.As(err, &refused) {
		refused.Space, refused.Box, refused.Label = space, box, label
	}
	return err
}
