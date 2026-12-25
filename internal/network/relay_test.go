package network

import (
	"strings"
	"testing"
)

func TestRelayRoundTripAndMistakes(t *testing.T) {
	id := PublicID(serverKey(1))
	for _, addr := range []string{"203.0.113.5:9002", "[2001:db8::5]:9002", "relay.example.com:9002"} {
		relay := Relay{Addr: addr, ID: id}
		if got, err := ParseRelay(" " + relay.String() + "\n"); err != nil || got != relay {
			t.Errorf("%s: got %+v, %v", relay, got, err)
		}
	}
	good := Relay{Addr: "203.0.113.5:9002", ID: id}.String()
	contact := strings.TrimPrefix(FormatContact(id), contactPrefix)
	for _, value := range []string{
		"", good[:len(good)-1], good + "a", strings.Replace(good, "#", "", 1), strings.Replace(good, ":9002", "", 1),
		strings.Replace(good, "9002", "0", 1), strings.Replace(good, "9002", "70000", 1), strings.Replace(good, "9002", "http", 1),
		strings.Replace(good, "203.0.113.5", "", 1), strings.Replace(good, "203.0.113.5", "<address>", 1),
		strings.Replace(good, "203.0.113.5", "user@host/path", 1), FormatContact(id),
		// A user's contact pasted in place of a server's key.
		"sono-relay:203.0.113.5:9002#" + contact,
	} {
		if _, err := ParseRelay(value); err == nil {
			t.Errorf("accepted %q", value)
		}
	}
}
