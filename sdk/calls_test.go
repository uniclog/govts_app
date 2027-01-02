package sdk

import (
	"errors"
	"testing"
)

func TestCallOutcome(t *testing.T) {
	failure := errors.New("failure")
	for _, test := range []struct {
		name      string
		recorded  string
		progress  int32
		guest     bool
		expired   bool
		cancelled bool
		err       error
		want      string
	}{
		{name: "hangup after an answer", recorded: "accepted", progress: callAnswered, cancelled: true, want: "ended"},
		{name: "peer declined", recorded: "declined", cancelled: true, err: failure},
		{name: "peer failed", recorded: "failed", cancelled: true, err: failure},
		{name: "another device answered", recorded: "answeredElsewhere", guest: true, cancelled: true, err: failure},
		{name: "user cancelled", recorded: "ringing", cancelled: true, err: failure, want: "cancelled"},
		{name: "no answer", recorded: "ringing", progress: callExpired, err: failure, want: "missed"},
		{name: "server closed the room in time", recorded: "ringing", expired: true, want: "missed"},
		{name: "guest left early", recorded: "ringing", want: "failed"},
		{name: "caller left early", recorded: "ringing", guest: true, want: "cancelled"},
		{name: "connection failed", recorded: "ringing", err: failure, want: "failed"},
	} {
		if got := callOutcome(test.recorded, test.progress, test.guest, test.expired, test.cancelled, test.err); got != test.want {
			t.Errorf("%s: %q, want %q", test.name, got, test.want)
		}
	}
}
