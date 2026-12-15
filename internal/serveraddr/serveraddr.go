// Package serveraddr parses the server addresses users type and gives the
// canonical form clients key saved data by.
package serveraddr

import (
	"fmt"
	"net/netip"
	"strings"
)

// DefaultPort is the voice port of an address given without one.
const DefaultPort = 9000

// Parse accepts "IP" (port 9000) or "IP:port"; IPv6 as "[IP]:port".
func Parse(server string) (netip.AddrPort, error) {
	if ip, err := netip.ParseAddr(server); err == nil {
		return netip.AddrPortFrom(ip, DefaultPort), nil
	}
	endpoint, err := netip.ParseAddrPort(server)
	if err != nil || endpoint.Port() == 0 {
		return netip.AddrPort{}, fmt.Errorf("invalid server address %q: use IP or IP:port with port 1..65535 (IPv6: [IP]:port)", server)
	}
	return endpoint, nil
}

// Key is the canonical "IP:port" of server, so that "10.0.0.1" and
// "10.0.0.1:9000" name the same saved entry. An unparsable address keys as
// itself, trimmed.
func Key(server string) string {
	server = strings.TrimSpace(server)
	if endpoint, err := Parse(server); err == nil {
		return endpoint.String()
	}
	return server
}
