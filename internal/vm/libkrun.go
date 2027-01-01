//go:build libkrun && ((linux && (amd64 || arm64)) || (darwin && arm64))

package vm

import (
	"github.com/leogr/yoloctl/internal/libkrun"
	"github.com/leogr/yoloctl/internal/vmapi"
)

var _ trialPreflight = libkrun.Driver{}

func init() { Register("libkrun", func() vmapi.Driver { return libkrun.Driver{} }) }
