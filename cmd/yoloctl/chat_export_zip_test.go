package main

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
)

func TestChatExportZIPTargets(t *testing.T) {
	t.Chdir(t.TempDir())
	options := map[string]string{"attachments": "true", "format": "jsonl"}
	p, err := exportPlan(t, options)
	if err != nil || !slices.Equal(p.channels, []string{"#space", "#ux"}) ||
		p.targets["#space"] != "chat-dev-space-20261113T140207Z.zip" || p.targets["#ux"] != "chat-dev-ux-20261113T140207Z.zip" {
		t.Fatalf("default ZIP plan %+v, error %v", p, err)
	}
	p, err = exportPlan(t, options, "ux", "space", "#ux")
	if err != nil || !slices.Equal(p.channels, []string{"#ux", "#space"}) {
		t.Fatalf("selected ZIP plan %+v, error %v", p, err)
	}
	options["output"] = "chosen-name"
	p, err = exportPlan(t, options, "ux")
	if err != nil || p.targets["#ux"] != "chosen-name" {
		t.Fatalf("named ZIP plan %+v, error %v", p, err)
	}
	options["output"] = "-"
	if _, err := exportPlan(t, options, "ux"); err == nil || !strings.Contains(err.Error(), "--attachments") {
		t.Fatalf("ZIP stdout error %v", err)
	}
}

func TestChatExportZIPVerifiesChannelAndFetchesOnlySelectedFiles(t *testing.T) {
	data, req, room := readFixture(t)
	header, err := chatstream.RoomHeader(room)
	if err != nil {
		t.Fatal(err)
	}
	// The stream driver normalizes the legacy room before emitting its catalog.
	header.Channels = room.ChannelCatalog()
	target := filepath.Join(t.TempDir(), "channel.zip")
	plan := chatExportPlan{
		room: room, space: "dev", format: "jsonl", since: exportNow, exported: exportNow,
		targets: map[string]string{req.Channel: target},
	}
	req.Export = true
	fetched := 0
	plan.fetchArtifact = func(_ context.Context, got chatArtifactReadRequest) ([]byte, error) {
		fetched++
		if got != req {
			t.Fatalf("fetched %+v, want %+v", got, req)
		}
		return data, nil
	}
	artifact := chatstream.Artifact{ID: req.Artifact, Bytes: req.Bytes, SHA256: req.SHA256, Name: "picture.png"}
	result := chatstream.ExportResult{
		Channel: req.Channel, Catalog: &chatstream.Catalog{Header: header}, Messages: []chatstream.Message{
			{ID: "outside-window", Artifact: &artifact, Time: exportNow.Add(-time.Second)},
			{ID: "local-system-record", Artifact: &artifact, Time: exportNow, System: &chatstream.SystemRecord{}},
			{ID: req.MessageID, Artifact: &artifact, Time: exportNow},
		},
	}
	const changed = "e9be40ef-214c-4c32-bd21-a63b521bdfec"
	for i := range result.Catalog.Header.Channels {
		if result.Catalog.Header.Channels[i].Name == req.Channel {
			result.Catalog.Header.Channels[i].ID = changed
		}
	}
	var report bytes.Buffer
	if err := writeChatExportZIP(t.Context(), plan, result, &report); err == nil || !strings.Contains(err.Error(), "channel identity changed") || fetched != 0 {
		t.Fatalf("changed channel: fetched %d, error %v", fetched, err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("target after changed channel: %v", err)
	}
	for i := range result.Catalog.Header.Channels {
		if result.Catalog.Header.Channels[i].Name == req.Channel {
			result.Catalog.Header.Channels[i].ID = req.ChannelID
		}
	}
	if err := writeChatExportZIP(t.Context(), plan, result, &report); err != nil || fetched != 1 {
		t.Fatalf("valid channel: fetched %d, error %v", fetched, err)
	}
	if want := req.Channel + ": 1 messages and 1 files written to " + target + "\n"; report.String() != want {
		t.Fatalf("report %q, want %q", report.String(), want)
	}
	archive, err := zip.OpenReader(target)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = archive.Close() })
	if len(archive.File) != 2 || archive.File[1].Name != "transcript.jsonl" {
		t.Fatalf("archive files %v", archive.File)
	}
}

