// Package netinfo finds the laptop's LAN (Wi-Fi) IPv4 address.
package netinfo

import (
	"fmt"
	"net"
	"sort"
	"strings"
)

// Address is one candidate IPv4 address.
type Address struct {
	IP        string `json:"ip"`
	Interface string `json:"interface"`
	Wireless  bool   `json:"wireless"`
	Kind      string `json:"kind"` // "wifi" or "ethernet"
}

var virtualHints = []string{"docker", "veth", "br-", "virbr", "vbox", "virtualbox", "vmnet", "vmware", "vethernet", "hyper-v", "wsl", "tailscale", "zerotier", "utun", "tun", "tap", "npcap", "loopback"}
var wirelessHints = []string{"wi-fi", "wifi", "wlan", "wireless", "airport", "802.11"}

// nameLooksWireless guesses from the interface name when the OS can't tell.
func nameLooksWireless(name string) bool {
	n := strings.ToLower(name)
	if strings.HasPrefix(n, "wl") { // Linux wlan0, wlp2s0
		return true
	}
	return hasAny(n, wirelessHints)
}

// Detect lists the usable IPv4 addresses, best first (Wi-Fi, then other LAN).
func Detect() []Address {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	prepareKinds()
	var out []Address
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		name := strings.ToLower(ifc.Name)
		if hasAny(name, virtualHints) {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip4 := ipn.IP.To4()
			if ip4 == nil || ip4.IsLinkLocalUnicast() || ip4.IsLoopback() {
				continue
			}
			w := isWireless(ifc)
			kind := "ethernet"
			if w {
				kind = "wifi"
			}
			out = append(out, Address{IP: ip4.String(), Interface: ifc.Name, Wireless: w, Kind: kind})
		}
	}
	route := routeIP()
	sort.SliceStable(out, func(i, j int) bool {
		return score(out[i], route) > score(out[j], route)
	})
	return out
}

// Primary returns the best guess for the LAN IP (Wi-Fi first), or 127.0.0.1 if nothing is found.
func Primary(list []Address) string {
	if len(list) == 0 {
		return "127.0.0.1"
	}
	return list[0].IP
}

func score(a Address, route string) int {
	s := 0
	if a.Wireless {
		s += 4
	}
	if a.IP == route {
		s += 2
	}
	if net.ParseIP(a.IP).IsPrivate() {
		s++
	}
	return s
}

// routeIP asks the OS which local address it would use for outside traffic.
// UDP "dial" sends no packets, so this works offline as long as a route exists.
func routeIP() string {
	c, err := net.Dial("udp4", "192.0.2.1:9") // TEST-NET-1, never routed for real
	if err != nil {
		return ""
	}
	defer c.Close()
	if ua, ok := c.LocalAddr().(*net.UDPAddr); ok {
		return ua.IP.String()
	}
	return ""
}

func hasAny(s string, hints []string) bool {
	for _, h := range hints {
		if strings.Contains(s, h) {
			return true
		}
	}
	return false
}

// PortFree reports whether a TCP port can be opened on all addresses.
func PortFree(port int) bool {
	l, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		return false
	}
	_ = l.Close()
	return true
}
