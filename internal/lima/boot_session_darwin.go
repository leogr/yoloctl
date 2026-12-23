package lima

import "golang.org/x/sys/unix"

// bootSessionID is this boot's ID, from the source Lima uses for its note.
func bootSessionID() (string, error) { return unix.Sysctl("kern.bootsessionuuid") }
