package network

import (
	"net"
	"net/netip"
	"strings"
	"testing"
)

// TestBuiltinBootstraps keeps a wrong line out of a release.
func TestBuiltinBootstraps(t *testing.T) {
	list, err := BuiltinBootstraps()
	if err != nil {
		t.Fatal(err)
	}
	for _, server := range list {
		host, _, err := net.SplitHostPort(server.Addr)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := netip.ParseAddr(host); err == nil {
			t.Errorf("%s: use a DNS name, or a new address will need a new release", server.Addr)
		}
	}
}

func TestParseBootstraps(t *testing.T) {
	one := Relay{Addr: "one.example.org:9002", ID: ID{1}}.String()
	two := Relay{Addr: "two.example.org:9002", ID: ID{2}}.String()
	list, err := ParseBootstraps("# a note\r\n\n  " + one + "\r\n" + two + "\n")
	if err != nil || len(list) != 2 || list[0].ID != (ID{1}) || list[1].Addr != "two.example.org:9002" {
		t.Errorf("got %v, %v", list, err)
	}
	if _, err := ParseBootstraps(one + "\n" + one); err == nil {
		t.Error("one server twice")
	}
	if _, err := ParseBootstraps(one + "\nsomething"); err == nil || !strings.Contains(err.Error(), "line 2") {
		t.Errorf("a wrong line: %v", err)
	}
	var many strings.Builder
	for i := range maxBootstraps + 1 {
		many.WriteString(Relay{Addr: "a.example.org:1", ID: ID{byte(i), 1}}.String() + "\n")
	}
	if _, err := ParseBootstraps(many.String()); err == nil {
		t.Error("a list without an end")
	}
}
