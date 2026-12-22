package spacearchive

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/pelletier/go-toml/v2"
)

func pendingChatImportFixture(t *testing.T, withDatabase bool) (managedchat.Store, *spaceconfig.Bootstrap, *managedchat.Room, func() error) {
	t.Helper()
	source, originalBoot, original := chatFixture(t)
	if withDatabase {
		base, err := layout.ChatRoomRelative(original.ID)
		if err != nil {
			t.Fatal(err)
		}
		if err := safepath.WriteFile(source, filepath.Join(base, "server/data", managedchat.ServerDatabaseFile), []byte("offline database fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	state := stateFile(t)
	if err := WriteState(t.Context(), state, source, originalBoot); err != nil {
		t.Fatal(err)
	}
	sum, size, err := StateDigest(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	boot := *originalBoot
	boot.VM.Backend = "firecracker"
	boot.DiskID = managedchat.NewID()
	boot.DiskUUID = "destination-fixture"
	disk := t.TempDir()
	if err := os.Mkdir(filepath.Join(disk, "account-state"), 0700); err != nil {
		t.Fatal(err)
	}
	restore := func() error {
		if _, err := state.Seek(0, io.SeekStart); err != nil {
			return err
		}
		return RestoreState(t.Context(), state, disk, &boot, sum, size)
	}
	if err := restore(); err != nil {
		t.Fatal(err)
	}
	bundle, err := readDeclarations(source, originalBoot)
	if err != nil {
		t.Fatal(err)
	}
	if err := bundle.ReidentifyImportedChat(boot.DiskID, boot.VM.Backend); err != nil {
		t.Fatal(err)
	}
	if _, err := controller.PublishStore(disk, &boot, *bundle); err != nil {
		t.Fatal(err)
	}
	return managedchat.Store{Disk: disk, DiskID: boot.DiskID, UID: boot.UID, GID: boot.GID}, &boot, original, restore
}

func TestChatImportRemapsOnceAndCanExportBeforeFirstUse(t *testing.T) {
	store, boot, source, restore := pendingChatImportFixture(t, true)
	meta := filepath.Join(store.Disk, ".controller")
	if err := WriteState(t.Context(), io.Discard, store.Disk, boot); err == nil {
		t.Fatal("an export crossed the pending chat import")
	}
	if err := restore(); err != nil {
		t.Fatalf("copy-marker recovery: %v", err)
	}
	pending, err := loadChatImport(meta)
	if err != nil || len(pending.SourceMembers) != 1 || pending.SourceHuman != source.Human.ID || pending.Finished {
		t.Fatalf("pending import: %+v, %v", pending, err)
	}
	destination, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	expectedAccounts := make(map[string]string)
	for _, pair := range [][2]managedchat.Member{{source.Human, destination.Human}, {source.Members[0], destination.Members[0]}} {
		old, err := managedchat.AuthAccount(pair[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		new, err := managedchat.AuthAccount(pair[1].ID)
		if err != nil {
			t.Fatal(err)
		}
		expectedAccounts[old] = new
	}
	var recorded *string
	var queries, mutations int
	probeInterrupted := true
	offline := func(_ context.Context, room *managedchat.Room, input []byte) ([]byte, error) {
		if room.ID != destination.ID {
			t.Fatalf("offline command selected room %s", room.ID)
		}
		config, err := store.OfflineImportConfig(room)
		if err != nil {
			t.Fatal(err)
		}
		var selected struct {
			Database    string `toml:"database"`
			ControlUnix string `toml:"control_unix"`
			Artifacts   struct {
				ListenUnix string `toml:"listen_unix"`
			} `toml:"artifacts"`
			Accounts []struct{ Name string } `toml:"accounts"`
		}
		if err := toml.Unmarshal(config, &selected); err != nil {
			t.Fatal(err)
		}
		if selected.Database != managedchat.ServerDataMount+"/"+managedchat.ServerDatabaseFile ||
			selected.ControlUnix != managedchat.ControlMount+"/control.sock" || selected.Artifacts.ListenUnix != managedchat.EndpointMount+"/artifacts.sock" || len(selected.Accounts) != len(expectedAccounts) {
			t.Fatal("offline AIRC configuration does not carry the normal server paths and destination accounts")
		}
		if len(input) == 0 {
			queries++
			if recorded != nil && probeInterrupted {
				return nil, errors.New("fixture interrupted after the database commit")
			}
			return json.Marshal(map[string]any{"schema": 12, "room": recorded})
		}
		mutations++
		mapping := struct {
			Source      string            `toml:"source_room"`
			Destination string            `toml:"destination_room"`
			Accounts    map[string]string `toml:"accounts"`
		}{}
		decoder := toml.NewDecoder(bytes.NewReader(input)).DisallowUnknownFields()
		if err := decoder.Decode(&mapping); err != nil {
			t.Fatal(err)
		}
		if mapping.Source != chatRoomUUID(source.ID) || mapping.Destination != chatRoomUUID(destination.ID) || !reflect.DeepEqual(mapping.Accounts, expectedAccounts) {
			t.Fatalf("offline map = %+v", mapping)
		}
		recorded = &mapping.Destination
		return nil, errors.New("fixture lost the mutation reply")
	}
	if err := FinishChatImport(t.Context(), store, offline); err == nil || queries != 2 || mutations != 1 {
		t.Fatalf("interrupted remap = %v, %d queries and %d writes", err, queries, mutations)
	}
	if done, err := loadChatImport(meta); err != nil || done.Finished || len(done.SourceMembers) != 1 || done.SourceHuman != source.Human.ID {
		t.Fatalf("unconfirmed remap retired the mapping: %+v, %v", done, err)
	}
	probeInterrupted = false
	if err := FinishChatImport(t.Context(), store, offline); err != nil || queries != 3 || mutations != 1 {
		t.Fatalf("remap recovery = %v, %d queries and %d writes", err, queries, mutations)
	}
	if err := controller.ActivateStore(store.Disk); err != nil {
		t.Fatal(err)
	}
	if err := FinishChatImport(t.Context(), store, offline); err != nil || queries != 3 || mutations != 1 {
		t.Fatalf("activated store replayed import: %v", err)
	}
	if done, err := loadChatImport(meta); err != nil || !done.Finished || done.SourceHuman != "" || done.SourceMembers != nil {
		t.Fatalf("completed remap retained the account map: %+v, %v", done, err)
	}
	// The interrupted first run had already moved the grants.
	invites, refused := 0, errors.New("fixture refused an invitation")
	for _, want := range []error{refused, nil, nil} {
		if err := InviteAfterChatImport(store, func() error { invites++; return want }); !errors.Is(err, want) {
			t.Fatalf("invitations after the import = %v, want %v", err, want)
		}
	}
	if invites != 2 {
		t.Fatalf("invited %d times, want one failure and one success", invites)
	}
	var exported bytes.Buffer
	if err := WriteState(t.Context(), &exported, store.Disk, boot); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(exported.Bytes(), []byte(chatImportFile)) || !bytes.Contains(exported.Bytes(), []byte(managedchat.ServerDatabaseFile)) {
		t.Fatal("second export leaked import metadata or lost the chat database")
	}
}

func TestChatImportRefusesWrongRoomAndIncompleteMap(t *testing.T) {
	store, _, _, _ := pendingChatImportFixture(t, true)
	writes := 0
	offline := func(_ context.Context, _ *managedchat.Room, mapping []byte) ([]byte, error) {
		if len(mapping) != 0 {
			writes++
		}
		return []byte(`{"schema":12,"room":"a0000000-0000-0000-0000-000000000001"}`), nil
	}
	if err := FinishChatImport(t.Context(), store, offline); err == nil || writes != 0 {
		t.Fatalf("foreign room was remapped: %v, %d writes", err, writes)
	}
	meta := filepath.Join(store.Disk, ".controller")
	pending, err := loadChatImport(meta)
	if err != nil || pending.Finished {
		t.Fatalf("wrong-room refusal consumed the pending map: %v", err)
	}
	for _, tc := range []struct {
		name  string
		alter func(chatImport) any
	}{
		{name: "missing box identity", alter: func(record chatImport) any {
			record.SourceMembers = nil
			return record
		}},
		{name: "complete identity list with human and box exchanged", alter: func(record chatImport) any {
			record.SourceHuman, record.SourceMembers = record.SourceMembers[0], []string{record.SourceHuman}
			return record
		}},
		{name: "complete crossed account map", alter: func(record chatImport) any {
			destination, err := store.Load()
			if err != nil {
				t.Fatal(err)
			}
			oldHuman, _ := managedchat.AuthAccount(record.SourceHuman)
			oldBox, _ := managedchat.AuthAccount(record.SourceMembers[0])
			newHuman, _ := managedchat.AuthAccount(destination.Human.ID)
			newBox, _ := managedchat.AuthAccount(destination.Members[0].ID)
			return struct {
				chatImport
				Accounts map[string]string `json:"accounts"`
			}{record, map[string]string{oldHuman: newBox, oldBox: newHuman}}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(tc.alter(pending))
			if err != nil {
				t.Fatal(err)
			}
			if err := safepath.WriteFile(meta, chatImportFile, raw, 0600); err != nil {
				t.Fatal(err)
			}
			if err := FinishChatImport(t.Context(), store, func(context.Context, *managedchat.Room, []byte) ([]byte, error) {
				t.Fatal("contradictory identities reached the offline database")
				return nil, nil
			}); err == nil {
				t.Fatal("contradictory import identities were accepted")
			}
		})
	}
}

func TestChatImportKeepsLegacyAndAbsentDatabaseOnTheirExistingPath(t *testing.T) {
	for _, tc := range []struct {
		name         string
		withDatabase bool
		wantQueries  int
	}{
		{name: "schema 11", withDatabase: true, wantQueries: 1},
		{name: "no database"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, _, _, _ := pendingChatImportFixture(t, tc.withDatabase)
			queries := 0
			err := FinishChatImport(t.Context(), store, func(_ context.Context, _ *managedchat.Room, mapping []byte) ([]byte, error) {
				if len(mapping) != 0 {
					t.Fatal("the legacy database was remapped")
				}
				queries++
				return []byte(`{"schema":11,"room":null}`), nil
			})
			if err != nil || queries != tc.wantQueries {
				t.Fatalf("legacy/absent import = %v, %d queries", err, queries)
			}
			if err := InviteAfterChatImport(store, func() error { return errors.New("invited without a remap") }); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestChatRoomUUIDPreservesAllNativeIdentityBytes(t *testing.T) {
	const id = "00112233445566778899aabbccddeeff"
	const uuid = "00112233-4455-6677-8899-aabbccddeeff"
	if got := chatRoomUUID(id); got != uuid {
		t.Fatalf("room UUID = %q, want %q", got, uuid)
	}
}
