package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/legacychat"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spacetelemetry"
)

func managedTelemetryFixture() (*managedchat.Room, []boxstate.Box) {
	r := &managedchat.Room{ID: managedchat.NewID(), Generation: 4, Server: managedchat.Box{Name: "chat", ID: managedchat.NewID()}, Human: managedchat.Member{ID: managedchat.NewID(), Name: "leo"},
		Prepared: true, RuntimeEnabled: true, Backend: managedchat.ServerBackendVM}
	member := func(name string) managedchat.Member {
		return managedchat.Member{ID: managedchat.NewID(), Name: name, BoxID: managedchat.NewID()}
	}
	a, b, gone, reused := member("a"), member("b"), member("gone"), member("reused")
	gone.Revoked = true
	r.Members = []managedchat.Member{a, b, gone, reused}
	box := func(name, id string, running bool) boxstate.Box {
		rt := boxstate.RuntimeStopped
		if running {
			rt = boxstate.RuntimeRunning
		}
		return boxstate.Box{Name: name, Runtime: rt, Config: &agentbox.Config{Name: name, ID: id}}
	}
	boxes := []boxstate.Box{box("a", a.BoxID, true), box("b", b.BoxID, false), box("reused", managedchat.NewID(), true)}
	return r, boxes
}

func accountOf(t *testing.T, id string) string {
	t.Helper()
	account, err := managedchat.AuthAccount(id)
	if err != nil {
		t.Fatal(err)
	}
	return account
}

// Members come from the verified server's own connection counts, mapped to
// boxes only while their declaration keeps the enrolled identity.
func TestManagedRoomTelemetryMapsVerifiedConnections(t *testing.T) {
	r, boxes := managedTelemetryFixture()
	a, b, gone, reused := r.Members[0], r.Members[1], r.Members[2], r.Members[3]
	applied := managedchat.Applied{Accounts: map[string]managedchat.Connections{
		accountOf(t, r.Human.ID): {Connections: 2},
		accountOf(t, a.ID):       {Connections: 1},
		accountOf(t, gone.ID):    {Connections: 1},
		accountOf(t, reused.ID):  {Connections: 1},
		"mstranger":              {Connections: 1},
	}}
	room := managedRoomTelemetry(r, boxes, func() (managedchat.Applied, error) { return applied, nil })
	want := &spacetelemetry.Room{Server: "chat", Managed: true, Ports: []int{}, Members: []string{"a"}, Local: 2, External: 3,
		Participants: []spacetelemetry.Participant{
			{Box: "a", MemberID: a.ID, Account: accountOf(t, a.ID), Connections: 1},
			{Box: "b", MemberID: b.ID, Account: accountOf(t, b.ID)},
		}}
	if !reflect.DeepEqual(room, want) {
		t.Fatalf("room = %+v\nwant %+v", room, want)
	}
}

// An unverifiable server is an explicit error, never an empty room that
// would read as nobody connected. A room that still has to move shows its
// one remedy as it is.
func TestManagedRoomTelemetryKeepsServerUncertaintyExplicit(t *testing.T) {
	r, boxes := managedTelemetryFixture()
	room := managedRoomTelemetry(r, boxes, func() (managedchat.Applied, error) {
		return managedchat.Applied{}, errors.New("peer is not the managed server")
	})
	if room.Error != "managed server status unavailable: peer is not the managed server" || room.Participants != nil {
		t.Fatalf("status failure = %+v", room)
	}
	room = managedRoomTelemetry(r, boxes, func() (managedchat.Applied, error) {
		return managedchat.Applied{}, legacychat.Error("work")
	})
	if room.Error != legacychat.Remedy("work") || !room.Managed || room.Server != "chat" || room.Participants != nil {
		t.Fatalf("legacy room = %+v", room)
	}
}

// presenceWorld is one VM as several telemetry workers see it: a shared
// tmpfs root, one monotonic clock and counted server calls.
type presenceWorld struct {
	t        *testing.T
	root     string
	clock    atomic.Int64
	statuses atomic.Int32
	r        *managedchat.Room
	boxes    []boxstate.Box
	applied  managedchat.Applied
}

func newPresenceWorld(t *testing.T) *presenceWorld {
	w := &presenceWorld{t: t, root: t.TempDir()}
	w.r, w.boxes = managedTelemetryFixture()
	w.clock.Store(int64(time.Hour))
	w.applied = managedchat.Applied{Accounts: map[string]managedchat.Connections{accountOf(t, w.r.Members[0].ID): {Connections: 1}}}
	return w
}

// worker is one telemetry stream's presence handle.
func (w *presenceWorld) worker() *chatPresence {
	p := newChatPresence(w.root, os.Geteuid(), os.Getegid())
	p.clock = w.clock.Load
	p.manifest = func() (*managedchat.Room, error) { return w.r, nil }
	p.status = func(context.Context, *managedchat.Room) (managedchat.Applied, error) {
		w.statuses.Add(1)
		return w.applied, nil
	}
	return p
}

