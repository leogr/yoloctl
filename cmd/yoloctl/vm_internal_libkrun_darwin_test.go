//go:build libkrun && arm64

package main

import (
	"strings"
	"testing"
)

func TestTrialPrivateEntries(t *testing.T) {
	// Refuse the helper before reading stdin and SSH before opening any socket.
	t.Setenv("TMPDIR", ".")
	if err := runVMInternal(t.Context(), []string{"libkrun-helper", "lab"}); err == nil || !strings.Contains(err.Error(), "set TMPDIR") {
		t.Fatalf("helper dispatch: %v", err)
	}
	if err := runVMInternal(t.Context(), []string{"libkrun-ssh", "lab", "/", "other"}); err == nil || !strings.Contains(err.Error(), "SSH transport mode") {
		t.Fatalf("SSH dispatch: %v", err)
	}
}
