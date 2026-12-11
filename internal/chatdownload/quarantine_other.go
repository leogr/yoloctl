//go:build !darwin

package chatdownload

import "os"

func quarantine(*os.File) error { return nil }
