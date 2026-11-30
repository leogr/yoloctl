package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/tui/panes"
	"github.com/leogr/yoloctl/internal/tui/tabs"
	"github.com/leogr/yoloctl/internal/tui/term"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/spf13/cobra"
)

func TestClosingChatPaneCancelsInitialRead(t *testing.T) {
	if dir := os.Getenv("YOLO_TEST_CHAT_PANE_INITIAL_READ"); dir != "" {
		t.Setenv("YOLOCTL_HOME", t.TempDir())
		saveSpaceLookupFixture(t, "work")
		loadOperatorClient = func() (*controller.OperatorClient, error) { return nil, nil }
		controllerSpaceLookup = func(ctx context.Context, _ string) (vmhost.Instance, bool, error) {
			fmt.Println("initial lookup waiting")
			<-ctx.Done()
			if err := os.WriteFile(filepath.Join(dir, "canceled"), nil, 0o600); err != nil {
				t.Error(err)
			}
			return vmhost.Instance{}, false, ctx.Err()
		}
		runCanceledStartupChat(t)
		return
	}

	dir := t.TempDir()
	closeChatPaneDuringStartup(t, "YOLO_TEST_CHAT_PANE_INITIAL_READ="+dir, "initial lookup waiting", false)
	if _, err := os.Stat(filepath.Join(dir, "canceled")); err != nil {
		t.Fatalf("initial read did not receive cancellation: %v", err)
	}
}

func TestClosingChatPaneCancelsRepairPrompt(t *testing.T) {
	const childEnv = "YOLO_TEST_CHAT_PANE_REPAIR_PROMPT"
	if os.Getenv(childEnv) == "1" {
		t.Setenv("YOLOCTL_HOME", t.TempDir())
		target := controllerTarget{Space: "work", Call: func(_ context.Context, req controller.Request, streams controller.ClientIO) error {
			switch req.Method {
			case "chat.status":
				room := &managedchat.Room{Server: managedchat.Box{Name: "chat-server"}, Human: managedchat.Member{Name: "alice"}}
				return json.NewEncoder(streams.Out).Encode(managedchat.Status{Room: room})
			case "box.inspect":
				_, err := io.WriteString(streams.Out, `{"identity":{"runtime":"running"},"drift":{"strategy":"recreate","reason":"image changed"}}`)
				return err
			default:
				t.Errorf("unexpected request %s", req.Method)
				return errors.New("startup fixture permits only status and inspect")
			}
		}}
		controllerTargetForCommand = func(context.Context, *cobra.Command) (controllerTarget, error) { return target, nil }
		chatOfferTargetFn = controllerTargetForCommand
		runCanceledStartupChat(t)
		return
	}
	closeChatPaneDuringStartup(t, childEnv+"=1", "[y/N]", false)
}

func TestClosingChatPaneBeforeEntryCancelsStartup(t *testing.T) {
	const childEnv = "YOLO_TEST_CHAT_PANE_BEFORE_ENTRY"
	if os.Getenv(childEnv) == "1" {
		ctx, stop := commandSignalContext()
		defer stop()
		t.Setenv("YOLOCTL_HOME", t.TempDir())
		saveSpaceLookupFixture(t, "work")
		loadOperatorClient = func() (*controller.OperatorClient, error) { return nil, nil }
		controllerSpaceLookup = func(ctx context.Context, _ string) (vmhost.Instance, bool, error) {
			<-ctx.Done()
			return vmhost.Instance{}, false, ctx.Err()
		}
		cmd := startupChatCommand(t)
		cmd.SetContext(ctx)
		fmt.Println("waiting before chat entry")
		if _, err := bufio.NewReader(os.Stdin).ReadString('\n'); err != nil {
			t.Fatal(err)
		}
		if err := runChatView(cmd, nil); err != nil && !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		return
	}
	closeChatPaneDuringStartup(t, childEnv+"=1", "waiting before chat entry", true)
}

func startupChatCommand(t *testing.T) *cobra.Command {
	t.Helper()
	cmd := newChatCmd()
	cmd.SetContext(t.Context())
	cmd.SetIn(os.Stdin)
	cmd.SetOut(os.Stdout)
	cmd.SetErr(os.Stderr)
	if err := cmd.ParseFlags([]string{"--space", "work"}); err != nil {
		t.Fatal(err)
	}
	return cmd
}

func runCanceledStartupChat(t *testing.T) {
	t.Helper()
	if err := runChatView(startupChatCommand(t), nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("startup error = %v, want context.Canceled", err)
	}
}

func closeChatPaneDuringStartup(t *testing.T, env, marker string, unblockEntry bool) {
	t.Helper()
	data := make(chan struct{}, 1)
	child, err := term.Start(term.Options{
		Argv: []string{os.Args[0], "-test.run=^" + t.Name() + "$"},
		Env:  append(os.Environ(), env),
		Rows: 16, Cols: 100, TrustedView: true, DrainOnClose: true,
		OnData: func() {
			select {
			case data <- struct{}{}:
			default:
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { child.Close(); _ = child.Wait(2 * time.Minute) }()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	for !strings.Contains(strings.Join(child.RenderLines(), ""), marker) {
		select {
		case <-data:
		case <-child.Done():
			t.Fatalf("chat exited before %q: %v", marker, child.RenderLines())
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	pane := &panes.Pane{Session: child}
	tab := tabs.New(pane)
	var model tabs.Model
	model.Add(tab)
	if !model.ClosePane(tab, pane) {
		t.Fatal("pane did not close")
	}
	if unblockEntry {
		if err := child.SendInput([]byte("enter\n")); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-child.Done():
	case <-ctx.Done():
		t.Fatalf("closed pane left its startup active at %q", marker)
	}
	if err := child.Wait(2 * time.Minute); err != nil {
		t.Fatalf("chat child after pane close: %v", err)
	}
}
