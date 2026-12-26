package vmapi

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"strings"
)

// SharePlace names a share's place in the VM. It is a name of yoloctl's own:
// the share's path on the computer can be anything else in the VM. Tests
// replace it.
var SharePlace = func(share string) string {
	sum := sha256.Sum256([]byte(share))
	return "/mnt/host/" + hex.EncodeToString(sum[:16])
}

// GuestPath returns where name, a path on the computer, lies in the VM. shares
// are all shares of the space, also one that the VM did not get. A share inside
// another one lies below the outer one's place, so the outermost share decides.
// It is "" for a name in no share: the VM has nothing of it.
func GuestPath(shares []string, name string) string {
	name = filepath.Clean(name)
	outermost := ""
	for _, share := range shares {
		share = filepath.Clean(share)
		if (name == share || strings.HasPrefix(name, strings.TrimSuffix(share, "/")+"/")) && (outermost == "" || len(share) < len(outermost)) {
			outermost = share
		}
	}
	if outermost == "" {
		return ""
	}
	return filepath.Join(SharePlace(outermost), strings.TrimPrefix(name, outermost))
}
