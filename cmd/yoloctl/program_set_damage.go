package main

import "github.com/leogr/yoloctl/internal/agentbox"

// damagedProgramSetFn asks whether this VM's copy of the box programs is
// damaged (agentbox.DamagedProgramSet). Only the native root controller can
// read it; elsewhere it finds nothing. Tests replace it.
var damagedProgramSetFn = agentbox.DamagedProgramSet
