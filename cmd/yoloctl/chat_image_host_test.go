package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/hostintegration"
	"github.com/leogr/yoloctl/internal/managedchat"
)

func chatImageHostFixture(t *testing.T) (*chatSession, []byte) {
	t.Helper()
	p, _, room := chatImageFixture(t)
	header, err := chatstream.RoomHeader(room)
	if err != nil {
		t.Fatal(err)
	}
	return &chatSession{ctx: t.Context(), header: header, link: &chatLink{}, target: controllerTarget{Space: "work", DiskID: header.DiskID}}, p
}

func TestChatImageClipboardOffAndOperatorNeverRead(t *testing.T) {
	for _, operator := range []bool{false, true} {
		s, _ := chatImageHostFixture(t)
		s.target.Operator = operator
		var opts chatui.Options
		configureChatImages(s, &opts, operator, func(context.Context) (hostintegration.ClipboardImage, error) {
			t.Fatal("desktop read without host clipboard authority")
			return hostintegration.ClipboardImage{}, nil
		})
		if opts.ReadImage != nil || opts.UploadImage != nil {
			t.Fatal("clipboard-off/operator callback installed")
		}
	}
}

func TestChatImagePreparationDoesNotPublishOrLeakPath(t *testing.T) {
	s, p := chatImageHostFixture(t)
	calls := 0
	s.target.Call = func(context.Context, controller.Request, controller.ClientIO) error {
		t.Fatal("paste published")
		return nil
	}
	var opts chatui.Options
	configureChatImages(s, &opts, true, func(context.Context) (hostintegration.ClipboardImage, error) {
		calls++
		return hostintegration.ClipboardImage{Data: p, Path: "/private/secret-source.png"}, nil
	})
	cmd := opts.ReadImage(chatui.ImageRequest{ID: "draft1", Channel: "#space"})
	if calls != 0 {
		t.Fatal("callback construction read desktop")
	}
	prepared := cmd().(chatui.ImagePreparedMsg)
	if calls != 1 || prepared.Err != nil || prepared.ID != "draft1" || prepared.Width != 2 || prepared.Height != 2 || !bytes.Equal(prepared.Data, p) || strings.Contains(prepared.Name, "secret") || prepared.Name != "paste-"+prepared.Token+".png" {
		t.Fatal(prepared, calls)
	}
}

func TestChatImagePreparationPreservesNoImageAndRejectsInvalidOrLarge(t *testing.T) {
	for _, test := range []struct {
		name string
		data []byte
		err  error
	}{
		{"no image", nil, hostintegration.ErrNoImage},
		{"invalid", []byte("file:///private/secret.png"), nil},
		{"oversized", make([]byte, chatImageLimit+1), nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, _ := chatImageHostFixture(t)
			var opts chatui.Options
			configureChatImages(s, &opts, true, func(context.Context) (hostintegration.ClipboardImage, error) {
				return hostintegration.ClipboardImage{Data: test.data}, test.err
			})
			prepared := opts.ReadImage(chatui.ImageRequest{ID: "draft1", Channel: "#space"})().(chatui.ImagePreparedMsg)
			if prepared.Err == nil || len(prepared.Data) != 0 || prepared.Token != "" || test.err != nil && !errors.Is(prepared.Err, test.err) {
				t.Fatal(prepared)
			}
		})
	}
}