func TestChatExportZIPLegacySelectorsWithoutArtifactSupport(t *testing.T) {
	t.Chdir(t.TempDir())
	_, req, room := readFixture(t)
	header, err := chatstream.RoomHeader(room)
	if err != nil {
		t.Fatal(err)
	}
	// The legacy wire header omits Channels. The driver's catalog event has them.
	header.Channels = room.ChannelCatalog()
	for _, tc := range []struct {
		name, selector, output, target string
	}{
		{"all", "", "", "chat-dev-space-20261113T140207Z.zip"},
		{"explicit", "space", "saved.zip", "saved.zip"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := newChatExportCmd()
			for flag, value := range map[string]string{"attachments": "true", "channel": tc.selector, "output": tc.output} {
				if value != "" {
					if err := cmd.Flags().Set(flag, value); err != nil {
						t.Fatal(err)
					}
				}
			}
			plan, err := planChatExport(cmd, "dev", room, exportNow)
			if err != nil || !slices.Equal(plan.channels, []string{"#space"}) || plan.targets["#space"] != tc.target {
				t.Fatalf("plan %+v, error %v", plan, err)
			}
			plan.since = exportNow
			reads := 0
			plan.fetchArtifact = func(context.Context, chatArtifactReadRequest) ([]byte, error) {
				reads++
				return nil, errors.New("old AIRC has no export download feature")
			}
			filtered := chatstream.Artifact{ID: req.Artifact, Bytes: req.Bytes, SHA256: req.SHA256, Name: "old.png"}
			result := chatstream.ExportResult{
				Channel: "#space", Catalog: &chatstream.Catalog{Header: header}, Messages: []chatstream.Message{
					{ID: req.MessageID, Artifact: &filtered, Time: exportNow.Add(-time.Second)},
					{ID: "selected", Text: "keep this message", Time: exportNow},
				},
			}
			if err := writeChatExportZIP(t.Context(), plan, result, io.Discard); err != nil || reads != 0 {
				t.Fatalf("legacy ZIP with no selected files: reads %d, error %v", reads, err)
			}
			z, err := zip.OpenReader(tc.target)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = z.Close() })
			if len(z.File) != 1 || z.File[0].Name != "transcript.txt" {
				t.Fatalf("archive entries %v", z.File)
			}
			transcript, err := z.Open("transcript.txt")
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = transcript.Close() }()
			raw, err := io.ReadAll(transcript)
			if err != nil || !bytes.Contains(raw, []byte("keep this message")) || bytes.Contains(raw, []byte("old.png")) {
				t.Fatalf("transcript %q, error %v", raw, err)
			}
		})
	}
}

