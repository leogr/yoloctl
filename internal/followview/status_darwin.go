package followview

import "syscall"

// changeTime is the file's status change time at the platform's resolution.
func changeTime(st *syscall.Stat_t) int64 { return st.Ctimespec.Nano() }
