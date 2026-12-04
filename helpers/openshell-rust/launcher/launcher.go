// Package launcher holds the shell program used for the main workload.
package launcher

import _ "embed"

//go:embed launcher.sh
var Script string
