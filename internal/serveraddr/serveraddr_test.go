package serveraddr

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"testing"
)

func TestKey(t *testing.T) {
	for input, want := range map[string]string{
		"10.0.0.1":         "10.0.0.1:9000",
		" 10.0.0.1:9000 ":  "10.0.0.1:9000",
		"10.0.0.1:9100":    "10.0.0.1:9100",
		"::1":              "[::1]:9000",
		"[::1]:9001":       "[::1]:9001",
		"example.org":      "example.org:9000",
		" EXAMPLE.org. ":   "example.org:9000",
		"Example.org:9100": "example.org:9100",
		"localhost":        "localhost:9000",
	} {
		if got := Key(input); got != want {
			t.Errorf("Key(%q) = %q, want %q", input, got, want)
		}
	}
	if _, err := Parse("10.0.0.1:0"); err == nil {
		t.Error("port 0 accepted")
	}
}

func TestValidate(t *testing.T) {
	for _, input := range []string{"voice.example.org", "voice.example.org:65535", "localhost", "127.0.0.1", "::1", "[::1]:9100", "example.invalid"} {
		if err := Validate(input); err != nil {
			t.Errorf("Validate(%q): %v", input, err)
		}
	}
	for _, input := range []string{"", "invalid address", "https://example.org", "example.org/path", "example.org:0", "example.org:65536", "example.org:-1", "example.org:", "example.org:+80", "user@example.org", "-voice.example", "voice-.example", "voice..example", "[example.org]:9000", strings.Repeat("a", 64) + ".org"} {
		if err := Validate(input); err == nil {
			t.Errorf("Validate accepted %q", input)
		}
	}
}

func TestResolve(t *testing.T) {
	for _, tc := range []struct {
		name      string
		addresses []netip.Addr
		want      string
	}{
		{"IPv4 preferred", []netip.Addr{netip.MustParseAddr("2001:db8::1"), netip.MustParseAddr("192.0.2.1")}, "192.0.2.1:9100"},
		{"IPv6 only", []netip.Addr{netip.MustParseAddr("2001:db8::1")}, "[2001:db8::1]:9100"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lookup := func(ctx context.Context, network, host string) ([]netip.Addr, error) {
				if network != "ip" || host != "voice.example.org" {
					t.Fatalf("lookup(%q, %q)", network, host)
				}
				return tc.addresses, nil
			}
			got, err := resolve(t.Context(), "Voice.Example.org:9100", lookup)
			if err != nil || got.String() != tc.want {
				t.Fatalf("resolve = %v, %v; want %s", got, err, tc.want)
			}
		})
	}
	lookup := func(context.Context, string, string) ([]netip.Addr, error) {
		t.Fatal("literal IP triggered DNS")
		return nil, nil
	}
	if got, err := resolve(t.Context(), "127.0.0.1", lookup); err != nil || got.String() != "127.0.0.1:9000" {
		t.Fatalf("IP = %v, %v", got, err)
	}
}

func TestResolveFailures(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	lookup := func(ctx context.Context, _, _ string) ([]netip.Addr, error) { return nil, ctx.Err() }
	if _, err := resolve(ctx, "example.org", lookup); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled resolve = %v", err)
	}
	lookup = func(context.Context, string, string) ([]netip.Addr, error) { return nil, nil }
	if _, err := resolve(t.Context(), "example.org", lookup); err == nil {
		t.Fatal("accepted empty DNS response")
	}
}
