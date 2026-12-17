package main

import (
	"context"
	"errors"
	"os"
	"reflect"
	"time"

	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/legacychat"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

const chatOptionalObservationTimeout = time.Minute

// Production always verifies the native store. Tests replace only this provider
// with a private disk fixture so no active controller paths are touched.
var nativeChatStoreFn = controller.NativeChatStore

// Snapshot seam for deterministic interleavings; production always uses the
// strict descriptor-pinned native read.
var chatObservationSnapshot = func(store managedchat.Store) (*managedchat.Room, error) { return store.ReadManifestSnapshot() }

// observeManagedChatRead never takes the mutation lock or repairs state. The
// catalog is one strict atomic native snapshot; runtime evidence is bounded and
// explicitly pending when unavailable. Mutations use the locked inventory path.
func observeManagedChatRead(ctx context.Context, space string, store managedchat.Store) (managedchat.Status, error) {
	runtime, cancel := context.WithTimeout(ctx, chatOptionalObservationTimeout)
	defer cancel()
	return observeManagedChatAttempt(ctx, runtime, space, store, nil)
}

var errChatObservationChanged = errors.New("managed chat changed during observation; inspect the current catalog")

// The binding covers room/disk identity, the human ID (which derives both
// SelfAccount and HumanAccount), canonical human name and server ownership.
// The nickname and memberships may change; generations may only advance.
type chatObservationBinding struct {
	room, disk, human, humanName, server, serverName string
	generation                                       uint64
	backend                                          managedchat.ServerBackend
}

func (b *chatObservationBinding) check(r *managedchat.Room) error {
	if b.room == "" {
		*b = chatObservationBinding{r.ID, r.DiskID, r.Human.ID, r.Human.Name, r.Server.ID, r.Server.Name, r.Generation, r.Backend}
		return nil
	}
	if b.room != r.ID || b.disk != r.DiskID || b.human != r.Human.ID || b.humanName != r.Human.Name || b.server != r.Server.ID || b.serverName != r.Server.Name || b.backend != r.Backend {
		return errors.New("managed chat identity changed during observation; reconnect explicitly")
	}
	if r.Generation < b.generation {
		return errors.New("managed chat generation regressed during observation")
	}
	b.generation = r.Generation
	return nil
}

// Only the list read retries. Both attempts share one optional runtime budget.
func observeManagedChatCatalog(ctx context.Context, space string, store managedchat.Store) (managedchat.Status, error) {
	runtime, cancel := context.WithTimeout(ctx, chatOptionalObservationTimeout)
	defer cancel()
	binding := &chatObservationBinding{}
	var result managedchat.Status
	var err error
	for attempt := 0; attempt < 2; attempt++ {
		if err := ctx.Err(); err != nil {
			return managedchat.Status{}, err
		}
		result, err = observeManagedChatAttempt(ctx, runtime, space, store, binding)
		if !errors.Is(err, errChatObservationChanged) {
			return result, err
		}
	}
	return result, err
}

func observeManagedChatAttempt(ctx, runtime context.Context, space string, store managedchat.Store, binding *chatObservationBinding) (managedchat.Status, error) {
	if err := ctx.Err(); err != nil {
		return managedchat.Status{}, err
	}
	if err := checkOperatorChatRuntime(ctx, "chat.status", chatRuntimeRequest{}, store); err != nil {
		return managedchat.Status{}, err
	}
	room, err := chatObservationSnapshot(store)
	if errors.Is(err, os.ErrNotExist) && (binding == nil || binding.room == "") {
		return managedchat.Status{}, ctx.Err()
	}
	if err != nil {
		return managedchat.Status{}, err
	}
	if binding != nil {
		if err := binding.check(room); err != nil {
			return managedchat.Status{}, err
		}
	}
	if status, legacy, err := legacyChatStatus(space, store, room); legacy || err != nil {
		return status, err
	}
	result := managedchat.Status{Room: room}
	if room.Prepared && room.RuntimeEnabled {
		// Missing/substituted private state is an error, not a runtime absence
		// that could authorize automatic recovery while opening a view.
		if _, err := store.Expected(room); err != nil {
			return managedchat.Status{}, err
		}
	}
	if err := runtime.Err(); err == nil {
		boxes, err := newBoxStateResolver().ResolveSpace(runtime, space, boxstate.RuntimeInventory)
		if err != nil {
			result.Pending = []string{"runtime inventory unavailable: " + err.Error()}
		} else if runtime.Err() == nil {
			result, err = observeManagedChatRoom(runtime, space, store, room, boxes)
			if err != nil {
				result = managedchat.Status{Room: room, Pending: []string{"runtime observation unavailable: " + err.Error()}}
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return managedchat.Status{}, err
	}
	// The multi-file observation must not publish a mixed-generation catalog.
	current, err := chatObservationSnapshot(store)
	if err != nil {
		return managedchat.Status{}, err
	}
	if binding != nil {
		if err := binding.check(current); err != nil {
			return managedchat.Status{}, err
		}
	}
	if !reflect.DeepEqual(room, current) {
		return managedchat.Status{}, errChatObservationChanged
	}
	if err := ctx.Err(); err != nil {
		return managedchat.Status{}, err
	}
	if result.Members == nil && len(room.Members) != 0 {
		result.Members = chatStatusFromRoom(room).Members
	}
	if room.Prepared && room.RuntimeEnabled {
		for i, m := range room.Members {
			if m.Revoked {
				continue
			}
			mounted, err := store.UsesBoxData(room, m)
			if err != nil {
				return managedchat.Status{}, err
			}
			result.Members[i].BoxDataProjection = mounted
			if currentControllerPrincipal(ctx).Admin() {
				retirements := managedchat.UpgradeRetirements{Dir: spaceenv.RunRoot}
				result.Members[i].UpgradeRetirement = retirements.Read(m.BoxID)
			}
		}
	}
	return withUploadIDs(finishChatRuntimeObservation(runtime, result)), nil
}

// withUploadIDs marks a room whose server was not observed. This build always
// sends the field with a room, so an absent field identifies an older
// controller, whose build predates upload IDs.
// legacyChatStatus keeps the status of a room on its old server box readable:
// the room, one Pending entry with the remedy, no ready or setup claim and
// unknown upload support.
func legacyChatStatus(space string, store managedchat.Store, room *managedchat.Room) (managedchat.Status, bool, error) {
	err := requireServiceChatRoom(space, store, room)
	if err == nil {
		return managedchat.Status{}, false, nil
	}
	if !errors.Is(err, legacychat.ErrRoom) {
		return managedchat.Status{}, false, err
	}
	return withUploadIDs(managedchat.Status{Room: room, Pending: []string{err.Error()}}), true, nil
}

func withUploadIDs(status managedchat.Status) managedchat.Status {
	if status.Room != nil && status.UploadIDs == "" {
		status.UploadIDs = managedchat.UploadIDsUnknown
	}
	return status
}
