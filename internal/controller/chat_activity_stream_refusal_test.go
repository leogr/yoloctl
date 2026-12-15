package controller

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/chatpublish"
)

// The chat view's nick-held refusal is the expected answer that leads to the
// take-over prompt, not a failed operation: no channel gets an Activity line
// for it (fix-chat-stream-refusal-activity). A later real failure still posts,
// which also proves the refusal had its turn in the publisher first.
func TestChatActivityNickHeldStreamRefusalIsNotPosted(t *testing.T) {
	s := storeServer(t)
	// As registered in cmd/yoloctl's controllerOperations.
	s.Operations["chat.stream"] = Operation{Mutates: true, EffectGated: true, Footprint: FootprintChat}
	s.Execute = func(_ context.Context, _ Principal, req Request, streams Streams) (int, error) {
		if req.Method == "chat.stream" {
			// The worker's refusal (cmd/yoloctl/chat_stream.go): one
			// nick-held frame instead of the header, before any effect,
			// then the typed error, which the worker exits with as 2.
			if _, err := io.WriteString(streams.Out, `{"event":"nick-held"}`+"\n"); err != nil {
				return 2, err
			}
			return 2, errors.New("your nickname is in use by another chat session of your account")
		}
		return 2, errors.New("SENTINEL-refused")
	}
	posted := make(chan chatpublish.SystemPost, 2)
	s.PostChatSystem = func(_ context.Context, post chatpublish.SystemPost) { posted <- post }
	s.StartChatActivity(t.Context(), func(f ChatActivityFailure) (chatpublish.SystemPost, error) {
		// A space method reaches every active channel.
		return chatpublish.SystemPost{To: chatpublish.SystemTarget{All: true}, Text: f.Method, Data: map[string]any{"operation": f.ID}}, nil
	})

	stream := request("chat.stream")
	stream.ID = "chat-stream-nick-held-01"
	var exit *ExitError
	if err := invoke(t, s, stream, nil, io.Discard, io.Discard); !errors.As(err, &exit) || exit.Status != 2 {
		t.Fatalf("the refused stream returned %v, want exit 2", err)
	}
	sentinel := request("box.start")
	sentinel.ID, sentinel.Args = "box-start-sentinel-01", []string{"web"}
	if err := invoke(t, s, sentinel, nil, io.Discard, io.Discard); !errors.As(err, &exit) || exit.Status != 2 {
		t.Fatalf("the sentinel returned %v, want exit 2", err)
	}

	select {
	case post := <-posted:
		if post.Data["operation"] != sentinel.ID {
			t.Fatalf("the nick-held refusal was posted to every channel as a failure: %+v", post)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no post for the sentinel failure")
	}
}
