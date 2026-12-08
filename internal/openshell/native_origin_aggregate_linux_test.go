package openshell

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// Actual ordinary protected source files + fictional release documents ONLY.
// These fixtures do not Configure native context, mount NSFS, install/fetch a
// production artifact, issue kernel effects or imply any cleanup/receipt ACK.
type nativeOriginAggregateFixture struct {
	payload     nativeNamespacePayloadFixture
	historyRoot string
}

func newNativeOriginAggregateFixture(t *testing.T) *nativeOriginAggregateFixture {
	t.Helper()
	payload := newNativeNamespacePayloadFixture(t)
	historyRoot := t.TempDir()
	nativeHistoricalReleaseWriteFixture(t, historyRoot, payload.f.origin, payload.f.release.Manifest())
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(historyRoot, payload.f.origin.Qualification), 0700) })
	return &nativeOriginAggregateFixture{payload: payload, historyRoot: historyRoot}
}
func TestNativeOriginAggregateHistoryBudgetRefusesBeforeCaptureAndCannotRecaptureAfterFailure(t *testing.T) {
	f := newNativeOriginAggregateFixture(t)
	calls := 0
	c := &nativeOriginHistoryCache{lifetime: t.Context(), selection: f.payload.f.selection, rawBytes: nativeOriginAggregateHistoryBytes, bindings: map[string]nativeOriginHistoryBinding{}, documents: map[nativeOriginHistoryKey]*nativeHistoricalRelease{}, capture: func(containerOrigin) (*nativeHistoricalRelease, error) {
		calls++
		return nil, errors.New("capture should not run")
	}}
	defer func() { _ = c.closeOwned() }()
	if err := c.validate(f.payload.f.origin); err == nil || calls != 0 {
		t.Fatal("history budget opened another document", err, calls)
	}
	c.rawBytes = 0
	if err := c.validate(f.payload.f.origin); err == nil || calls != 0 {
		t.Fatal("budget failure recaptured a new original", err, calls)
	}
}
