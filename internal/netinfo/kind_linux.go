//go:build linux

package netinfo

import (
	"net"
	"os"
)

func prepareKinds() {}

// isWireless uses sysfs: Wi-Fi interfaces have a "wireless" or "phy80211" entry.
func isWireless(ifc net.Interface) bool {
	base := "/sys/class/net/" + ifc.Name
	if _, err := os.Stat(base); err == nil {
		for _, f := range []string{"/wireless", "/phy80211"} {
			if _, err := os.Stat(base + f); err == nil {
				return true
			}
		}
		return false
	}
	return nameLooksWireless(ifc.Name)
}
