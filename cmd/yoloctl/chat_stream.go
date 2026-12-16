package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"sync"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/browserbridge"
	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	"golang.org/x/sys/unix"
)

func runControllerChatStream(ctx context.Context, req controller.Request, in *os.File, out, notice io.Writer) error {
	if len(req.Args) != 0 || len(req.Payload) != 0 || req.Terminal || req.View {
		return errors.New("chat stream accepts no command, payload or terminal mode")
	}
	takeOver, err := chatStreamTakeOver(req.Flags)
	if err != nil {
		return err
	}
	store, err := nativeChatStoreFn()
	if err != nil {
		return err
	}
	connection, err := openManagedChatConnectionFn(ctx, req.Space, store)
	if err != nil {
		return err
	}
	defer func() { _ = connection.Close() }()
	r := connection.Room
	var probe bytes.Buffer
	if err := connection.Run(ctx, []string{"/usr/local/bin/airc", "features"}, nil, &boundedChatWriter{Out: &probe, Remaining: managedchat.ControlLimit}, notice); err != nil {
		return err
	}
	if err := validateManagedChatClientFeatures(probe.Bytes()); err != nil {
		return err
	}
	if err := connection.Verify(ctx); err != nil {
		return err
	}
	header, err := chatstream.RoomHeader(r)
	if err != nil {
		return err
	}
	empty, err := store.HumanStartsEmpty(r)
	if err != nil || !empty {
		return fmt.Errorf("managed human chat must be republished; run yoloctl chat ensure --space %s", req.Space)
	}
	header.NoInitialJoin = true
	// system opts the client in to typed SYSTEM records, only when its probe
	// lists the feature: an older client refuses the flag. A chat server that
	// cannot run the launcher is refused here, before any effect.
	system := managedChatFeature(probe.Bytes(), chatstream.SystemFeature)
	argv, err := connection.clientArgv(req.Space, header.Nick, takeOver, system)
	if err != nil {
		return err
	}
	// One human session holds the saved nickname. While another session of
	// this account is connected, refuse before any effect: replacing it is the
	// user's explicit choice, never this stream's. A different account holding
	// the nickname is AIRC's ordinary refusal (433) at registration.
	if !takeOver && connection.Connected(header.HumanAccount) {
		if err := json.NewEncoder(out).Encode(struct {
			Event string `json:"event"`
		}{chatstream.NickHeldEvent}); err != nil {
			return err
		}
		return chatstream.ErrNickHeld
	}
	header.Attachments = managedChatAttachments(probe.Bytes())
	header.SystemLocal = system && managedChatFeature(probe.Bytes(), chatstream.SystemLocalFeature)
	if err := controller.BeginScopedEffects(ctx, chatIntent("")); err != nil {
		return err
	}
	if err := json.NewEncoder(out).Encode(header); err != nil {
		return err
	}
	// The view owns only its transient confined client. Native mutations and
	// lifecycle drain may proceed after this checkpoint, just as for attach.
	if err := releaseSpaceOperation(ctx); err != nil {
		return err
	}
	return relayManagedChatWithExec(ctx, connection.Config, in, out, notice, store, r, argv, header.Attachments,
		func(ctx context.Context, _ *agentbox.Config, argv []string, input *os.File, output, errors io.Writer) error {
			return connection.Run(ctx, argv, input, output, errors)
		})
}

func validateManagedChatClientFeatures(probe []byte) error {
	var features managedchat.Features
	if json.Unmarshal(probe, &features) != nil {
		return errors.New("invalid AIRC client feature probe")
	}
	return features.Require("client-unix", "jsonl-v2", "client-presence", "client-topic", chatstream.RegainFeature)
}

// chatStreamTakeOver accepts no flags, or exactly the take-over request.
func chatStreamTakeOver(flags map[string][]string) (bool, error) {
	switch {
	case len(flags) == 0:
		return false, nil
	case len(flags) == 1 && slices.Equal(flags[chatstream.TakeOverFlag], []string{"true"}):
		return true, nil
	}
	return false, errors.New("chat stream accepts only the take-over flag")
}

// managedChatAttachments reports the optional AIRC feature that lets one
// message publish staged images; without it the view sends ordered parts.
func managedChatAttachments(probe []byte) bool {
	return managedChatFeature(probe, chatstream.AttachmentsFeature)
}

// managedChatFeature reports one optional feature of the client's probe.
func managedChatFeature(probe []byte, name string) bool {
	var features managedchat.Features
	return json.Unmarshal(probe, &features) == nil && features.Has(name)
}

const managedChatClient = "/usr/local/bin/airc"
const managedChatClientConfig = managedchat.HumanMount + "/client.toml"

// chatClientLaunchAvailableFn verifies the inspected chat server's bound set,
// which only the native root controller can read. Tests replace it.
var chatClientLaunchAvailableFn = agentbox.ChatClientLaunchAvailable

