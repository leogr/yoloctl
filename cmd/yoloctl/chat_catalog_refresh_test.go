package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/hostintegration"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/vmwire"
)

// Exercise actual controller/host builders across their JSON boundary, then
// the real stream loop. This peer is a fixture, not a live AIRC server or VM.
func TestChatChannelHostCatalogShapesThroughRunChannels(t *testing.T) {
	smallPNG, _, _ := chatImageFixture(t)
	pngBytes := padChatTestPNG(smallPNG, vmwire.ChatArtifactLimit)
	for _, schema2 := range []bool{false, true} {
		t.Run(fmt.Sprint("schema2=", schema2), func(t *testing.T) {
			store, inventory := roomRuntimeFixture(t)
			var roomLimit int
			if schema2 {
				roomLimit = vmwire.ChatArtifactLimit
			}
			room, err := ensureManagedRoom(store, chatRuntimeRequest{backend: managedchat.ServerBackendVM,
				DefaultHuman: "person", newRoomArtifactMaxBytes: roomLimit,
			}, inventory)
			if err != nil {
				t.Fatal(err)
			}
			if schema2 {
				room, err = store.CreateChannel(room.ID, "#build", room.Generation, inventory)
				if err != nil {
					t.Fatal(err)
				}
			}
			room, err = store.SetHumanNickname("live-before", room.Generation, inventory)
			if err != nil {
				t.Fatal(err)
			}
			header, err := chatstream.RoomHeader(room)
			if err != nil {
				t.Fatal(err)
			}
			if header.ArtifactMaxBytes != roomLimit {
				t.Fatalf("opening room limit = %d, want %d", header.ArtifactMaxBytes, roomLimit)
			}
			// The stream probes the confined client's capabilities after building
			// RoomHeader. Catalog reads do not carry those connection capabilities.
			// runControllerChatStream registers the saved nickname itself; a
			// later save changes only the catalog until an explicit reconnect.
			header.Attachments = true
			header.SystemLocal = true
			toCatalog := func(r *managedchat.Room) chatstream.Catalog {
				t.Helper()
				snapshot, err := channelSnapshot(managedchat.Status{Room: r})
				if err != nil {
					t.Fatal(err)
				}
				raw, err := json.Marshal(snapshot)
				if err != nil {
					t.Fatal(err)
				}
				var decoded chatChannelSnapshot
				if err := json.Unmarshal(raw, &decoded); err != nil {
					t.Fatal(err)
				}
				// This is the exact projection used by readChatChannelCatalogTarget.
				return chatChannelCatalog(decoded)
			}
			equal := toCatalog(room)
			stale := toCatalog(room)
			stale.Header.Generation-- // Still a valid positive generation.
			room, err = store.SetHumanNickname("saved-after", room.Generation, inventory)
			if err != nil {
				t.Fatal(err)
			}
			saved := toCatalog(room)
			desired, err := readDesiredChatCatalog(t.Context(), store)
			if err != nil {
				t.Fatal(err)
			}
			catalogs := make(chan chatstream.Catalog, 4)
			for _, catalog := range []chatstream.Catalog{equal, stale, saved, desired.catalog()} {
				catalogs <- catalog
			}
			hostRead, peerWrite := io.Pipe()
			peerRead, hostWrite := io.Pipe()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			peerDone := make(chan error, 1)
			go func() {
				defer func() { _ = peerRead.Close(); _ = peerWrite.Close() }()
				enc := json.NewEncoder(peerWrite)
				// RunChannels decodes the real RoomHeader's JSON wire shape.
				if err := enc.Encode(header); err != nil {
					peerDone <- err
					return
				}
				if err := enc.Encode(map[string]any{"event": "ready", "version": 2, "epoch": "host-shapes", "account": header.SelfAccount, "nick": header.Nick, "multiline": map[string]int{"max_bytes": 65536, "max_lines": 1000}}); err != nil {
					peerDone <- err
					return
				}
				dec := json.NewDecoder(peerRead)
				for {
					var request chatstream.Request
					if err := dec.Decode(&request); err != nil {
						peerDone <- nil
						return
					}
					if request.Op != "read" {
						peerDone <- fmt.Errorf("catalog refresh issued unsolicited %s", request.Op)
						return
					}
					if err := enc.Encode(map[string]any{"id": request.ID, "ok": true, "result": map[string]any{"epoch": "host-shapes", "events": []any{}, "next": 0, "latest": 0}}); err != nil {
						peerDone <- nil
						return
					}
				}
			}()
			accepted, refused, savedCount := 0, 0, 0
			var lastHeader chatstream.Header
			err = chatstream.RunChannels(ctx, hostRead, hostWrite, make(chan chatstream.Send), nil, nil, catalogs, func(event chatstream.Event) {
				if event.Kind != "catalog" {
					return
				}
				if event.State == "refused" {
					refused++
				} else if event.Catalog != nil {
					lastHeader = event.Catalog.Header
					if lastHeader.ArtifactMaxBytes != header.ArtifactMaxBytes {
						t.Errorf("catalog generation %d room limit = %d, want %d", lastHeader.Generation, lastHeader.ArtifactMaxBytes, header.ArtifactMaxBytes)
					}
					if !event.Catalog.Header.Attachments || !event.Catalog.Header.SystemLocal {
						t.Error("catalog refresh dropped the stream's connection capabilities")
					}
					if accepted == 0 && event.Catalog.Header.Nick != "live-before" {
						t.Errorf("the stream's own catalog must carry the saved nickname, not %q", event.Catalog.Header.Nick)
					}
					accepted++
					if event.Catalog.Header.Nick == "saved-after" {
						savedCount++
					}
				}
				if accepted == 4 && refused == 1 {
					cancel()
				}
			})
			if accepted != 4 || refused != 1 || savedCount != 2 {
				t.Fatalf("actual header/catalog shape drift: accepted=%d refused=%d saved=%d err=%v", accepted, refused, savedCount, err)
			}
			if err := <-peerDone; err != nil {
				t.Fatal(err)
			}

			link := &chatLink{}
			_, members := chatIdentities(header)
			session := &chatSession{
				ctx: t.Context(), header: header, link: link, members: members,
				target: controllerTarget{Space: "work", DiskID: header.DiskID},
			}
			session.target.Call = func(context.Context, controller.Request, controller.ClientIO) error {
				t.Fatal("paste called the controller")
				return nil
			}
			if !session.adoptCatalogFor(link, lastHeader) {
				t.Fatal("the current link refused the last accepted catalog")
			}
			var opts chatui.Options
			configureChatImages(session, &opts, true, func(context.Context) (hostintegration.ClipboardImage, error) {
				return hostintegration.ClipboardImage{Data: pngBytes}, nil
			})
			prepared := opts.ReadImage(chatui.ImageRequest{ID: "draft", Channel: "#space"})().(chatui.ImagePreparedMsg)
			if roomLimit == vmwire.ChatArtifactLimit {
				if prepared.Err != nil || prepared.Token == "" || !bytes.Equal(prepared.Data, pngBytes) {
					t.Fatalf("8 MiB paste after refresh: bytes=%d token issued=%t err=%v", len(prepared.Data), prepared.Token != "", prepared.Err)
				}
			} else {
				const want = "this room accepts files up to 4 MiB; paste a smaller PNG"
				if prepared.Err == nil || prepared.Err.Error() != want || prepared.Token != "" || len(prepared.Data) != 0 {
					t.Fatalf("4 MiB room did not refuse 8 MiB paste: bytes=%d token issued=%t err=%v", len(prepared.Data), prepared.Token != "", prepared.Err)
				}
			}
		})
	}
}
