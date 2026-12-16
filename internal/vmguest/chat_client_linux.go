//go:build linux && (amd64 || arm64)

package vmguest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/vmwire"
	"github.com/pelletier/go-toml/v2"
	"golang.org/x/sys/unix"
)

var chatClientProjection = [...]chatSandboxMount{
	{chatSandboxProgram, unix.MS_RDONLY, true},
	{managedchat.HumanMount, unix.MS_RDONLY | unix.MS_NOEXEC, false},
	{managedchat.EndpointMount, unix.MS_RDONLY | unix.MS_NOEXEC, false},
}

const chatPublishedConfig = managedchat.HumanMount + "/client.toml"

func prepareChatClient(ctx context.Context, boot vmwire.Boot, req vmwire.ChatClientRequest) (*exec.Cmd, func(), func(), error) {
	store := managedchat.Store{Disk: layout.AccountDiskMount(req.DiskID), DiskID: req.DiskID, UID: boot.UID, GID: boot.GID}
	room, err := store.ReadManifestSnapshot()
	if err != nil {
		return nil, nil, nil, err
	}
	if room.ID != req.RoomID || !room.Backend.IsService() || !room.Prepared || !room.RuntimeEnabled {
		return nil, nil, nil, errors.New("chat client has no prepared service room")
	}
	if err := store.Verify(room); err != nil {
		return nil, nil, nil, err
	}
	human, err := layout.ChatMemberRelative(room.ID, room.Human.ID)
	if err != nil {
		return nil, nil, nil, err
	}
	endpoints, err := layout.ChatEndpointDir(room.ID)
	if err != nil {
		return nil, nil, nil, err
	}
	account, err := managedchat.AuthAccount(room.Human.ID)
	if err != nil {
		return nil, nil, nil, err
	}
	paths := []string{vmwire.GuestAIRCClient, filepath.Join(store.Disk, human), endpoints}
	sources := make([]*os.File, 0, len(paths))
	defer func() { closeChatFiles(sources) }()
	for i, path := range paths {
		source, err := openChatProjection(path, i != 0)
		if err != nil {
			return nil, nil, nil, err
		}
		sources = append(sources, source)
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return nil, nil, nil, err
	}
	mounts, err := cloneChatProjections(sources, chatClientProjection[:])
	if err != nil {
		return nil, nil, nil, err
	}
	root, err := os.MkdirTemp(filepath.Dir(vmwire.GuestControl), "chat-client-")
	if err != nil {
		closeChatFiles(mounts)
		return nil, nil, nil, err
	}
	args := []string{chatClientChild, strconv.Itoa(boot.UID), strconv.Itoa(boot.GID), account, string(raw)}
	cmd := chatSandboxCommand(ctx, root, "/proc/self/exe", args, mounts)
	return cmd, func() { closeChatFiles(mounts) }, func() { _ = os.Remove(root) }, nil
}

func runChatClientChild(args []string) error {
	if len(args) != 4 || os.Getppid() != 0 {
		return errors.New("invalid chat client child invocation")
	}
	uid, uidErr := strconv.Atoi(args[0])
	gid, gidErr := strconv.Atoi(args[1])
	if uidErr != nil || gidErr != nil || uid <= 0 || gid <= 0 {
		return errors.New("invalid chat client credentials")
	}
	req, err := parseChatClient([]byte(args[3]))
	if err != nil {
		return err
	}
	if err := enterChatSandbox(uid, gid, chatClientProjection[:]); err != nil {
		return err
	}
	argv, err := chatClientArgv(req, args[2])
	if err != nil {
		return err
	}
	if req.Operation == vmwire.ChatClientDownload || req.Operation == vmwire.ChatClientExportDownload {
		return downloadChatArtifact(req)
	}
	return unix.Exec(chatSandboxProgram, append([]string{chatSandboxProgram}, argv...), os.Environ())
}

type serviceChatConfig struct {
	Unix         string   `toml:"unix"`
	ArtifactUnix string   `toml:"artifact_unix"`
	Account      string   `toml:"account"`
	Nick         string   `toml:"nick"`
	TokenFile    string   `toml:"token_file"`
	Channels     []string `toml:"channels"`
	Regain       bool     `toml:"regain,omitempty"`
}