func (w *presenceWorld) room(p *chatPresence) *spacetelemetry.Room {
	return p.room(w.boxes)
}

// Both service spellings publish the verified presence of the service.
func TestChatPresenceRefreshesManagedRoomBackends(t *testing.T) {
	for _, backend := range []managedchat.ServerBackend{managedchat.ServerBackendVM, managedchat.ServerBackendFirecracker} {
		t.Run(string(backend), func(t *testing.T) {
			w := newPresenceWorld(t)
			w.r.Backend = backend
			w.applied.Accounts[accountOf(t, w.r.Human.ID)] = managedchat.Connections{Connections: 2}
			p := w.worker()
			defer p.release()
			if waiting := w.room(p); !waiting.VMService || waiting.Error != "waiting for managed server status" {
				t.Fatalf("waiting room = %+v", waiting)
			}
			p.refresh(t.Context())
			room := w.room(p)
			if room.Error != "" || room.Server != w.r.Server.Name || !room.Managed || !room.VMService ||
				room.Local != 2 || !reflect.DeepEqual(room.Members, []string{"a"}) || w.statuses.Load() != 1 {
				t.Fatalf("room = %+v after %d status calls", room, w.statuses.Load())
			}
		})
	}
}

// Presence reads the verified service control and accepts only the
// applied state of the current declaration; a room an earlier release
// stored asks the VM nothing and returns the one remedy.
func TestManagedPresenceStatusVerifiesTheServiceControl(t *testing.T) {
	serviceControl := statusServiceControlFn
	t.Cleanup(func() { statusServiceControlFn = serviceControl })
	store, inventory := roomRuntimeFixture(t)
	room, err := ensureManagedRoom(store, chatRuntimeRequest{DefaultHuman: "person", backend: managedchat.ServerBackendFirecracker}, inventory)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := store.Expected(room)
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeChatControl{applied: proof, features: []string{"unix-listeners", "control-reload", "acl-revoke", "server-presence"}}
	control := fake.serve(t, store)
	statusServiceControlFn = func(_ context.Context, space string, r *managedchat.Room) (managedchat.Control, error) {
		if space != "work" || r != room {
			t.Fatal("presence selected the wrong service control")
		}
		return control, nil
	}
	got, err := managedPresenceStatus(t.Context(), "work", store, room)
	if err != nil || got.Generation != proof.Generation || got.ConfigSHA256 != proof.ConfigSHA256 {
		t.Fatalf("status = %+v, err = %v", got, err)
	}
	fake.mu.Lock()
	fake.applied.Generation++
	fake.mu.Unlock()
	if _, err := managedPresenceStatus(t.Context(), "work", store, room); err == nil || !strings.Contains(err.Error(), "not applied") {
		t.Fatalf("different generation accepted: %v", err)
	}
	if got := fake.callLog(); !reflect.DeepEqual(got, []string{"status", "status"}) {
		t.Fatalf("presence control requests = %v", got)
	}
	legacy := rewriteLegacyRoom(t, store, room)
	statusServiceControlFn = func(context.Context, string, *managedchat.Room) (managedchat.Control, error) {
		t.Fatal("a legacy room reached the service control")
		return managedchat.Control{}, nil
	}
	if _, err := managedPresenceStatus(t.Context(), "work", store, legacy); !errors.Is(err, legacychat.ErrRoom) {
		t.Fatalf("legacy room status: %v", err)
	}
}

// Several open views share one refresher: only the lease holder reads the
// server; the others read its snapshot. When the holder's stream ends,
// another worker takes over the kept lease file.
func TestChatPresenceSharesOneRefresherAcrossWorkers(t *testing.T) {
	w := newPresenceWorld(t)
	a, b := w.worker(), w.worker()
	if room := w.room(a); room == nil || room.Error != "waiting for managed server status" || room.Server != "chat" {
		t.Fatalf("before any snapshot = %+v", room)
	}
	w.room(b)
	a.refresh(t.Context())
	if w.statuses.Load() != 1 || !a.takeChanged() || a.takeChanged() {
		t.Fatalf("holder refresh: statuses=%d", w.statuses.Load())
	}
	b.refresh(t.Context())
	if w.statuses.Load() != 1 {
		t.Fatal("a second worker refreshed while the lease was held")
	}
	room := w.room(b)
	if room.Error != "" || !reflect.DeepEqual(room.Members, []string{"a"}) {
		t.Fatalf("reader room = %+v", room)
	}
	w.clock.Add(int64(presenceRefreshEvery))
	a.refresh(t.Context())
	if w.statuses.Load() != 2 {
		t.Fatalf("second refresh: statuses=%d", w.statuses.Load())
	}
	a.release()
	lease := filepath.Join(w.root, "chat-presence", w.r.ID, "lease")
	if _, err := os.Lstat(lease); err != nil {
		t.Fatalf("lease file removed on release: %v", err)
	}
	b.refresh(t.Context())
	if w.statuses.Load() != 3 {
		t.Fatal("no takeover after the holder released its lease")
	}
	b.release()
}

