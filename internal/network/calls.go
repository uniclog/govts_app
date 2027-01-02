package network

import (
	"encoding/json"
	"errors"
	"net"
	"strconv"
	"time"
)

const (
	MessageCall      MessageType = "call"
	MessageCallState MessageType = "call-state"
	CallLifetime                 = time.Minute
)

// The signed invitation identifies a room. Joining still requires a proof
// of possession of the invited contact's private key on the voice server.
type Call struct {
	ID      NoteID `json:"id"`
	Server  ID     `json:"server"`
	Address string `json:"address"`
	Expires int64  `json:"expires"`
	State   string `json:"state"`
}

type CallUpdate struct {
	ID     NoteID `json:"id"`
	Caller bool   `json:"caller"`
	State  string `json:"state"`
}

func ParseCall(text string) (Call, error) {
	var call Call
	if err := json.Unmarshal([]byte(text), &call); err != nil {
		return Call{}, err
	}
	host, port, err := net.SplitHostPort(call.Address)
	number, portErr := strconv.ParseUint(port, 10, 16)
	if err != nil || portErr != nil || number == 0 || host == "" || call.ID == (NoteID{}) ||
		call.Server.IsZero() || call.Expires <= 0 || !validCallState(call.State) {
		return Call{}, errors.New("invalid call invitation")
	}
	return call, nil
}

func ParseCallUpdate(text string) (CallUpdate, error) {
	var update CallUpdate
	if err := json.Unmarshal([]byte(text), &update); err != nil {
		return CallUpdate{}, err
	}
	if update.ID == (NoteID{}) || update.State == "ringing" || update.State == "answeredElsewhere" || !validCallState(update.State) {
		return CallUpdate{}, errors.New("invalid call update")
	}
	return update, nil
}

// Both clients merge concurrent updates in the same order. A confirmed
// conversation takes precedence over competing pre-answer outcomes.
func callPriority(state string) int {
	switch state {
	case "ringing":
		return 1
	case "accepted", "answeredElsewhere":
		return 2
	case "missed":
		return 3
	case "failed":
		return 4
	case "declined":
		return 5
	case "cancelled":
		return 6
	case "ended":
		return 7
	}
	return 0
}

func validCallState(state string) bool {
	return callPriority(state) != 0
}

func (c *Call) Apply(state string) bool {
	if callPriority(state) <= callPriority(c.State) {
		return false
	}
	c.State = state
	return true
}