// The host never times a staging: the call has no deadline of its own and
// ends with the session. A typed failure reaches the view as data; nothing
// is attempted twice.
func TestChatImageHostConfirmedAndUncertainAttemptsCannotReplay(t *testing.T) {
	for _, outcome := range []string{"confirmed", "lost reply", "forged reply", "typed failure"} {
		t.Run(outcome, func(t *testing.T) {
			s, p := chatImageHostFixture(t)
			session, end := context.WithCancel(t.Context())
			s.ctx = session
			calls := 0
			s.target.Call = func(ctx context.Context, req controller.Request, streams controller.ClientIO) error {
				calls++
				if _, ok := ctx.Deadline(); ok {
					t.Fatal("the host times the staging")
				}
				end()
				if ctx.Err() == nil {
					t.Fatal("closing the view does not cancel the staging")
				}
				input, err := decodeChatImageRequest(req)
				if err != nil {
					t.Fatal(err)
				}
				data, err := readChatImage(streams.In, input)
				if err != nil || !bytes.Equal(data, p) {
					t.Fatal(err)
				}
				switch outcome {
				case "lost reply":
					return &controller.OutcomeUnknown{ID: req.ID, Cause: io.ErrUnexpectedEOF}
				case "typed failure":
					return json.NewEncoder(streams.Out).Encode(chatImageResult{RequestID: req.ID, PublicationToken: input.PublicationToken,
						chatImageFailure: chatImageFailure{Kind: "resolve_refused", Phase: "resolve", UploadID: testUploadID, Status: 404, Code: "not-found"}})
				}
				result, err := decodeChatImageStageReply(chatUploadReply(input), input, req.ID)
				if err != nil {
					t.Fatal(err)
				}
				if outcome == "forged reply" {
					result.PublicationToken = managedchat.NewID()
				}
				return json.NewEncoder(streams.Out).Encode(result)
			}
			var opts chatui.Options
			configureChatImages(s, &opts, true, func(context.Context) (hostintegration.ClipboardImage, error) {
				return hostintegration.ClipboardImage{Data: p}, nil
			})
			prepared := opts.ReadImage(chatui.ImageRequest{ID: "draft1", Channel: "#space"})().(chatui.ImagePreparedMsg)
			upload := chatui.ImageUpload{Channel: prepared.Channel, Token: prepared.Token, Data: prepared.Data}
			got := opts.UploadImage(upload)().(chatui.ImageUploadedMsg)
			want := map[string]chatui.Delivery{"confirmed": chatui.Confirmed, "typed failure": chatui.Rejected}[outcome]
			if want == "" {
				want = chatui.Uncertain
			}
			if got.State != want || got.RequestID == "" || got.Token != prepared.Token || calls != 1 {
				t.Fatal(got, calls)
			}
			if outcome == "typed failure" && (got.Failure == nil || *got.Failure != (chatui.ImageFailure{Kind: "resolve_refused", Phase: "resolve", UploadID: testUploadID, Status: 404, Code: "not-found"}) || got.Err != nil) {
				t.Fatalf("the typed result reaches the view as data: %+v", got)
			}
			if outcome == "lost reply" && (got.Failure != nil || got.Err == nil || strings.Contains(got.Err.Error(), "history")) {
				t.Fatalf("a lost reply is unverified, with no history advice: %+v", got)
			}
			again := opts.UploadImage(upload)().(chatui.ImageUploadedMsg)
			if again.State != chatui.Rejected || calls != 1 || strings.Contains(again.Err.Error(), "history") {
				t.Fatal("attempt replayed", again, calls)
			}
		})
	}
}

func TestChatImagePreparationAndUploadRejectReconnectedStream(t *testing.T) {
	s, p := chatImageHostFixture(t)
	var opts chatui.Options
	configureChatImages(s, &opts, true, func(context.Context) (hostintegration.ClipboardImage, error) {
		s.mu.Lock()
		s.link = &chatLink{}
		s.mu.Unlock()
		return hostintegration.ClipboardImage{Data: p}, nil
	})
	got := opts.ReadImage(chatui.ImageRequest{ID: "draft1", Channel: "#space"})().(chatui.ImagePreparedMsg)
	if got.Err == nil || got.Token != "" {
		t.Fatal("stale read prepared", got)
	}
	configureChatImages(s, &opts, true, func(context.Context) (hostintegration.ClipboardImage, error) {
		return hostintegration.ClipboardImage{Data: p}, nil
	})
	got = opts.ReadImage(chatui.ImageRequest{ID: "draft2", Channel: "#space"})().(chatui.ImagePreparedMsg)
	s.link = &chatLink{}
	s.target.Call = func(context.Context, controller.Request, controller.ClientIO) error {
		t.Fatal("stale image published")
		return nil
	}
	uploaded := opts.UploadImage(chatui.ImageUpload{Channel: got.Channel, Token: got.Token, Data: got.Data})().(chatui.ImageUploadedMsg)
	if uploaded.State != chatui.Rejected || uploaded.Err == nil {
		t.Fatal(uploaded)
	}
}

