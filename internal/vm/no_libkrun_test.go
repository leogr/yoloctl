//go:build !libkrun

package vm

import (
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/vmapi"
)

func TestOrdinaryBuildHasNoLibkrun(t *testing.T) {
	if vmapi.KnownBackend("libkrun") || slices.Contains(BackendNames(), "libkrun") {
		t.Fatal("trial enabled in ordinary build")
	}
	if _, err := Driver("libkrun"); err == nil || !strings.Contains(err.Error(), "trial build") {
		t.Fatal(err)
	}
}