// clientArgv is the one launch of a human stream's AIRC client, for the stream
// and the migration probe alike. A service room's arguments are only
// translated (chatServiceClientOperation). A box room runs chat-client-launch
// only when its checked bound set lists it; every other chat server is
// refused with the recreation that binds the current set, or, when the current
// set itself fails its check, with the space recreation that installs it anew.
func (c *managedChatConnection) clientArgv(space, nick string, takeOver, system bool) ([]string, error) {
	if c.service == nil {
		if available, err := chatClientLaunchAvailableFn(c.details); err != nil || !available {
			if !errors.As(err, new(browserbridge.DamagedCurrentSet)) {
				// The recreate that binds the current set cannot work on a
				// damaged copy: name the space recreation.
				if damage := programSetDamageCause(space); damage != nil {
					err = damage
				}
			}
			return nil, missingChatClientLaunch{box: c.Room.Server.Name, space: space, cause: err}
		}
	}
	return chatstream.ClientArgv(browserbridge.ChatClientLaunchCommand, managedChatClient, managedChatClientConfig, nick, takeOver, system), nil
}

// missingChatClientLaunch refuses a chat server box created before
// chat-client-launch: its program set predates the program, it has none, or
// its set cannot be used (cause). A box recreate binds the current set again,
// so a damaged current set names the space recreation instead.
type missingChatClientLaunch struct {
	box, space string
	cause      error
}

func (e missingChatClientLaunch) Error() string {
	if errors.As(e.cause, new(browserbridge.DamagedCurrentSet)) {
		return agentbox.ProgramSetDamage{Space: e.space, Action: "open chat", Cause: e.cause}.Error()
	}
	text := fmt.Sprintf("To open chat, run yoloctl box recreate %s --space %s. Recreation removes files stored only in that container.", e.box, e.space)
	if e.cause != nil {
		text += " Cause: " + e.cause.Error()
	}
	return text
}

func (e missingChatClientLaunch) Unwrap() error { return e.cause }

func relayManagedChatWithExec(ctx context.Context, cfg *agentbox.Config, in *os.File, out, notice io.Writer, store managedchat.Store, room *managedchat.Room, argv []string, attachments bool, exec chatParticipantExec) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	input, err := chatFilterInput(in)
	if err != nil {
		return err
	}
	defer func() { _ = input.Close() }()
	filtered, writer, err := os.Pipe()
	if err != nil {
		return err
	}
	defer func() { _ = filtered.Close(); _ = writer.Close() }()
	output := &chatStreamOutput{out: out}
	filteredDone := make(chan error, 1)
	go func() {
		origin := newChatStreamOrigin(room)
		err := chatstream.FilterChannelsWithRefusals(input, writer, func(channel string) error {
			return authorizeChatStreamChannel(ctx, store, origin, channel)
		}, attachments, output.refuseChannel)
		// Publish before EOF: a client that exits successfully on EOF must
		// not let cleanup discard the refusal that ended it.
		filteredDone <- err
		_ = writer.Close()
		if err != nil {
			cancel()
		}
	}()
	// Fixed argv (clientArgv) and private config only: no host tokens, process
	// argv secrets, outer-container exec, shell-side file operations or TCP
	// fallback. The launcher reads the published config in the confined box
	// and passes AIRC an anonymous copy that differs only in this connection's
	// nickname.
	err = exec(ctx, cfg, argv, filtered, output, notice)
	// Preserve a filter failure that already ended the client. Once the client
	// has exited, closing its still-open input is cleanup; the resulting read
	// error must not turn a successful client exit into a protocol failure.
	var filterErr error
	filterFinished := false
	select {
	case filterErr = <-filteredDone:
		filterFinished = true
	default:
	}
	_ = input.Close() // wake the filter even while the host keeps stdin open
	_ = in.Close()    // the worker owns this stdin
	_ = writer.Close()
	if !filterFinished {
		<-filteredDone
	}
	if filterErr != nil && err == nil {
		return filterErr
	}
	if err != nil {
		return err
	}
	return output.finish()
}

// chatStreamOutput serializes the AIRC client's complete JSONL frames and
// native replies, even if the confined process writes a frame in fragments.
type chatStreamOutput struct {
	mu      sync.Mutex
	out     io.Writer
	partial []byte
}

