//go:build windows

package netinfo

import (
	"net"
	"syscall"
	"unsafe"
)

const ifTypeIEEE80211 = 71 // Wi-Fi adapter type in Windows

// adapterTypes maps interface index to the Windows adapter type.
func adapterTypes() map[int]uint32 {
	out := map[int]uint32{}
	size := uint32(16 * 1024)
	for i := 0; i < 3; i++ {
		buf := make([]byte, size)
		ai := (*syscall.IpAdapterInfo)(unsafe.Pointer(&buf[0]))
		err := syscall.GetAdaptersInfo(ai, &size)
		if err == syscall.ERROR_BUFFER_OVERFLOW {
			continue
		}
		if err != nil {
			return out
		}
		for a := ai; a != nil; a = a.Next {
			out[int(a.Index)] = a.Type
		}
		return out
	}
	return out
}

var winTypes map[int]uint32

func prepareKinds() { winTypes = adapterTypes() }

func isWireless(ifc net.Interface) bool {
	if t, ok := winTypes[ifc.Index]; ok {
		return t == ifTypeIEEE80211
	}
	return nameLooksWireless(ifc.Name)
}
