package openshell

import (
	"encoding/binary"
	"errors"
	"syscall"

	"golang.org/x/sys/unix"
)

func verifyRuntimeLoopbackOnly(messages []syscall.NetlinkMessage) error {
	links := 0
	for _, message := range messages {
		if message.Header.Type == syscall.NLMSG_DONE {
			continue
		}
		if message.Header.Type != syscall.RTM_NEWLINK || len(message.Data) < syscall.SizeofIfInfomsg {
			return errors.New("incomplete confined interface inventory")
		}
		links++
		index := int32(binary.NativeEndian.Uint32(message.Data[4:8]))
		flags := binary.NativeEndian.Uint32(message.Data[8:12])
		if links != 1 || index <= 0 || flags&unix.IFF_LOOPBACK == 0 || flags&unix.IFF_UP == 0 {
			return errors.New("confined namespace contains a non-loopback or inactive interface")
		}
		attributes, err := routeAttributes(message.Data[syscall.SizeofIfInfomsg:])
		if err != nil {
			return err
		}
		found := false
		for _, attribute := range attributes {
			if attribute.kind != syscall.IFLA_IFNAME {
				continue
			}
			if found || string(attribute.data) != "lo\x00" {
				return errors.New("confined namespace interface is not exactly lo")
			}
			found = true
		}
		if !found {
			return errors.New("confined namespace lacks its interface name")
		}
	}
	if links != 1 {
		return errors.New("confined namespace lacks its single loopback interface")
	}
	return nil
}
