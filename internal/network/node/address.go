package node

import "net/netip"

// subnetOf returns the network one owner usually controls.
func subnetOf(ip netip.Addr) netip.Prefix {
	bits := 64
	if ip.Is4() {
		bits = 24
	}
	prefix, _ := ip.Prefix(bits) // the zero prefix for an invalid address
	return prefix
}
