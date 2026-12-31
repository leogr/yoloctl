//go:build libkrun

package vmwire

import "strconv"

// ShareTag identifies the mount at slot in Boot.Mounts on both sides of
// the VM. The list already has parent shares before children and the five
// catalogues last. It must not be sorted again.
func ShareTag(slot int) string { return "share" + strconv.Itoa(slot) }

// OfflineImages is the trial's native-architecture nerdctl save archive.
const OfflineImages = "/usr/local/share/yoloctl/box-images.tar"
