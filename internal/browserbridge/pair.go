// Package browserbridge selects the box programs packaged in the Linux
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
	"slices"
	"strings"
	"sync"

	"github.com/leogr/yoloctl/internal/vmwire"
)

const bridgeName = "browser-bridge"
const shimName = "open-url"
const relayName = "chat-artifact-relay"
const imageName = "image-paste"
const agyName = "agy-launch"
const chatLaunchName = "chat-client-launch"

// TeamToolName is the standalone ticket and board program.
const TeamToolName = "yolo-team"

// NativeReleaseInstallName is the native updater in the mounted program set.
const NativeReleaseInstallName = "native-release-install"

// ObserveName is the agent reporter. Each observe feature links its own
// entry points under /usr/local/libexec/yoloctl to it.
const ObserveName = "agent-observe"

type artifact struct {
	Target        string `json:"target"`
	Bridge        string `json:"bridge_sha256"`
	Shim          string `json:"shim_sha256"`
	Relay         string `json:"chat_artifact_relay_sha256,omitempty"`
	RelayMaxBytes int    `json:"chat_artifact_relay_max_bytes,omitempty"`
	ImagePaste    string `json:"image_paste_sha256,omitempty"`
	// Observe is absent from a set published before the reporter joined it.
	Observe              string `json:"observe_sha256,omitempty"`
	CodexResumeListener  bool   `json:"codex_resume_listener,omitempty"`
	AgyLaunch            string `json:"agy_launch_sha256,omitempty"`
	ChatClientLaunch     string `json:"chat_client_launch_sha256,omitempty"`
	TeamTool             string `json:"yolo_team_sha256,omitempty"`
	NativeReleaseInstall string `json:"native_release_install_sha256,omitempty"`
}

type pair struct {
	identity             string
	bridge               []byte
	shim                 []byte
	image                []byte
	relay                []byte
	observe              []byte
	agy                  []byte
	chatLaunch           []byte
	teamTool             []byte
	nativeReleaseInstall []byte
	record               []byte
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
	// The current companion always packages the reporter.
	observe, err := fs.ReadFile(files, "embedded/"+arch+"/"+ObserveName)
	if err != nil {
		return pair{}, err
	}
	if !isDigest(info.Observe) || len(observe) == 0 || info.Observe != digest(observe) {
		return pair{}, errors.New("the agent reporter differs from its build receipt")
	}
	agy, err := fs.ReadFile(files, "embedded/"+arch+"/"+agyName)
	if err != nil {
		return pair{}, err
	}
	if len(agy) == 0 || info.AgyLaunch != digest(agy) {
		return pair{}, errors.New("agy launcher differs from its build receipt")
	}
	chatLaunch, err := fs.ReadFile(files, "embedded/"+arch+"/"+chatLaunchName)
	if err != nil {
		return pair{}, err
	}
	if len(chatLaunch) == 0 || info.ChatClientLaunch != digest(chatLaunch) {
		return pair{}, errors.New("chat client launcher differs from its build receipt")
	}
	installer, err := fs.ReadFile(files, "embedded/"+arch+"/"+NativeReleaseInstallName)
	if err != nil {
		return pair{}, err
	}
	if len(installer) == 0 || info.NativeReleaseInstall != digest(installer) {
		return pair{}, errors.New("native release installer differs from its build receipt")
	}
	relay, err := fs.ReadFile(files, "embedded/"+arch+"/"+relayName)
	if err != nil {
		return pair{}, err
	}
	if len(relay) == 0 || info.Relay != digest(relay) {
		return pair{}, errors.New("chat artifact relay differs from its build receipt")
	}
	teamTool, err := fs.ReadFile(files, "embedded/"+arch+"/"+TeamToolName)
	if err != nil {
		return pair{}, err
	}
	if len(teamTool) == 0 || info.TeamTool != digest(teamTool) {
		return pair{}, errors.New("yolo-team differs from its build receipt")
	}
	result := pair{teamTool: teamTool, identity: identity, bridge: bridge, shim: shim, observe: observe, agy: agy, chatLaunch: chatLaunch, relay: relay, nativeReleaseInstall: installer, record: record}
	if info.ImagePaste != "" {
		result.image, err = fs.ReadFile(files, "embedded/"+arch+"/"+imageName)
		if err != nil {
			return pair{}, err
		}
		if !info.matchesImage(result) {
			return pair{}, errors.New("image-paste helper differs from its build receipt")
		}
	}
	return result, nil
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
	if manifest.Compiler == "" || info.Target != want || !isDigest(info.Bridge) || !isDigest(info.Shim) ||
		info.Observe != "" && !isDigest(info.Observe) {
		return artifact{}, "", errors.New("browser peer receipt omits the selected architecture or executable hashes")
	}
	if info.CodexResumeListener && info.Observe == "" {
		return artifact{}, "", errors.New("box program receipt has no reporter for the Codex resume listener")
	}
	if info.NativeReleaseInstall != "" && !isDigest(info.NativeReleaseInstall) {
		return artifact{}, "", errors.New("box program receipt has an invalid native release installer hash")
	}
	if info.AgyLaunch != "" && !isDigest(info.AgyLaunch) {
		return artifact{}, "", errors.New("box program receipt has an invalid agy launcher hash")
	}
	if info.ChatClientLaunch != "" && !isDigest(info.ChatClientLaunch) {
		return artifact{}, "", errors.New("box program receipt has an invalid chat client launcher hash")
	}
	if info.TeamTool != "" && !isDigest(info.TeamTool) {
		return artifact{}, "", errors.New("box program receipt has an invalid yolo-team hash")
	}
	if info.Relay != "" && !isDigest(info.Relay) {
		return artifact{}, "", errors.New("invalid chat artifact relay hash")
	}
	if info.RelayMaxBytes != 0 && (info.Relay == "" || info.RelayMaxBytes != vmwire.ChatArtifactLimit) {
		return artifact{}, "", errors.New("invalid chat artifact relay read limit")
	}
	if info.ImagePaste != "" && !isDigest(info.ImagePaste) {
		return artifact{}, "", errors.New("box program receipt has an invalid image-paste hash")
	}
	// The receipt covers the complete set. Browser peer compatibility is a
	// separate decision so adding another program can leave both peers usable.
	identity := digest([]byte(arch + "\n" + info.Bridge + "\n" + info.Shim + "\n" + digest(record)))
	return info, identity, nil
}

