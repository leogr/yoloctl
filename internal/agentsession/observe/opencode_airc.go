package observe

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/safepath"
	"golang.org/x/sys/unix"
)

const openCodeAIRCFile = "opencode-airc.json"

// OpenCodeAIRC is the installed plugin's last acknowledged registration. Its contents alone prove neither a live PID nor a route.
type OpenCodeAIRC struct {
	Root      string    `json:"root,omitempty"`
	Directory string    `json:"directory,omitempty"`
	PID       int       `json:"pid,omitempty"`
	Since     time.Time `json:"since,omitzero"`
	State     string    `json:"state"`
}

func ReadOpenCodeAIRC(dir string, generation uint64, uid int) (OpenCodeAIRC, error) {
	if generation == 0 {
		return OpenCodeAIRC{}, ErrUnavailable
	}
	root, err := openRoot(dir)
	if err != nil {
		return OpenCodeAIRC{}, err
	}
	defer func() { _ = unix.Close(root) }()

	raw, info, err := safepath.ReadFileInfo(dir, filepath.Join(genName(generation), openCodeAIRCFile), LineBytes)
	if err != nil {
		return OpenCodeAIRC{}, err
	}
	if !singleOwned(info, uid) || info.Mode().Perm() != 0o600 {
		return OpenCodeAIRC{}, errors.New("the OpenCode listener report is not private")
	}
	return decodeOpenCodeAIRC(raw)
}

// ReadLaunchOpenCodeAIRC reads the same report from the private folder of an
// unmanaged launch. Only a recipe uses it.
func ReadLaunchOpenCodeAIRC(dir, selector string, uid int) (OpenCodeAIRC, error) {
	raw, err := readLaunchFile(dir, selector, openCodeAIRCFile, uid, LineBytes)
	if err != nil {
		return OpenCodeAIRC{}, err
	}
	return decodeOpenCodeAIRC(raw)
}

func decodeOpenCodeAIRC(raw []byte) (c OpenCodeAIRC, err error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return OpenCodeAIRC{}, err
	}
	var extra any
	if dec.Decode(&extra) != io.EOF || !c.valid() {
		return OpenCodeAIRC{}, errors.New("invalid OpenCode listener report")
	}
	return c, nil
}

func (c OpenCodeAIRC) valid() bool {
	switch c.State {
	case "ready":
		return c.Root == "" && c.Directory == "" && c.PID == 0 && c.Since.IsZero()
	case "armed":
		return agentprofile.ValidSessionID(agentprofile.SessionIDFormatOpenCode, c.Root) &&
			path.IsAbs(c.Directory) && !strings.ContainsAny(c.Directory, "\x00\r\n") &&
			c.PID > 0 && !c.Since.IsZero() && StorableTime(c.Since)
	default:
		return false
	}
}
