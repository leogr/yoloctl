// Package aircrelease provides the published AIRC release pin shared by box
// feature installation and Firecracker image assembly.
package aircrelease

import (
	"bytes"
	_ "embed"
	"encoding/json"
)

//go:embed manifest.json
var manifestJSON []byte

type Asset struct {
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
}

type Manifest struct {
	Repository string           `json:"repository"`
	Release    string           `json:"release"`
	Revision   string           `json:"revision"`
	Assets     map[string]Asset `json:"assets"`
}

// Pinned decodes and validates the shared release manifest.
func Pinned() Manifest {
	var manifest Manifest
	decoder := json.NewDecoder(bytes.NewReader(manifestJSON))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&manifest); err != nil {
		panic(err)
	}
	for _, arch := range []string{"amd64", "arm64"} {
		if a := manifest.Assets[arch]; a.URL == "" || a.SHA256 == "" {
			panic("AIRC release manifest lacks the " + arch + " asset")
		}
	}
	return manifest
}
