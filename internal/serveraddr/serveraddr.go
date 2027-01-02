// Package serveraddr parses the server addresses users type and gives the
// canonical form clients key saved data by.
package serveraddr

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

// DefaultPort is the voice port of an address given without one.
const DefaultPort = 9000

// Parse accepts an IP or DNS name with an optional port; IPv6 with a port
// must be bracketed. DNS lookup is bounded to two seconds, preferring IPv4.
func Parse(server string) (netip.AddrPort, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return Resolve(ctx, server)
}

// Resolve parses an address and resolves DNS names within ctx's deadline.
func Resolve(ctx context.Context, server string) (netip.AddrPort, error) {
	return resolve(ctx, server, net.DefaultResolver.LookupNetIP)
}

func resolve(ctx context.Context, server string, lookup func(context.Context, string, string) ([]netip.Addr, error)) (netip.AddrPort, error) {
	host, port, err := split(server)
	if err != nil {
		return netip.AddrPort{}, err
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return netip.AddrPortFrom(ip, port), nil
	}
	addresses, err := lookup(ctx, "ip", host)
	if err != nil {
		return netip.AddrPort{}, fmt.Errorf("resolve server %q: %w", host, err)
	}
	for _, ip := range addresses {
		if ip.Unmap().Is4() {
			return netip.AddrPortFrom(ip.Unmap(), port), nil
		}
	}
	if len(addresses) == 0 {
		return netip.AddrPort{}, fmt.Errorf("resolve server %q: no IP addresses", host)
	}
	return netip.AddrPortFrom(addresses[0], port), nil
}

// Validate checks address syntax without performing DNS lookups.
func Validate(server string) error {
	_, _, err := split(server)
	return err
}

func split(server string) (string, uint16, error) {
	server = strings.TrimSpace(server)
	if ip, err := netip.ParseAddr(server); err == nil {
		return ip.String(), DefaultPort, nil
	}
	host, port := server, uint16(DefaultPort)
	if strings.ContainsAny(server, ":[]") {
		var text string
		var err error
		host, text, err = net.SplitHostPort(server)
		if err != nil {
			return "", 0, invalid(server)
		}
		for _, c := range text {
			if c < '0' || c > '9' {
				return "", 0, invalid(server)
			}
		}
		n, err := strconv.ParseUint(text, 10, 16)
		if err != nil || n == 0 {
			return "", 0, invalid(server)
		}
		port = uint16(n)
		if ip, err := netip.ParseAddr(host); err == nil {
			return ip.String(), port, nil
		}
		if strings.HasPrefix(server, "[") {
			return "", 0, invalid(server)
		}
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if len(host) == 0 || len(host) > 253 {
		return "", 0, invalid(server)
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return "", 0, invalid(server)
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return "", 0, invalid(server)
			}
		}
	}
	return host, port, nil
}

func invalid(server string) error {
	return fmt.Errorf("invalid server address %q: use IP or DNS name with optional port 1..65535 (IPv6: [IP]:port)", server)
}

// Key is the canonical host:port, without DNS lookup. DNS names remain stable
// across IP changes. An unparsable address keys as itself, trimmed.
func Key(server string) string {
	server = strings.TrimSpace(server)
	if host, port, err := split(server); err == nil {
		return net.JoinHostPort(host, strconv.Itoa(int(port)))
	}
	return server
}
