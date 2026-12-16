//go:build !linux

package boxdata

import "errors"

func (s Storage) PreserveFolder(box string, move FolderMove) error {
	return errors.New("native data folder preservation requires the Linux controller")
}
