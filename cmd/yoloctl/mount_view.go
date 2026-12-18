package main

import (
	"fmt"

	"github.com/leogr/yoloctl/internal/agentbox"
)

// tmpfsMountLine is how every view shows a tmpfs, for example
// "tmpfs (8 GiB) → /tmp/yolo-ci". An unknown size (0) is shown as unavailable.
func tmpfsMountLine(size int64, target string) string {
	shown := "size unavailable"
	if size > 0 {
		shown = agentbox.FormatSize(size)
	}
	return fmt.Sprintf("tmpfs (%s) → %s", shown, target)
}

// declaredTmpfsSize is a declared tmpfs size in bytes, or 0 when invalid.
func declaredTmpfsSize(m agentbox.Mount) int64 {
	n, err := m.SizeBytes()
	if err != nil {
		return 0
	}
	return n
}
