package client

import (
	"net/netip"
	"testing"

	"uniclog.io/sonoryx/internal/network"
)

func TestOutsideAddr(t *testing.T) {
	public := []netip.AddrPort{netip.MustParseAddrPort("193.0.2.7:8444")}
	for _, test := range []struct {
		host, addr string
		addrs      []netip.AddrPort
		want       string
	}{
		{"127.0.0.1", "127.0.0.1:6027", public, "193.0.2.7:8444"},
		{"192.168.1.5", "192.168.1.5:6027", public, "193.0.2.7:8444"},
		{"192.168.1.5", "192.168.1.5:6027", nil, "192.168.1.5:6027"},
		{"8.8.8.8", "8.8.8.8:6027", public, "8.8.8.8:6027"},
		{"example.com", "example.com:6027", public, "example.com:6027"},
	} {
		conn := &Conn{host: test.host, Server: network.Server{Addrs: test.addrs}}
		if got := conn.outsideAddr(test.addr); got != test.want {
			t.Errorf("%s: got %s, want %s", test.addr, got, test.want)
		}
	}
}
