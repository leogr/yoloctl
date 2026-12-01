package boxtemplate

import "golang.org/x/sys/unix"

func publishDirectory(parent int, staged, target string, replace bool) error {
	flag := uint(unix.RENAME_NOREPLACE)
	if replace {
		flag = unix.RENAME_EXCHANGE
	}
	return unix.Renameat2(parent, staged, parent, target, flag)
}
