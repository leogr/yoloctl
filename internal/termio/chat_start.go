package termio

import (
	"errors"
	"io"
)

const chatStart = 1

// AllowChatStart releases a native chat's startup on its private view channel.
func AllowChatStart(w io.Writer) error {
	_, err := w.Write([]byte{chatStart})
	return err
}

// WaitChatStart waits for the host to release a native chat's startup.
// EOF means the hosting pane closed before startup.
func WaitChatStart(r io.Reader) error {
	var permit [1]byte
	if _, err := io.ReadFull(r, permit[:]); err != nil {
		return err
	}
	if permit[0] != chatStart {
		return errors.New("invalid chat startup permit")
	}
	return nil
}
