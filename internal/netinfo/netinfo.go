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
}

var virtualHints = []string{"docker", "veth", "br-", "virbr", "vbox", "virtualbox", "vmnet", "vmware", "vethernet", "hyper-v", "wsl", "tailscale", "zerotier", "utun", "tun", "tap", "npcap", "loopback"}
var wirelessHints = []string{"wi-fi", "wifi", "wlan", "wlp", "wireless", "wl", "airport"}

// Detect lists the usable IPv4 addresses, best first (Wi-Fi, then other LAN).
func Detect() []Address {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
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
			out = append(out, Address{IP: ip4.String(), Interface: ifc.Name, Wireless: hasPrefixAny(name, wirelessHints)})
		}
	}
	route := routeIP()
	sort.SliceStable(out, func(i, j int) bool {
		return score(out[i], route) > score(out[j], route)
	})
	return out
}

// Primary returns the best guess for the Wi-Fi IP, or 127.0.0.1 if nothing is found.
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

func hasPrefixAny(s string, hints []string) bool {
	for _, h := range hints {
		if strings.HasPrefix(s, h) || strings.Contains(s, h+" ") || (len(h) > 3 && strings.Contains(s, h)) {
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
