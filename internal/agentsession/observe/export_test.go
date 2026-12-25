//go:build linux

package observe

import (
	"os"
	"testing"
)

// PreparedRoot is a prepared generation's root for tests outside the package.
func PreparedRoot(t *testing.T, gen uint64) (dir string, uid int) {
	return preparedGen(t, gen).dir, os.Getuid()
}
