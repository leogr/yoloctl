package hostdefinitions

import "golang.org/x/sys/unix"

func renameItem(dir int, from, to string, exchange bool) error {
	flags := uint(unix.RENAME_NOREPLACE)
	if exchange {
		flags = unix.RENAME_EXCHANGE
	}
	return unix.Renameat2(dir, from, dir, to, flags)
}
