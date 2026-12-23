package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/tui/term"
)

// A tab holds the keys typed while its command sets a box up. Every question
// of the setup must get its answer: each one here runs in a child process of a
// real tab session.
func TestSetupQuestionsGetTheTypedAnswer(t *testing.T) {
	if kind := os.Getenv("YOLO_TEST_SETUP_QUESTION"); kind != "" {
		askSetupQuestion(t, kind)
		return
	}
	for _, kind := range []string{"yes or no", "first chat room", "older VM"} {
		t.Run(kind, func(t *testing.T) {
			data := make(chan struct{}, 1)
			s, err := term.Start(term.Options{
				Argv: []string{os.Args[0], "-test.run=^TestSetupQuestionsGetTheTypedAnswer$"},
				Env:  append(os.Environ(), "YOLO_TEST_SETUP_QUESTION="+kind),
				Rows: 8, Cols: 80, TrustedView: true, HoldSetupInput: true,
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
			defer func() {
				s.Close()
				_ = s.Wait(2 * time.Minute)
			}()
			waitFor := func(text string) {
				t.Helper()
				limit := time.After(30 * time.Second)
				for !strings.Contains(strings.Join(s.RenderLines(), "\n"), text) {
					select {
					case <-data:
					case <-limit:
						t.Fatalf("no %q in the tab:\n%s", text, strings.Join(s.RenderLines(), "\n"))
					}
				}
			}
			waitFor("Go on?")
			if err := s.SendInput([]byte("y\r")); err != nil {
				t.Fatal(err)
			}
			waitFor("answer: true <nil>")
		})
	}
}

func askSetupQuestion(t *testing.T, kind string) {
	ctx, done, err := claimTabRequests(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	var yes bool
	switch kind {
	case "yes or no":
		yes, err = promptYesNo(ctx, "Go on? ", os.Stdin, os.Stderr)
	case "first chat room":
		yes, err = confirmInstall(ctx, "Go on? ", os.Stdin, os.Stderr)
	case "older VM":
		var consent spaceUpgradeConsent
		consent, err = readSpaceUpgradeConsent(ctx, os.Stdin, os.Stderr, "Go on? ")
		yes = consent == upgradeAccepted
	}
	fmt.Printf("answer: %v %v\n", yes, err)
}
