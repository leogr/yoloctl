// Package msgref is the strict codec of shared chat message references:
// m: and the unpadded base64url spelling of a server message ID's 16 bytes,
// the form AIRC prints identically for every client in a room. It has no
// transport or view authority; callers decide what a reference does.
package msgref

import (
	"encoding/base64"
	"encoding/hex"
	"strings"
)

// Prefix starts a shared message reference.
const Prefix = "m:"

// Len is the length of a reference: 128 bits take 22 base64url characters.
const Len = len(Prefix) + 22

// Decode returns the canonical server message ID a shared reference names.
// Only exactly 22 base64url characters whose decoding re-encodes to the
// same text qualify: padding, other alphabets and nonzero unused bits are
// not references.
func Decode(ref string) (string, bool) {
	encoded, ok := strings.CutPrefix(ref, Prefix)
	if !ok || len(ref) != Len {
		return "", false
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(encoded)
	if err != nil || len(raw) != 16 || base64.RawURLEncoding.EncodeToString(raw) != encoded {
		return "", false
	}
	h := hex.EncodeToString(raw)
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:], true
}

// Valid reports whether ref is exactly a shared message reference.
func Valid(ref string) bool {
	_, ok := Decode(ref)
	return ok
}

// Encode returns the shared reference of a canonical server message ID.
func Encode(id string) (string, bool) {
	var raw [16]byte
	if !MessageID(id) {
		return "", false
	}
	if _, err := hex.Decode(raw[:], []byte(strings.ReplaceAll(id, "-", ""))); err != nil {
		return "", false
	}
	return Prefix + base64.RawURLEncoding.EncodeToString(raw[:]), true
}

// MessageID reports whether id has the lowercase canonical UUID form of the
// room server's message IDs. Partial or other forms are never references.
func MessageID(id string) bool {
	if len(id) != 36 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
				return false
			}
		}
	}
	return true
}
