package chatdownload

import (
	"fmt"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

func quarantine(file *os.File) error {
	value := fmt.Appendf(nil, "0081;%x;yoloctl;", time.Now().Unix())
	return unix.Fsetxattr(int(file.Fd()), "com.apple.quarantine", value, 0)
}
