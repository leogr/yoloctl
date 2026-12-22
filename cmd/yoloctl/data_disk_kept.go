package main

import (
	"errors"
	"fmt"
	"io/fs"

	"github.com/leogr/yoloctl/internal/spaceconfig"
)

// dataDiskKept says why space destroy left the data disk. The space's own
// record stays, so the same command finishes later.
func dataDiskKept(space string, err error) error {
	var other *spaceconfig.UnreadableError
	if !errors.As(err, &other) {
		return fmt.Errorf("delete persistent disk (bootstrap retained for retry): %w", err)
	}
	reason := other.Err
	var pathErr *fs.PathError
	if errors.As(reason, &pathErr) {
		reason = pathErr.Err
	}
	return asUserError(fmt.Errorf("The data disk of space %s was not deleted: the folder of space %s can't be read (%w), and that space may use the same disk. Make the folder readable, then run yoloctl space destroy %s again.", space, other.Space, reason, space)) //nolint:staticcheck // approved sentence
}
