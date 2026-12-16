package serveraddr

import "testing"

func TestKey(t *testing.T) {
	for input, want := range map[string]string{
		"10.0.0.1":        "10.0.0.1:9000",
		" 10.0.0.1:9000 ": "10.0.0.1:9000",
		"10.0.0.1:9100":   "10.0.0.1:9100",
		"::1":             "[::1]:9000",
		"[::1]:9001":      "[::1]:9001",
		"example.org":     "example.org",
	} {
		if got := Key(input); got != want {
			t.Errorf("Key(%q) = %q, want %q", input, got, want)
		}
	}
	if _, err := Parse("10.0.0.1:0"); err == nil {
		t.Error("port 0 accepted")
	}
}
