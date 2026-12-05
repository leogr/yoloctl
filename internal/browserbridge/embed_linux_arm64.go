package browserbridge

import "embed"

//go:embed all:embedded/arm64
var packaged embed.FS

func loadPackagedPair() selection {
	p, err := readPair(packaged, "arm64")
	return selection{p, err}
}
