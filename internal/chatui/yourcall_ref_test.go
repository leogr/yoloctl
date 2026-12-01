package chatui

import (
	"crypto/sha256"
	"encoding/base64"
)

// Test messages have short IDs, not server UUIDs: give each one a valid
// shared reference of its own, so close marks can name them.
func init() {
	shareRefOf = func(id string) (string, bool) {
		if id == "" {
			return "", false
		}
		sum := sha256.Sum256([]byte(id))
		return refPrefix + base64.RawURLEncoding.EncodeToString(sum[:16]), true
	}
}

// refFor is a test message's shared reference.
func refFor(id string) string {
	ref, _ := shareRefOf(id)
	return ref
}

// doneFor is a close mark, with a reason, that names the message id.
func doneFor(id string) string {
	return "Settled.\n\n```status\ndone " + refFor(id) + "\n```"
}
