package boxtemplate

import "golang.org/x/sys/unix"

func publishDirectory(parent int, staged, target string, replace bool) error {
	flag := uint32(unix.RENAME_EXCL)
	if replace {
		flag = unix.RENAME_SWAP
	}
	return unix.RenameatxNp(parent, staged, parent, target, flag)
}
