//go:build libkrun && (amd64 || arm64)

package vm

import (
	"github.com/leogr/yoloctl/internal/libkrun"
	"github.com/leogr/yoloctl/internal/vmapi"
)

func init() { Register("libkrun", func() vmapi.Driver { return libkrun.Driver{} }) }
