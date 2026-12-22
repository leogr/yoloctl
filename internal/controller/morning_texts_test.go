package controller

import (
	"errors"
	"io"
	"testing"
)

func TestMorningInterruptedOperationHostRemedy(t *testing.T) {
	r := Receipt{ID: "test-request-0123456789", Method: "box.restart"}
	want := "interrupted: box.restart did not finish; not observed. On the host, inspect yoloctl space operation work test-request-0123456789"
	if got := r.interruptionText("work"); got != want {
		t.Fatalf("interruption = %q, want %q", got, want)
	}
}

func TestMorningLostReplyHostRemedy(t *testing.T) {
	err := &OutcomeUnknown{ID: "test-request-0123456789", Method: "box.restart", Space: "work", Cause: io.EOF}
	want := "interrupted: box.restart did not finish. On the host, inspect yoloctl space operation work test-request-0123456789; do not replay it: EOF"
	if got := err.Error(); got != want || !errors.Is(err, io.EOF) {
		t.Fatalf("lost reply = %q, want %q", got, want)
	}
}
