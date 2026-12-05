package browserbridge

import "embed"

//go:embed all:embedded/amd64
var packaged embed.FS

func loadPackagedPair() selection {
	p, err := readPair(packaged, "amd64")
	return selection{p, err}
}
