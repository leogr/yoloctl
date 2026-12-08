//go:build ignore

// Space-image prints the VM image a space's host bootstrap records (vm.image).
// It decodes the file with the YAML library that wrote it, so a quoted or
// escaped path comes back exactly.
//
//	go run scripts/smoke/space-image.go SPACE_YAML
package main

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

func main() {
	if len(os.Args) != 2 {
		fail("usage: space-image SPACE_YAML")
	}
	raw, err := os.ReadFile(os.Args[1])
	if err != nil {
		fail("%v", err)
	}
	var bootstrap struct {
		VM struct {
			Image string `yaml:"image"`
		} `yaml:"vm"`
	}
	if err := yaml.Unmarshal(raw, &bootstrap); err != nil {
		fail("%s: %v", os.Args[1], err)
	}
	fmt.Println(bootstrap.VM.Image)
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}
