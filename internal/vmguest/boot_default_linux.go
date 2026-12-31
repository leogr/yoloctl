//go:build linux && !libkrun

package vmguest

import "github.com/leogr/yoloctl/internal/vmapi"

type guestMedia struct{}

func bootMedia(string) (guestMedia, error)                { return guestMedia{}, nil }
func (guestMedia) mountShares(mounts []vmapi.Mount) error { return mountSSHFSShares(mounts) }
func (guestMedia) loadImages() error                      { return nil }
