// Package legacychat names a managed chat room that an earlier release served
// from a server box, and the one remedy that moves it to the VM service.
//
// It is controller-side: the VM guest programs link managedchat, whose bytes
// select the Firecracker VM image, so this code stays out of that package.
package legacychat

import (
	"errors"
	"fmt"
	"strings"

	"github.com/leogr/yoloctl/internal/managedchat"
)

// RetiredServerData is the folder, inside the room's private native state,
// that keeps the old server box's data after the move to the VM service.
const RetiredServerData = "pre-service-box-data"

// ErrRoom matches the remedy for a room still served by its old server box,
// or one whose move is in progress, in any space.
var ErrRoom = errors.New("managed chat room still uses its old server box")

type roomError struct{ space string }

func (e roomError) Error() string      { return Remedy(e.space) }
func (roomError) Is(target error) bool { return target == ErrRoom }

// Remedy is the one sentence for such a room: only the host's space upgrade
// finishes its move to the VM service.
func Remedy(space string) string {
	return fmt.Sprintf("%s%s%s", remedyPrefix, space, remedySuffix)
}

// Error returns Remedy as an error matching ErrRoom.
func Error(space string) error { return roomError{space: space} }

// Is reports a room served by its old server box: a missing backend.
func Is(r *managedchat.Room) bool { return r != nil && r.Backend == "" }

const (
	remedyPrefix = "Run yoloctl space upgrade "
	remedySuffix = " on the host to move this chat room to the VM service."
)

// FromStatus returns the remedy that a controller status carries for such a
// room, as an error matching ErrRoom, or nil for any other status.
func FromStatus(s managedchat.Status) error {
	if s.Room == nil || s.ServerReady || len(s.Pending) != 1 {
		return nil
	}
	space, ok := strings.CutPrefix(s.Pending[0], remedyPrefix)
	if !ok {
		return nil
	}
	space, ok = strings.CutSuffix(space, remedySuffix)
	if !ok || space == "" || strings.ContainsAny(space, " \t\n") {
		return nil
	}
	return Error(space)
}
