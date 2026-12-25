package term

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/termio"
)

// TestTabRequestChild runs as the tab's child process: it writes one request
// on the inherited channel, the way `space view` does.
func TestTabRequestChild(t *testing.T) {
	if os.Getenv("YOLOCTL_TEST_TAB_REQUEST") != "1" {
		t.Skip("child helper")
	}
	f, err := termio.InheritedTabRequests()
	if err != nil || f == nil {
		t.Fatalf("no inherited channel: %v", err)
	}
	if err := termio.WriteTabRequest(f, termio.TabRequest{Op: "attach", Space: "dev", Box: "api"}); err != nil {
		t.Fatal(err)
	}
}

func TestTabRequestReachesTUI(t *testing.T) {
	got := make(chan termio.TabRequest, 1)
	s, err := Start(Options{
		TrustedView:  true,
		Argv:         []string{os.Args[0], "-test.run=^TestTabRequestChild$"},
		Env:          append(os.Environ(), "YOLOCTL_TEST_TAB_REQUEST=1"),
		Rows:         8,
		Cols:         60,
		OnTabRequest: func(r termio.TabRequest) { got <- r },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	select {
	case r := <-got:
		if r != (termio.TabRequest{Op: "attach", Space: "dev", Box: "api"}) {
			t.Fatalf("request = %+v", r)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no request from the child")
	}
}

// TestLastTabRequestChild writes a second request once the first is with the
// UI, then exits at once.
func TestLastTabRequestChild(t *testing.T) {
	if os.Getenv("YOLOCTL_TEST_LAST_TAB_REQUEST") != "1" {
		t.Skip("child helper")
	}
	f, err := termio.InheritedTabRequests()
	if err != nil || f == nil {
		t.Fatalf("no inherited channel: %v", err)
	}
	if err := termio.WriteTabRequest(f, termio.TabRequest{Op: "attach", Space: "dev", Box: "first"}); err != nil {
		t.Fatal(err)
	}
	if _, err := bufio.NewReader(os.Stdin).ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	if err := termio.WriteTabRequest(f, termio.TabRequest{Op: "attach", Space: "dev", Box: "last"}); err != nil {
		t.Fatal(err)
	}
}

// A request written just before the view exits still reaches the UI, even when
// the UI was busy with an earlier one until after the exit.
func TestTabRequestOutlivesItsView(t *testing.T) {
	entered, release, last := make(chan struct{}), make(chan struct{}), make(chan struct{})
	s, err := Start(Options{TrustedView: true,
		Argv: []string{os.Args[0], "-test.run=^TestLastTabRequestChild$"},
		Env:  append(os.Environ(), "YOLOCTL_TEST_LAST_TAB_REQUEST=1"), Rows: 8, Cols: 60,
		OnTabRequest: func(r termio.TabRequest) {
			if r.Box == "first" {
				close(entered)
				<-release
				return
			}
			close(last)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	select {
	case <-entered:
	case <-s.Done():
		t.Fatal("the child ended before its first request arrived")
	}
	if err := s.SendInput([]byte("\r")); err != nil {
		t.Fatal(err)
	}
	<-s.Done()
	close(release)
	select {
	case <-last:
	case <-time.After(10 * time.Second):
		t.Fatal("the last request was lost when its view exited")
	}
}

// TestHeldTabRequestChild exits while a process it started keeps the channel.
func TestHeldTabRequestChild(t *testing.T) {
	if os.Getenv("YOLOCTL_TEST_HELD_TAB_REQUEST") != "1" {
		t.Skip("child helper")
	}
	f, err := termio.InheritedTabRequests()
	if err != nil || f == nil {
		t.Fatalf("no inherited channel: %v", err)
	}
	holder := exec.Command("sleep", "8")
	holder.ExtraFiles = []*os.File{f}
	holder.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // the tab's hangup must not end it
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
}

// Without an EOF the request reader still ends, and the view's own end does
// not wait for it.
func TestHeldTabRequestChannelEnds(t *testing.T) {
	s, err := Start(Options{TrustedView: true,
		Argv: []string{os.Args[0], "-test.run=^TestHeldTabRequestChild$"},
		Env:  append(os.Environ(), "YOLOCTL_TEST_HELD_TAB_REQUEST=1"), Rows: 8, Cols: 60,
		OnTabRequest: func(termio.TabRequest) {}, ChannelWriteBound: 3 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Wait(30 * time.Second); err != nil {
		t.Fatal(err)
	}
	if _, err := s.requestFile.Stat(); err != nil {
		t.Fatalf("nothing held the channel: %v", err)
	}
	for ended := time.Now(); time.Since(ended) < 5*time.Second; time.Sleep(10 * time.Millisecond) {
		if _, err := s.requestFile.Stat(); errors.Is(err, os.ErrClosed) {
			return
		}
	}
	t.Fatal("the request channel stayed open")
}

// Program.Send can wait for the UI event loop, which can itself be closing
// this Session. Completion must not join an ordinary open-tab model callback.
func TestCloseDoesNotWaitForTabRequestCallback(t *testing.T) {
	entered, release, returned := make(chan struct{}), make(chan struct{}), make(chan struct{})
	s, err := Start(Options{TrustedView: true,
		Argv: []string{os.Args[0], "-test.run=^TestTabRequestChild$"},
		Env:  append(os.Environ(), "YOLOCTL_TEST_TAB_REQUEST=1"), Rows: 8, Cols: 60,
		OnTabRequest: func(termio.TabRequest) { close(entered); <-release; close(returned) },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	defer func() {
		close(release)
		select {
		case <-returned:
		case <-time.After(time.Second):
			t.Error("callback did not return after release")
		}
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("no request callback")
	}
	closed := make(chan struct{})
	go func() { s.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("session close waited for the UI callback")
	}
}