func (w *chatStreamOutput) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	last := bytes.LastIndexByte(p, '\n') + 1
	remaining := len(p) - last
	if last == 0 {
		remaining += len(w.partial)
	}
	if remaining >= chatstream.ResponseLimit {
		return 0, errors.New("oversized managed chat response")
	}
	if last != 0 {
		if len(w.partial) != 0 {
			first := bytes.IndexByte(p, '\n') + 1
			if len(w.partial)+first > chatstream.ResponseLimit {
				return 0, errors.New("oversized managed chat response")
			}
			if err := writeChatStreamBytes(w.out, append(w.partial, p[:first]...)); err != nil {
				return 0, err
			}
			w.partial = w.partial[:0]
			if err := writeChatStreamBytes(w.out, p[first:last]); err != nil {
				return first, err
			}
		} else if err := writeChatStreamBytes(w.out, p[:last]); err != nil {
			return 0, err
		}
	}
	w.partial = append(w.partial, p[last:]...)
	return len(p), nil
}

func writeChatStreamBytes(out io.Writer, data []byte) error {
	if len(data) == 0 {
		return nil
	}
	n, err := out.Write(data)
	if err == nil && n != len(data) {
		return io.ErrShortWrite
	}
	return err
}

func (w *chatStreamOutput) refuseChannel(request chatstream.Request, denial chatstream.ChannelAccessDenied) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	code := chatstream.PinAccessDenied
	if request.Op == "join" {
		code = chatstream.JoinAccessDenied
	}
	return json.NewEncoder(w.out).Encode(struct {
		ID        string `json:"id"`
		OK        bool   `json:"ok"`
		Operation string `json:"operation"`
		Channel   string `json:"channel"`
		Code      string `json:"code"`
		Error     string `json:"error"`
	}{
		ID: request.ID, Operation: request.Op, Channel: request.Channel,
		Code: code, Error: denial.Error(),
	})
}

func (w *chatStreamOutput) finish() error {
	return writeChatStreamBytes(w.out, w.partial)
}

// The worker inherits a blocking stdin pipe. os.File.Close cannot interrupt a
// read on that original Go file, so give the filter a descriptor registered
// with Go's poller. The worker owns stdin and its shared nonblocking status;
// nothing else reads it. Do not call Fd on the returned file before reading.
func chatFilterInput(in *os.File) (*os.File, error) {
	fd, err := unix.FcntlInt(in.Fd(), unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	if err := unix.SetNonblock(fd, true); err != nil {
		_ = unix.Close(fd)
		return nil, err
	}
	return os.NewFile(uintptr(fd), "managed-chat-input"), nil
}

// chatStreamOrigin is what one stream was opened for: the immutable room, disk
// and human, the room generation and the original channel IDs by name.
type chatStreamOrigin struct {
	RoomID, DiskID, HumanID string
	Generation              uint64
	Channels                map[string]string
	LifecycleIDs            map[string]string
}

func newChatStreamOrigin(r *managedchat.Room) chatStreamOrigin {
	origin := chatStreamOrigin{RoomID: r.ID, DiskID: r.DiskID, HumanID: r.Human.ID, Generation: r.Generation, Channels: map[string]string{}, LifecycleIDs: map[string]string{}}
	for _, channel := range r.ChannelCatalog() {
		origin.Channels[channel.Name] = channel.ID
		if channel.AIRCID != "" {
			origin.LifecycleIDs[channel.Name] = channel.AIRCID
		}
	}
	return origin
}

// Stream lifetime does not freeze the catalog. Recheck immutable room/disk/
// human identity and desired permission from one bounded atomic native manifest
// snapshot. Do not wait behind lifecycle mutation locks on the live stream.
// AIRC independently enforces its currently applied ACL; this is not a grant.
// A name deleted after the stream opened, or now naming another channel ID
// than the original catalog did, needs a new stream even if it was recreated.
func authorizeChatStreamChannel(ctx context.Context, store managedchat.Store, origin chatStreamOrigin, channel string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r, err := store.ReadManifestSnapshot()
	if err != nil {
		return err
	}
	if r.ID != origin.RoomID || r.DiskID != origin.DiskID || r.Human.ID != origin.HumanID || !r.RuntimeEnabled || !r.Prepared {
		return errors.New("managed stream room/disk/identity changed; reconnect explicitly")
	}
	deleted := chatstream.ChannelAccessDenied("channel was deleted/recreated after this stream opened; open a new chat connection to use it")
	for _, record := range r.DeletedChannels {
		if record.Name == channel && record.Generation > origin.Generation {
			return deleted
		}
	}
	for _, entry := range r.ChannelCatalog() {
		if entry.Name != channel {
			continue
		}
		if id, known := origin.Channels[channel]; known && id != entry.ID {
			return deleted
		}
		if r.Schema == managedchat.LiveAccessRoomSchema {
			if before := origin.LifecycleIDs[channel]; before != "" && before != entry.AIRCID {
				return deleted
			}
			if managedchat.ValidateAIRCChannelID(entry.AIRCID) == nil {
				return nil
			}
			break
		}
		for _, memberID := range entry.Members {
			if memberID == origin.HumanID {
				return nil
			}
		}
	}
	return chatstream.ChannelAccessDenied("channel is outside this human's current managed-room access")
}
