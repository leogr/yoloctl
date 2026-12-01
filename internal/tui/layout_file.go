package tui

import (
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/leogr/yoloctl/internal/atomicfile"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/strictyaml"
	"github.com/leogr/yoloctl/internal/tui/panes"
)

// A space's saved layout: its tabs and splits, and per pane the action its
// button would run once it ends (today's Re-attach or Reopen) and the view
// key that action shows. Nothing else is kept: no scrollback, drafts, zoom
// or finite commands. The file is bound to the space's data disk.
const layoutFileVersion = 1

type savedLayout struct {
	Version int    `yaml:"version"`
	Space   string `yaml:"space"`
	// Name is a named layout's name as shown; the unnamed layout has none,
	// so its file is what it was before named layouts.
	Name   string     `yaml:"name,omitempty"`
	DiskID string     `yaml:"disk_id"`
	Saved  time.Time  `yaml:"saved"`
	Shown  int        `yaml:"shown"`
	Tabs   []savedTab `yaml:"tabs"`
}

type savedTab struct {
	Root *savedNode `yaml:"root"`
}

// savedNode is a split (Split, Ratio, A and B) or a leaf (Open, View).
type savedNode struct {
	Split string     `yaml:"split,omitempty"` // "left-right" or "top-bottom"
	Ratio float64    `yaml:"ratio,omitempty"`
	A     *savedNode `yaml:"a,omitempty"`
	B     *savedNode `yaml:"b,omitempty"`
	Focus bool       `yaml:"focus,omitempty"`
	Open  []string   `yaml:"open,omitempty"`
	View  *savedView `yaml:"view,omitempty"`
}

// savedView is the leaf's view key, checked again against Open on load.
type savedView struct {
	Kind    string `yaml:"kind"`
	Space   string `yaml:"space,omitempty"`
	Box     string `yaml:"box,omitempty"`
	Flags   string `yaml:"flags,omitempty"`
	Path    string `yaml:"path,omitempty"`
	Root    string `yaml:"root,omitempty"`
	NavRoot string `yaml:"nav_root,omitempty"`
	Host    bool   `yaml:"host,omitempty"`
	Text    string `yaml:"text,omitempty"`
}

func savedViewOf(k viewKey) *savedView {
	return &savedView{Kind: k.kind, Space: k.space, Box: k.box, Flags: k.flags, Path: k.path, Root: k.root, NavRoot: k.navRoot, Host: k.host, Text: k.text}
}

func (v *savedView) matches(k viewKey) bool {
	return v != nil && *v == *savedViewOf(k)
}

// layoutFilePath is <config root>/tui/layouts/<space>-<disk>.yaml, built
// here from the config root as it is. Each data disk has its own file, so a
// window still on a destroyed space's disk can never write over the layout
// of the space created again in its place.
func layoutFilePath(space, diskID string) (string, error) {
	if err := layout.ValidateExistingSpaceName(space); err != nil {
		return "", err
	}
	// The host bootstrap's own disk ID grammar: 32 hexadecimal digits.
	if id, err := hex.DecodeString(diskID); err != nil || len(id) != 16 {
		return "", errors.New("disk_id must be a 32-character hexadecimal identity")
	}
	root, err := layout.ConfigRoot()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "tui", "layouts", space+"-"+diskID+".yaml"), nil
}

// spaceDiskID is the space's data disk identity from its host bootstrap.
var spaceDiskID = func(space string) (string, error) {
	b, err := spaceconfig.LoadBootstrap(space)
	if err != nil {
		return "", err
	}
	return b.DiskID, nil
}

// writeLayoutFile replaces the space's layout atomically: the file is
// owner-only, its directory too. A named layout goes to its own file.
func writeLayoutFile(l savedLayout) error {
	if l.Name != "" {
		return writeNamedLayout(l)
	}
	path, err := layoutFilePath(l.Space, l.DiskID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	raw, err := strictyaml.Marshal(l)
	if err != nil {
		return err
	}
	return atomicfile.Write(path, raw, 0o600)
}

// readLayoutFile loads the space's saved layout. A missing file, or one for
// another disk (the space was destroyed and created again), is none.
func readLayoutFile(space, diskID string) (*savedLayout, error) {
	path, err := layoutFilePath(space, diskID)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var l savedLayout
	if err := strictyaml.Decode(raw, &l); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if l.Version != layoutFileVersion || l.Space != space {
		return nil, fmt.Errorf("%s: not a version %d %s of space %s", path, layoutFileVersion, viewNoun(), space)
	}
	if l.DiskID != diskID {
		return nil, nil
	}
	return &l, nil
}

// savedOpener is the action a pane's button would run once it ends, kept
// only when a restore in space would accept it: the one decision behind the
// switch dialog's count, the save and the restore.
func savedOpener(p *panes.Pane, space string) ([]string, bool) {
	if p == nil || p.Empty() {
		return nil, false
	}
	action, ok := viewActionForPane(p)
	if !ok || len(action.args) == 0 || checkOpener(action.args, savedViewOf(openerViewKey(action.args)), space) != nil {
		return nil, false
	}
	return slices.Clone(action.args), true
}

// checkOpener accepts a saved line only if today's button would run it as
// it is, for this space, and its view key is the saved one. An attach must
// parse with the flags the TUI knows; finite commands never pass.
func checkOpener(open []string, view *savedView, space string) error {
	p := &panes.Pane{Args: open, Command: "yoloctl " + strings.Join(open, " ")}
	action, ok := viewActionForPane(p)
	if !ok || !slices.Equal(action.args, open) {
		return errors.New("not a view its button reopens")
	}
	if _, _, isAttach := reattachArgs(open); isAttach {
		if _, ok := attachViewKey(open); !ok {
			return errors.New("an attach with flags this TUI does not know")
		}
	}
	if v, ok := parseReopenView(open); !ok || !v.host && v.space != space {
		return errors.New("names another space")
	}
	if !view.matches(openerViewKey(open)) {
		return errors.New("its view does not match its command")
	}
	return nil
}