func TestChatImagePreparedMetadataBound(t *testing.T) {
	s, p := chatImageHostFixture(t)
	var opts chatui.Options
	configureChatImages(s, &opts, true, func(context.Context) (hostintegration.ClipboardImage, error) {
		return hostintegration.ClipboardImage{Data: p}, nil
	})
	first := opts.ReadImage(chatui.ImageRequest{ID: "first", Channel: "#space"})().(chatui.ImagePreparedMsg)
	for range chatImageDraftLimit {
		if got := opts.ReadImage(chatui.ImageRequest{ID: "next", Channel: "#space"})().(chatui.ImagePreparedMsg); got.Err != nil {
			t.Fatal(got.Err)
		}
	}
	s.target.Call = func(context.Context, controller.Request, controller.ClientIO) error {
		t.Fatal("evicted draft published")
		return nil
	}
	got := opts.UploadImage(chatui.ImageUpload{Channel: first.Channel, Token: first.Token, Data: first.Data})().(chatui.ImageUploadedMsg)
	if got.State != chatui.Rejected {
		t.Fatal(got)
	}
}

func TestChatImageSingleClipboardReadAndPathlessFailure(t *testing.T) {
	s, _ := chatImageHostFixture(t)
	var opts chatui.Options
	started, finish := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	configureChatImages(s, &opts, true, func(context.Context) (hostintegration.ClipboardImage, error) {
		calls.Add(1)
		close(started)
		<-finish
		return hostintegration.ClipboardImage{}, errors.New("open /private/copied-secret.png: denied")
	})
	done := make(chan chatui.ImagePreparedMsg, 1)
	first := opts.ReadImage(chatui.ImageRequest{ID: "first", Channel: "#space"})
	go func() { done <- first().(chatui.ImagePreparedMsg) }()
	<-started
	second := opts.ReadImage(chatui.ImageRequest{ID: "second", Channel: "#space"})().(chatui.ImagePreparedMsg)
	if second.Err == nil || calls.Load() != 1 {
		t.Fatal("concurrent desktop read admitted", second, calls.Load())
	}
	close(finish)
	result := <-done
	if result.Err == nil || strings.Contains(result.Err.Error(), "/private") || result.Token != "" {
		t.Fatal("desktop path disclosed or failed read retained", result)
	}
}

func TestChatImageMissingChannelDoesNotReadClipboard(t *testing.T) {
	s, _ := chatImageHostFixture(t)
	var opts chatui.Options
	configureChatImages(s, &opts, true, func(context.Context) (hostintegration.ClipboardImage, error) {
		t.Fatal("invalid channel invoked desktop")
		return hostintegration.ClipboardImage{}, nil
	})
	result := opts.ReadImage(chatui.ImageRequest{ID: "draft", Channel: "#unknown"})().(chatui.ImagePreparedMsg)
	if result.Err == nil || result.Token != "" {
		t.Fatal(result)
	}
}

func TestChatPasteStagesEachClipboardSnapshot(t *testing.T) {
	for _, test := range []struct {
		name  string
		count int
		pause time.Duration
	}{
		{name: "two consecutive pastes", count: 2},
		{name: "six pastes after composing for eleven minutes", count: 6, pause: 11 * time.Minute},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				checkChatPasteSnapshots(t, test.count, test.pause)
			})
		})
	}
}