func TestChatExportZIPFinalDownloadPreservesEarlierAndPreviousZIPs(t *testing.T) {
	for _, reason := range []string{"disconnect", "interrupt"} {
		t.Run(reason, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			_, req, room := readFixture(t)
			room.Channels = append(room.ChannelCatalog(), managedchat.Channel{
				Name: "#ux", ID: managedchat.NewID(), Members: []string{room.Human.ID},
			})
			room.Schema = 2
			header, err := chatstream.RoomHeader(room)
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			first, last := filepath.Join(dir, "space.zip"), filepath.Join(dir, "ux.zip")
			cmd := newChatExportCmd()
			for flag, value := range map[string]string{"attachments": "true", "force": "true", "output": dir} {
				if err := cmd.Flags().Set(flag, value); err != nil {
					t.Fatal(err)
				}
			}
			plan, err := planChatExport(cmd, "dev", room, exportNow)
			if err != nil {
				t.Fatal(err)
			}
			plan.targets["#space"], plan.targets["#ux"] = first, last
			// Save an actual previous ZIP for the last channel.
			catalog := &chatstream.Catalog{Header: header}
			old := chatstream.ExportResult{Channel: "#ux", Catalog: catalog, Messages: []chatstream.Message{
				{ID: "old", Text: "contents of the previous #ux export", Time: exportNow},
			}}
			if err := writeChatExportZIP(ctx, plan, old, io.Discard); err != nil {
				t.Fatal(err)
			}
			previous, err := os.ReadFile(last)
			if err != nil {
				t.Fatal(err)
			}

			events := make(chan chatstream.Event, 16)
			events <- chatstream.Event{Kind: "connection", Connected: true}
			events <- chatstream.Event{Kind: "catalog", Catalog: catalog}
			events <- chatstream.Event{Kind: "membership", Channel: "#space", State: "joined"}
			events <- chatstream.Event{Kind: "history-latest", Channel: "#space"}
			older := make(chan chatstream.HistoryRequest)
			actions := make(chan chatstream.Action)
			parted := make(chan struct{})
			artifact := chatstream.Artifact{ID: req.Artifact, Bytes: req.Bytes, SHA256: req.SHA256, Name: "held.png"}
			go func() {
				for {
					select {
					case <-ctx.Done():
						return
					case action := <-actions:
						state := "left"
						if action.Kind == "join" {
							state = "joined"
						}
						events <- chatstream.Event{Kind: "membership", Channel: action.Channel, State: state}
						events <- chatstream.Event{Kind: "control", ID: action.ID, Channel: action.Channel, Action: action.Kind, State: "confirmed"}
						switch action.Kind {
						case "join":
							events <- chatstream.Event{Kind: "message", Message: chatstream.Message{ID: req.MessageID, Channel: "#ux", Replay: true, Artifact: &artifact}}
							events <- chatstream.Event{Kind: "history-latest", Channel: "#ux"}
						case "part":
							close(parted)
						}
					case page := <-older:
						events <- chatstream.Event{Kind: "history-page", ID: page.ID, Channel: page.Channel}
					}
				}
			}()
			disconnected := errors.New("fixture history connection ended")
			var reached bool
			hello := controller.Hello{Protocol: controller.ProtocolVersion, Bundle: "fixture", Space: plan.space, Generation: "generation"}
			target := controllerTarget{Space: plan.space, Call: func(fetchCtx context.Context, request controller.Request, streams controller.ClientIO) error {
				client, peer := net.Pipe()
				done := make(chan error, 1)
				go func() {
					defer func() { _ = peer.Close() }()
					wire := controller.NewWire(peer, peer)
					frame, err := wire.Read()
					if err != nil || frame.Type != "hello" {
						done <- fmt.Errorf("artifact handshake: %s, %v", frame.Type, err)
						return
					}
					if err := wire.Write(controller.Frame{Type: "hello", Hello: &hello}); err != nil {
						done <- err
						return
					}
					frame, err = wire.Read()
					if err != nil || frame.Type != "request" || frame.Request == nil {
						done <- fmt.Errorf("artifact request frame: %s, %v", frame.Type, err)
						return
					}
					got, err := decodeChatArtifactReadRequest(*frame.Request)
					if err != nil || !got.Export || got.Channel != "#ux" || got.ChannelID != room.Channels[1].ID || got.MessageID != req.MessageID {
						done <- fmt.Errorf("unexpected held artifact request: %+v, %v", got, err)
						return
					}
					reached = true
					if reason == "disconnect" {
						events <- chatstream.Event{Kind: "connection", Err: disconnected}
					} else {
						cancel()
					}
					<-fetchCtx.Done()
					done <- nil
				}()
				err := controller.Call(fetchCtx, client, hello, request, streams)
				if peerErr := <-done; peerErr != nil {
					return peerErr
				}
				return err
			}}
			plan.fetchArtifact = func(fetchCtx context.Context, got chatArtifactReadRequest) ([]byte, error) {
				select {
				case <-parted:
					return fetchChatExportArtifact(fetchCtx, target, got)
				case <-fetchCtx.Done():
					return nil, fetchCtx.Err()
				}
			}
			var report bytes.Buffer
			var results []bool
			err = chatstream.ExportWithSave(ctx, events, older, actions, "#space", plan.channels,
				func(ctx context.Context, result chatstream.ExportResult) error {
					return writeChatExportZIP(ctx, plan, result, &report)
				},
				func(result chatstream.ExportResult) {
					results = append(results, finishChatExportChannel(plan, result, io.Discard, &report))
				})
			want := error(context.Canceled)
			if reason == "disconnect" {
				want = disconnected
			}
			if !reached || !errors.Is(err, want) || !slices.Equal(results, []bool{true, false}) {
				t.Fatalf("download reached %t, results %v, error %v, report %q", reached, results, err, report.String())
			}
			z, err := zip.OpenReader(first)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = z.Close() })
			current, err := os.ReadFile(last)
			if err != nil || !bytes.Equal(current, previous) {
				t.Fatalf("previous ZIP was changed: %v", err)
			}
			failure := "export interrupted"
			if reason == "disconnect" {
				failure = "the chat connection ended"
			}
			if !strings.Contains(report.String(), "written to "+first) ||
				!strings.Contains(report.String(), "#ux: export failed: "+failure+"\n") ||
				strings.Contains(report.String(), "written to "+last) {
				t.Fatalf("unexpected report %q", report.String())
			}
		})
	}
}