func parsePublishedChatConfig(raw []byte, account string) (serviceChatConfig, error) {
	var c serviceChatConfig
	d := toml.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&c); err != nil || c.Unix != managedchat.EndpointMount+"/irc.sock" ||
		c.ArtifactUnix != managedchat.EndpointMount+"/artifacts.sock" || c.Account != account ||
		c.TokenFile != "token" || c.Regain || managedchat.ValidateNickname(c.Nick) != nil {
		return serviceChatConfig{}, errors.New("invalid published human chat configuration")
	}
	return c, nil
}

func privateChatStreamConfig(c serviceChatConfig, req vmwire.ChatClientRequest) ([]byte, error) {
	c.Nick, c.Regain = req.Nick, req.TakeOver
	c.TokenFile = managedchat.HumanMount + "/token"
	return toml.Marshal(c)
}

func chatClientArgv(req vmwire.ChatClientRequest, account string) ([]string, error) {
	if req.Operation == vmwire.ChatClientFeatures {
		return []string{"features"}, nil
	}
	raw, err := readChatClientFile(chatPublishedConfig, 64<<10)
	if err != nil {
		return nil, errors.New("published human chat configuration is unavailable")
	}
	c, err := parsePublishedChatConfig(raw, account)
	if err != nil {
		return nil, err
	}
	switch req.Operation {
	case vmwire.ChatClientStream:
		raw, err := privateChatStreamConfig(c, req)
		if err != nil {
			return nil, err
		}
		// This path exists only inside this launch's private tmpfs. It
		// disappears with the client, including on cancellation or kill.
		const privateConfig = "/tmp/client.toml"
		if err := os.WriteFile(privateConfig, raw, 0o600); err != nil {
			return nil, errors.New("cannot write private human chat configuration")
		}
		return chatStreamArgv(privateConfig, req.SystemMessages), nil
	case vmwire.ChatClientUpload:
		return chatUploadArgv(chatPublishedConfig, req.Channel, req.Name, *req.Bytes, req.SHA256), nil
	case vmwire.ChatClientDownload, vmwire.ChatClientExportDownload:
		return nil, nil // the fixed reader stages and verifies its own file
	default:
		return nil, errors.New("unknown chat client operation")
	}
}

// chatUploadArgv stages one image, checked against its expected size and
// digest before AIRC sends it, and asks for a typed failure report.
func chatUploadArgv(config, channel, name string, size int64, sha256 string) []string {
	return []string{"artifact", "upload", "--config", config, "--channel", channel, "--name", name, "--stdin", "--stage",
		"--expect-bytes", strconv.FormatInt(size, 10), "--expect-sha256", sha256, "--report-failure"}
}

// chatStreamArgv is the stream's fixed AIRC arguments. The client opts in to
// typed SYSTEM records only when the request asks: an older controller's
// request never does, and its reader refuses such records. The guest's
// client is this build's pinned AIRC (the Firecracker image's, or the Lima
// profile's, which a launch requires to match the pin), which reads them.
func chatStreamArgv(config string, system bool) []string {
	argv := []string{"--config", config, "--jsonl", "2"}
	if system {
		argv = append(argv, "--system-messages")
	}
	return argv
}

func readChatClientFile(path string, limit int64) ([]byte, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	defer func() { _ = f.Close() }()
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return nil, err
	}
	if st.Mode != unix.S_IFREG|0o600 || st.Uid != uint32(os.Getuid()) || st.Size > limit {
		return nil, errors.New("unexpected private chat file")
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(data)) > limit {
		return nil, errors.New("private chat file exceeds its bound")
	}
	return data, err
}

type boundedChatClientOutput struct {
	buffer bytes.Buffer
}

func (b *boundedChatClientOutput) Write(p []byte) (int, error) {
	if len(p) > 8192-b.buffer.Len() {
		return 0, errors.New("chat artifact reply exceeds its bound")
	}
	return b.buffer.Write(p)
}

