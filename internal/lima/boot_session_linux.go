package lima

import "os"

// bootSessionID is this boot's ID, from the source Lima uses for its note.
func bootSessionID() (string, error) {
	raw, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return string(raw), err
}