// Stale, future-stamped, mismatched or corrupted evidence is unavailable,
// never an old room or an empty one.
func TestChatPresenceRejectsStaleOrMismatchedSnapshots(t *testing.T) {
	w := newPresenceWorld(t)
	p := w.worker()
	defer p.release()
	w.room(p)
	p.refresh(t.Context())
	if room := w.room(p); room.Error != "" {
		t.Fatalf("fresh room = %+v", room)
	}
	w.clock.Add(12 * int64(time.Second))
	if room := w.room(p); room.Error != "" {
		t.Fatalf("a current snapshot was refused: %+v", room)
	}
	w.clock.Add(4 * int64(time.Second))
	if room := w.room(p); room.Error != "managed server status is stale" || room.Participants != nil {
		t.Fatalf("stale snapshot = %+v", room)
	}
	w.clock.Add(-time.Hour.Nanoseconds())
	if room := w.room(p); room.Error != "managed server status is stale" {
		t.Fatalf("future-stamped snapshot = %+v", room)
	}
	w.clock.Add(time.Hour.Nanoseconds() - 16*int64(time.Second))
	w.r.Generation++
	if room := w.room(p); room.Error != "managed presence is refreshing" {
		t.Fatalf("other generation = %+v", room)
	}
	w.r.Generation--
	w.r.Backend = managedchat.ServerBackendFirecracker
	if room := w.room(p); room.Error != "managed presence is refreshing" {
		t.Fatalf("other backend = %+v", room)
	}
	w.r.Backend = managedchat.ServerBackendVM
	snapshot := filepath.Join(w.root, "chat-presence", w.r.ID, "snapshot.json")
	if err := os.WriteFile(snapshot, []byte(`{"room_id":"x","extra":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if room := w.room(p); room.Error != "managed presence snapshot unavailable" {
		t.Fatalf("corrupt snapshot = %+v", room)
	}
	p.refresh(t.Context())
	valid, err := os.ReadFile(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	for _, trailing := range []string{"]", "}", " {}", "\n{\"room_id\":\"x\"}"} {
		if err := os.WriteFile(snapshot, append(append([]byte(nil), valid...), trailing...), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := p.read(w.r.ID); err == nil {
			t.Fatalf("trailing %q after the snapshot was accepted", trailing)
		}
	}
	if err := os.WriteFile(snapshot, append(valid, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := p.read(w.r.ID); err != nil {
		t.Fatalf("a trailing newline was refused: %v", err)
	}
	if err := os.Chmod(snapshot, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := p.read(w.r.ID); err == nil {
		t.Fatal("a non-private snapshot was accepted")
	}
}

// The stream runs the refresher beside sampling, sends the managed room as
// soon as the first snapshot exists as its only room, and releases the
// lease when the reader leaves.
func TestStreamTelemetryCarriesManagedPresence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newPresenceWorld(t)
		src := fakeTelemetrySource(t)
		member := managedchat.Member{ID: managedchat.NewID(), Name: "api"}
		w.r.Server = managedchat.Box{Name: "worker"}
		w.r.Members = []managedchat.Member{member}
		w.applied = managedchat.Applied{Accounts: map[string]managedchat.Connections{accountOf(t, member.ID): {Connections: 1}}}
		src.presence = w.worker()

		// Let the first inventory reach the recorder before returning status.
		firstInventory := make(chan struct{})
		status := src.presence.status
		src.presence.status = func(ctx context.Context, room *managedchat.Room) (managedchat.Applied, error) {
			select {
			case <-firstInventory:
				return status(ctx, room)
			case <-ctx.Done():
				return managedchat.Applied{}, ctx.Err()
			}
		}

		ctx, cancel := context.WithTimeout(t.Context(), telemetryInventoryEvery-time.Second)
		defer cancel()
		rec := &presenceStreamRecorder{firstInventory: firstInventory, cancel: cancel}
		if err := streamTelemetry(ctx, rec, src, time.Second); err != nil || !rec.sawReplacement {
			t.Fatalf("stream ended before the verified replacement inventory: %v", err)
		}
		other := w.worker()
		defer other.release()
		rel, err := presenceRel(w.r.ID)
		if err != nil || !other.acquire(rel) {
			t.Fatalf("the ended stream kept its lease: %v", err)
		}
	})
}

// The cache and lease belong to the controller's identity. A snapshot or
// lease owned by anyone else, such as a native sandbox UID, is refused.
func TestChatPresenceRefusesForeignOwnership(t *testing.T) {
	w := newPresenceWorld(t)
	p := w.worker()
	defer p.release()
	w.room(p)
	p.refresh(t.Context())
	foreign := w.worker()
	foreign.uid = os.Geteuid() + 1000
	if _, err := foreign.read(w.r.ID); err == nil || !strings.Contains(err.Error(), "not private") {
		t.Fatalf("a snapshot owned by another identity was accepted: %v", err)
	}
	p.release()
	rel, err := presenceRel(w.r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if foreign.acquire(rel) {
		t.Fatal("a lease path owned by another identity was used")
	}
	if !p.acquire(rel) {
		t.Fatal("the owner could not reacquire its lease")
	}
	if err := os.Chmod(filepath.Join(w.root, rel, "lease"), 0o644); err != nil {
		t.Fatal(err)
	}
	p.release()
	if p.acquire(rel) {
		t.Fatal("a non-private lease file was used")
	}
}

// A holder whose own stream stopped delivering inventories gives the lease
// up instead of starving every other view.
func TestChatPresenceStalledHolderReleasesTheLease(t *testing.T) {
	w := newPresenceWorld(t)
	a, b := w.worker(), w.worker()
	defer a.release()
	defer b.release()
	w.room(a)
	w.room(b)
	a.refresh(t.Context())
	statuses := w.statuses.Load()
	b.refresh(t.Context())
	if w.statuses.Load() != statuses {
		t.Fatal("the lease was not held")
	}
	w.clock.Add(int64(presenceInventoryStale) + 1)
	w.room(b) // b keeps receiving inventories; a does not
	a.refresh(t.Context())
	if w.statuses.Load() != statuses {
		t.Fatal("a stalled holder refreshed from its old inventory")
	}
	b.refresh(t.Context())
	if w.statuses.Load() != statuses+1 {
		t.Fatal("no takeover from a stalled holder")
	}
}

type presenceStreamRecorder struct {
	firstInventory           chan struct{}
	cancel                   context.CancelFunc
	sawFirst, sawReplacement bool
}

func (r *presenceStreamRecorder) Write(p []byte) (int, error) {
	f, err := spacetelemetry.NewDecoder(bytes.NewReader(p)).Decode()
	if err != nil {
		return 0, err
	}
	if f.Kind != spacetelemetry.KindInventory {
		return len(p), nil
	}
	rooms := f.Inventory.Rooms
	if len(rooms) != 1 || !rooms[0].Managed || rooms[0].Server != "worker" {
		return 0, fmt.Errorf("expected just the managed room, got %+v", rooms)
	}
	room := rooms[0]
	const waiting = "waiting for managed server status"
	isWaiting := room.Error == waiting && len(room.Members) == 0
	if !r.sawFirst {
		if !isWaiting {
			return 0, fmt.Errorf("expected waiting in the first inventory, got %+v", room)
		}
		r.sawFirst = true
		close(r.firstInventory)
	} else if !isWaiting {
		if room.Error != "" || !reflect.DeepEqual(room.Members, []string{"api"}) {
			return 0, fmt.Errorf("expected verified managed presence, got %+v", room)
		}
		r.sawReplacement = true
		r.cancel()
	}
	return len(p), nil
}

func TestInventoryAdvertisesDesiredRoomEvenWhenPresenceIsUnavailable(t *testing.T) {
	for _, backend := range []managedchat.ServerBackend{managedchat.ServerBackendVM, managedchat.ServerBackendFirecracker} {
		t.Run(string(backend), func(t *testing.T) {
			w := newPresenceWorld(t)
			w.r.Backend = backend
			p := w.worker()
			defer p.release()
			check := func(r *spacetelemetry.Room) {
				t.Helper()
				if r == nil || !r.Managed || r.RoomID != w.r.ID || r.Generation != w.r.Generation || r.VMService != backend.IsService() {
					t.Fatalf("managed declaration missing from inventory: %+v", r)
				}
			}
			waiting := w.room(p)
			check(waiting)
			if waiting.Error == "" {
				t.Fatal("fixture expected presence to be unavailable")
			}
			p.refresh(t.Context())
			check(w.room(p))
			w.r.Generation++
			changed := w.room(p)
			check(changed)
			if changed.Error != "managed presence is refreshing" {
				t.Fatalf("older presence changed its meaning: %+v", changed)
			}
			p.manifest = func() (*managedchat.Room, error) { return nil, errors.New("unavailable declaration") }
			if unknown := w.room(p); unknown == nil || unknown.RoomID != "" || unknown.Generation != 0 {
				t.Fatalf("an unreadable declaration hinted at a catalog: %+v", unknown)
			}
		})
	}
}
