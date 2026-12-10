//go:build !linux

package managedchat

import "errors"

func (s Store) MoveLegacyProjection(r *Room, m Member) error {
	return errors.New("chat projection migration requires the native Linux controller")
}
