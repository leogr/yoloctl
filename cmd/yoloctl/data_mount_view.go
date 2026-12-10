package main

import (
	"fmt"
	"io"

	"github.com/leogr/yoloctl/internal/agentbox"
)

func writeDataMountView(w io.Writer, mounts []agentbox.DataMount) {
	for _, m := range mounts {
		_, _ = fmt.Fprintf(w, "  Data mount:   %s (%s, declared by %s)\n", m.Target, m.Mode, m.Origin)
	}
}