func downloadChatArtifact(req vmwire.ChatClientRequest) error {
	if err := unix.Setrlimit(unix.RLIMIT_FSIZE, &unix.Rlimit{Cur: vmwire.ChatArtifactLimit, Max: vmwire.ChatArtifactLimit}); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		var b [1]byte
		_, _ = os.Stdin.Read(b[:])
		cancel()
	}()

	return runChatDownload(ctx, req, chatSandboxProgram, chatPublishedConfig, "/tmp/artifact", os.Stdout)
}

// Inside the admitted client sandbox these paths name the mounted AIRC
// binary, the selected human's config and the launch's own private tmpfs.
func runChatDownload(ctx context.Context, req vmwire.ChatClientRequest, client, config, path string, out *os.File) error {
	download, stop := context.WithTimeout(ctx, guestWaitTimeout)
	defer stop()
	argv := []string{"artifact", "download", "--config", config, req.Artifact, path}
	if req.Operation == vmwire.ChatClientExportDownload {
		argv = append(argv, "--report-unavailable")
	}
	cmd := exec.CommandContext(download, client, argv...)
	// os/exec otherwise opens /dev/null, which is outside this mount root.
	input, closeInput, err := os.Pipe()
	if err != nil {
		return err
	}
	defer func() { _ = input.Close() }()
	_ = closeInput.Close()
	var reply, stderr boundedChatClientOutput
	cmd.Stdin, cmd.Stdout, cmd.Stderr = input, &reply, &stderr
	cmd.WaitDelay = guestWaitTimeout
	if err := cmd.Run(); err != nil {
		return errors.New("chat artifact download failed")
	}
	return finishChatDownload(ctx, req, reply.buffer.Bytes(), path, out)
}

func finishChatDownload(ctx context.Context, req vmwire.ChatClientRequest, reply []byte, path string, out *os.File) error {
	var metadata struct {
		Bytes       *int64          `json:"bytes"`
		SHA256      string          `json:"sha256"`
		Unavailable json.RawMessage `json:"unavailable"`
	}
	if err := json.Unmarshal(reply, &metadata); err != nil {
		return errors.New("invalid chat artifact download reply")
	}
	if metadata.Unavailable != nil {
		// Accept only the client's single-field result, including no duplicate key.
		var compact bytes.Buffer
		if req.Operation != vmwire.ChatClientExportDownload || json.Compact(&compact, reply) != nil || compact.String() != `{"unavailable":true}` {
			return errors.New("invalid unavailable download reply")
		}
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			return errors.New("unavailable download has an unexpected destination")
		}
		return ctx.Err()
	}
	if metadata.Bytes == nil || *metadata.Bytes != *req.Bytes || metadata.SHA256 != req.SHA256 {
		return errors.New("chat artifact reply does not match the request")
	}
	data, err := readChatClientFile(path, *req.Bytes)
	sum := sha256.Sum256(data)
	if err != nil || int64(len(data)) != *req.Bytes || hex.EncodeToString(sum[:]) != req.SHA256 {
		return errors.New("chat artifact bytes do not match the request")
	}
	if err := os.Remove(path); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return writeChatArtifact(ctx, out, binary.BigEndian.AppendUint32(nil, uint32(len(data))), data)
}

func writeChatArtifact(ctx context.Context, output *os.File, header, data []byte) error {
	// Duplicate into a pollable descriptor after making the pipe nonblocking.
	fd, err := unix.FcntlInt(output.Fd(), unix.F_DUPFD_CLOEXEC, 3)
	if err != nil {
		return err
	}
	if err := unix.SetNonblock(fd, true); err != nil {
		_ = unix.Close(fd)
		return err
	}
	out := os.NewFile(uintptr(fd), "chat artifact output")
	defer func() { _ = out.Close() }()
	wait, cancel := context.WithTimeout(ctx, guestWaitTimeout)
	defer cancel()
	deadline, _ := wait.Deadline()
	if err := out.SetWriteDeadline(deadline); err != nil {
		return err
	}
	stop := context.AfterFunc(wait, func() { _ = out.Close() })
	defer stop()
	if _, err := out.Write(header); err != nil {
		return err
	}
	_, err = out.Write(data)
	return err
}
