package session

import (
	"errors"
	"testing"
)

// The holder's refusal of a view that expected another holder is the
// typed changed-session error, so a caller tests it, never the sentence.
func TestHolderRefusalIsTyped(t *testing.T) {
	if !IsSessionChanged(viewRefusal([]byte(SessionChangedReason))) {
		t.Fatal("the holder's refusal is not a changed session")
	}
	if IsSessionChanged(viewRefusal([]byte("something else"))) || IsSessionChanged(errors.New(SessionChangedReason)) {
		t.Fatal("another error counted as a changed session")
	}
}
