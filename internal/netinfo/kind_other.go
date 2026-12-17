//go:build !linux && !windows

package netinfo

import "net"

func prepareKinds() {}

func isWireless(ifc net.Interface) bool { return nameLooksWireless(ifc.Name) }