func (a artifact) matches(p pair) bool {
	return a.Bridge == digest(p.bridge) && a.Shim == digest(p.shim)
}

func (a artifact) matchesImage(p pair) bool {
	return len(p.image) != 0 && a.ImagePaste == digest(p.image)
}

func digest(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

func isDigest(value string) bool {
	raw, err := hex.DecodeString(value)
	return err == nil && len(raw) == sha256.Size && strings.ToLower(value) == value
}

// DamagedCurrentSet is what the installer's checks observed wrong in this VM's
// copy of the box programs: this build's set is there and its folder, a member
// or its receipt is wrong, or a folder of the install path is not a folder or
// has an untrusted owner or writer. A published set is never replaced, because
// other containers may use it, so no box command puts it right. A new VM root
// disk has neither; its next box start installs the set. An absent folder,
// which the installer makes, and a read that failed are not damage.
type DamagedCurrentSet struct{ Err error }

func (e DamagedCurrentSet) Error() string { return e.Err.Error() }
func (e DamagedCurrentSet) Unwrap() error { return e.Err }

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

// NativeReleaseInstaller returns the current companion's verified build-context bytes.
func NativeReleaseInstaller() ([]byte, error) {
	current := selected()
	if current.err != nil {
		return nil, current.err
	}
	return slices.Clone(current.pair.nativeReleaseInstall), nil
}

// NativeReleaseInstallerFor returns the current companion's verified installer
// when it is the one a recipe names. The recipe's preparer and the controller
// run the same build, so a difference means yoloctl changed in between.
func NativeReleaseInstallerFor(want string) ([]byte, error) {
	installer, err := NativeReleaseInstaller()
	if err != nil {
		return nil, err
	}
	return namedInstaller(installer, want)
}

func namedInstaller(installer []byte, want string) ([]byte, error) {
	if got := digest(installer); got != want {
		return nil, fmt.Errorf("yoloctl's box programs changed while this image was prepared (native release installer %s, now %s); run the command again", want, got)
	}
	return installer, nil
}

// NativeReleaseInstallerDigest identifies the bytes selected for the image build.
func NativeReleaseInstallerDigest() string {
	current := selected()
	if current.err != nil {
		return "unavailable"
	}
	return digest(current.pair.nativeReleaseInstall)
}
