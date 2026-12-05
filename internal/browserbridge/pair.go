// Package browserbridge selects the two browser peers packaged in the Linux
// companion and identifies the immutable VM directory a box must mount.
package browserbridge

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"
	"sync"
)

const bridgeName = "browser-bridge"
const shimName = "open-url"

type artifact struct {
	Target string `json:"target"`
	Bridge string `json:"bridge_sha256"`
	Shim   string `json:"shim_sha256"`
}

type pair struct {
	identity string
	bridge   []byte
	shim     []byte
	record   []byte
}

var selected = sync.OnceValue(loadPackagedPair)

type selection struct {
	pair pair
	err  error
}

func readPair(files fs.FS, arch string) (pair, error) {
	record, err := fs.ReadFile(files, "embedded/"+arch+"/manifest.json")
	if err != nil {
		return pair{}, errors.New("browser peers unavailable in this companion; install one built with make build")
	}
	info, identity, err := readReceipt(record, arch)
	if err != nil {
		return pair{}, err
	}
	bridge, err := fs.ReadFile(files, "embedded/"+arch+"/"+bridgeName)
	if err != nil {
		return pair{}, err
	}
	shim, err := fs.ReadFile(files, "embedded/"+arch+"/"+shimName)
	if err != nil {
		return pair{}, err
	}
	if len(bridge) == 0 || info.Bridge != digest(bridge) || len(shim) == 0 || info.Shim != digest(shim) {
		return pair{}, errors.New("browser peers differ from their build receipt")
	}
	return pair{identity, bridge, shim, record}, nil
}

func readReceipt(record []byte, arch string) (artifact, string, error) {
	want, ok := map[string]string{"amd64": "x86_64-unknown-linux-musl", "arm64": "aarch64-unknown-linux-musl"}[arch]
	if !ok {
		return artifact{}, "", fmt.Errorf("no browser peers for Linux %s", arch)
	}
	var manifest struct {
		Compiler  string              `json:"compiler"`
		Artifacts map[string]artifact `json:"artifacts"`
	}
	if err := json.Unmarshal(record, &manifest); err != nil {
		return artifact{}, "", fmt.Errorf("decode browser peer receipt: %w", err)
	}
	info := manifest.Artifacts[arch]
	if manifest.Compiler == "" || info.Target != want || !isDigest(info.Bridge) || !isDigest(info.Shim) {
		return artifact{}, "", errors.New("browser peer receipt omits the selected architecture or executable hashes")
	}
	// The receipt covers the complete set. Browser peer compatibility is a
	// separate decision so adding another program can leave both peers usable.
	identity := digest([]byte(arch + "\n" + info.Bridge + "\n" + info.Shim + "\n" + digest(record)))
	return info, identity, nil
}

func (a artifact) matches(p pair) bool {
	return a.Bridge == digest(p.bridge) && a.Shim == digest(p.shim)
}

func digest(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

func isDigest(value string) bool {
	raw, err := hex.DecodeString(value)
	return err == nil && len(raw) == sha256.Size && strings.ToLower(value) == value
}

// IsSource reports whether the path names a digest directory of the
// controller's install root. It does not open or verify the set.
func IsSource(source string) bool {
	name, ok := strings.CutPrefix(source, InstallRoot+"/")
	return ok && isDigest(name)
}

// Source returns the current companion's selected binding source.
func Source() string {
	current := selected()
	if current.err != nil {
		return ""
	}
	return path.Join(InstallRoot, current.pair.identity)
}
