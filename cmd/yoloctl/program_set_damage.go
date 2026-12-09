package main

import (
	"errors"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/browserbridge"
)

// damagedProgramSetFn asks whether this VM's copy of the box programs is
// damaged (agentbox.DamagedProgramSet). Only the native root controller can
// read it; elsewhere it finds nothing. Tests replace it.
var damagedProgramSetFn = agentbox.DamagedProgramSet

// programSetDamageCause is the installer's observation behind a damaged copy
// of the box programs, or nil when the copy is not damaged.
func programSetDamageCause(space string) error {
	var cause browserbridge.DamagedCurrentSet
	if errors.As(damagedProgramSetFn(space), &cause) {
		return cause
	}
	return nil
}