func TestChatExportZIPRefusedPartPreventsDownload(t *testing.T) {
	_, req, room := readFixture(t)
	header, err := chatstream.RoomHeader(room)
	if err != nil {
		t.Fatal(err)
	}
	header.Channels = room.ChannelCatalog()
	target := filepath.Join(t.TempDir(), "space.zip")
	plan := chatExportPlan{
		room: room, space: "dev", format: "text", attachments: true,
		targets: map[string]string{req.Channel: target},
		fetchArtifact: func(context.Context, chatArtifactReadRequest) ([]byte, error) {
			t.Fatal("download attempted after an unconfirmed PART")
			return nil, nil
		},
	}
	artifact := chatstream.Artifact{ID: req.Artifact, Bytes: req.Bytes, SHA256: req.SHA256, Name: "picture.png"}
	result := chatstream.ExportResult{
		Channel: req.Channel, Catalog: &chatstream.Catalog{Header: header}, Joined: true, PartErr: errors.New("PART refused"),
		Messages: []chatstream.Message{{ID: req.MessageID, Artifact: &artifact}},
	}
	if err := writeChatExportZIP(t.Context(), plan, result, io.Discard); err == nil || !strings.Contains(err.Error(), "leaving the temporary channel was not confirmed") {
		t.Fatalf("unconfirmed PART: %v", err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("target after unconfirmed PART: %v", err)
	}
	// No file is requested when the transcript has no selected attachments.
	result.Messages = nil
	if err := writeChatExportZIP(t.Context(), plan, result, io.Discard); err != nil {
		t.Fatal(err)
	}
}

func TestFetchChatExportArtifactReportsOldClientRemedy(t *testing.T) {
	for _, tc := range []struct {
		name    string
		backend managedchat.ServerBackend
		remedy  string
	}{
		{"legacy box", "", "yoloctl box reconcile 'chat' --space 'work' --rebuild"},
		{"VM service", managedchat.ServerBackendVM, "yoloctl space upgrade 'work'"},
		{"Firecracker service", managedchat.ServerBackendFirecracker, "yoloctl space upgrade 'work'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, request, room := readFixture(t)
			request.Export = true
			room.Backend = tc.backend
			conn := &imageTestConnection{features: `"artifact-cli"`}
			target := controllerTarget{Space: "work", Call: func(ctx context.Context, req controller.Request, streams controller.ClientIO) error {
				got, err := decodeChatArtifactReadRequest(req)
				if err != nil || got != request {
					t.Fatalf("request %+v, error %v", got, err)
				}
				_, err = executeChatArtifactRead(ctx, req.Space, got, room, conn, func() error {
					t.Fatal("older client reached artifact authorization")
					return nil
				})
				if err == nil {
					t.Fatal("older artifact client was accepted")
				}
				return &controller.ExitError{Status: controllerInternalStatus(streams.Err, err)}
			}}
			raw, err := fetchChatExportArtifact(t.Context(), target, request)
			var remote *controller.ExitError
			if len(raw) != 0 || !errors.As(err, &remote) || remote.Status != 2 || !strings.Contains(err.Error(), tc.remedy) {
				t.Fatalf("bytes %d, error %v, want remedy %q", len(raw), err, tc.remedy)
			}
			if tc.backend.IsService() && (strings.Contains(err.Error(), "box reconcile") || strings.Contains(err.Error(), "--update-vm-image")) {
				t.Fatalf("unexpected remedy for service: %v", err)
			}
		})
	}
}

func TestFetchChatExportArtifactDistinguishesOmittedAndEmpty(t *testing.T) {
	_, request, _ := readFixture(t)
	request.Export = true
	request.Bytes, request.SHA256 = 0, chatImageHash(nil)
	for _, tc := range []struct {
		name   string
		frame  []byte
		worker error
		omit   bool
		fail   bool
	}{
		{name: "expired", omit: true},
		{name: "stored empty", frame: make([]byte, 4)},
		{name: "failed empty output", worker: errors.New("artifact download failed"), fail: true},
		{name: "failed after frame", frame: make([]byte, 4), worker: io.ErrUnexpectedEOF, fail: true},
		{name: "partial frame", frame: make([]byte, 3), fail: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := controllerTarget{Space: "work", Call: func(_ context.Context, req controller.Request, streams controller.ClientIO) error {
				got, err := decodeChatArtifactReadRequest(req)
				if err != nil || got != request {
					t.Fatalf("request %+v, error %v", got, err)
				}
				if _, err := streams.Out.Write(tc.frame); err != nil {
					return err
				}
				return tc.worker
			}}
			data, err := fetchChatExportArtifact(t.Context(), target, request)
			if tc.fail {
				if err == nil || data != nil {
					t.Fatalf("failed read yielded %#v, error %v", data, err)
				}
			} else if err != nil || len(data) != 0 || (data == nil) != tc.omit {
				t.Fatalf("read yielded %#v, error %v, omit %t", data, err, tc.omit)
			}
		})
	}
}