func checkChatPasteSnapshots(t *testing.T, count int, pause time.Duration) {
	t.Helper()
	s, _ := chatImageHostFixture(t)
	pastes := make([][]byte, count)
	var labels []string
	var maxSize int
	for i := range pastes {
		pixels := image.NewNRGBA(image.Rect(0, 0, 2, 2))
		pixels.SetNRGBA(0, 0, color.NRGBA{B: uint8(i + 1), A: 255})
		var pngBytes bytes.Buffer
		if err := png.Encode(&pngBytes, pixels); err != nil {
			t.Fatal(err)
		}
		pastes[i] = pngBytes.Bytes()
		maxSize = max(maxSize, len(pastes[i]))
		labels = append(labels, fmt.Sprintf("[Image #%d]", i+1))
	}
	clipboard := make([]byte, maxSize)
	var stageIDs []string
	var sends []chatui.Outgoing
	s.target.Call = func(_ context.Context, req controller.Request, streams controller.ClientIO) error {
		input, err := decodeChatImageRequest(req)
		if err != nil {
			t.Fatal(err)
		}
		data, err := readChatImage(streams.In, input)
		if err != nil || len(stageIDs) >= count || !bytes.Equal(data, pastes[len(stageIDs)]) {
			t.Fatalf("stage %d did not contain its own clipboard capture: %v", len(stageIDs)+1, err)
		}
		id := fmt.Sprintf("616fd98a-70e3-470a-b182-bd6e44f99e%02x", len(stageIDs))
		stageIDs = append(stageIDs, id)
		return json.NewEncoder(streams.Out).Encode(chatImageResult{
			RequestID: req.ID, PublicationToken: input.PublicationToken, ID: id,
			Bytes: input.Bytes, SHA256: input.SHA256, Staged: true,
		})
	}
	opts := chatui.Options{
		RoomID: s.header.RoomID, Space: "work", Channel: "#space", Nick: s.header.Nick, Account: s.header.SelfAccount,
		Send: func(out chatui.Outgoing) tea.Cmd { sends = append(sends, out); return nil },
	}
	reads := 0
	configureChatImages(s, &opts, true, func(context.Context) (hostintegration.ClipboardImage, error) {
		if reads >= count {
			t.Fatal("send reread the clipboard")
		}
		n := copy(clipboard, pastes[reads])
		reads++
		return hostintegration.ClipboardImage{Data: clipboard[:n]}, nil
	})
	// Capture host commands so each read can finish before the next key,
	// as in the actual event loop.
	var pending tea.Cmd
	read, upload := opts.ReadImage, opts.UploadImage
	opts.ReadImage = func(req chatui.ImageRequest) tea.Cmd { pending = read(req); return nil }
	opts.UploadImage = func(req chatui.ImageUpload) tea.Cmd { pending = upload(req); return nil }
	m := chatui.New(opts)
	t.Cleanup(m.CloseLinks)
	m.Update(chatui.ConnectionMsg{Connected: true, Attachments: true})
	for range pastes {
		m.Update(tea.KeyPressMsg{Code: 'v', Mod: tea.ModCtrl})
		if pending == nil {
			t.Fatal("Ctrl+V did not request a clipboard capture")
		}
		msg := pending().(chatui.ImagePreparedMsg)
		pending = nil
		if msg.Err != nil {
			t.Fatal(msg.Err)
		}
		m.Update(msg)
	}
	const caption = "\nNotes about the captures."
	time.Sleep(pause) // advances the synctest clock without a wall-clock delay
	m.Update(tea.PasteMsg{Content: caption})
	want := strings.Join(labels, "") + caption
	if m.Draft() != want || len(stageIDs) != 0 {
		t.Fatalf("all images must stay local before Enter: %q, stages %d", m.Draft(), len(stageIDs))
	}

	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	for i := range pastes {
		if pending == nil {
			t.Fatalf("Enter did not stage image %d", i+1)
		}
		msg := pending().(chatui.ImageUploadedMsg)
		pending = nil
		if msg.State != chatui.Confirmed || msg.Err != nil {
			t.Fatalf("image %d did not reach staging: %v", i+1, msg.Err)
		}
		m.Update(msg)
	}
	if reads != count || len(sends) != 1 || sends[0].Text != want || len(sends[0].Attach) != count {
		t.Fatalf("expected one send with all images, got %+v and %d reads", sends, reads)
	}
	at := 0
	for i, label := range labels {
		if sends[0].Attach[i] != (chatui.AttachRef{ID: stageIDs[i], At: at}) {
			t.Fatalf("image %d did not attach in paste order: %+v", i+1, sends[0].Attach)
		}
		at += len(label)
	}
}
