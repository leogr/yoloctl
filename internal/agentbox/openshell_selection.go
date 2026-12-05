package agentbox

import (
	"errors"
	"fmt"
	"io/fs"
)

// NoRuntimeSelection is the read of a native box whose runtime folder has no
// current.json, the file that names the runtime the box runs. Callers add
// only what they know: destroy and recreate may admit an abandoned first
// start; start, policy restart and reads say what they found.
type NoRuntimeSelection struct {
	Box         string
	ContainerID string
	Err         error
}

func (e *NoRuntimeSelection) Error() string {
	return fmt.Sprintf("box %s has no current.json, the file that names the runtime it runs", e.Box)
}

func (e *NoRuntimeSelection) Unwrap() error { return e.Err }

// runtimeSelectionError types only a missing current.json. Any other read
// error (permission, a file that is not a regular root-owned file) is
// returned as it was.
func runtimeSelectionError(box, cid string, err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return &NoRuntimeSelection{Box: box, ContainerID: cid, Err: err}
	}
	return err
}
