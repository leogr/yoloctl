//go:build !linux || (!amd64 && !arm64)

package browserbridge

import "errors"

func loadPackagedPair() selection {
	return selection{err: errors.New("browser peers are packaged for Linux amd64 and arm64")}
}
