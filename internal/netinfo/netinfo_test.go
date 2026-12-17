package netinfo

import "testing"

func TestNameLooksWireless(t *testing.T) {
	for name, want := range map[string]bool{
		"Wi-Fi": true, "wlan0": true, "wlp2s0": true, "Wireless Network Connection": true, "WLAN": true,
		"Ethernet": false, "eth0": false, "enp3s0": false, "Ethernet 2": false,
	} {
		if got := nameLooksWireless(name); got != want {
			t.Errorf("%q: got %v, want %v", name, got, want)
		}
	}
}

func TestDetectKinds(t *testing.T) {
	for _, a := range Detect() {
		if a.Kind != "wifi" && a.Kind != "ethernet" {
			t.Errorf("%+v: bad kind", a)
		}
	}
}
