package friends

import (
	"context"
	"errors"
	"time"

	"uniclog.io/sonoryx/internal/network"
)

func (c *Client) VoiceAddress(ctx context.Context, server string) (string, error) {
	id, err := network.ParseServerID(server)
	if err != nil {
		return "", err
	}
	return c.core.VoiceAddress(ctx, id)
}

type Call struct {
	ID      string `json:"id"`
	Server  string `json:"server"`
	Address string `json:"address"`
	Expires int64  `json:"expires"`
	State   string `json:"state"`
}

func (c *Client) InviteCall(contact string, invitation Call) (Message, error) {
	peer, err := network.ParseContact(contact)
	if err != nil {
		return Message{}, err
	}
	server, err := network.ParseServerID(invitation.Server)
	if err != nil {
		return Message{}, err
	}
	call := network.Call{Server: server, Address: invitation.Address, Expires: invitation.Expires, State: "ringing"}
	if err := call.ID.UnmarshalText([]byte(invitation.ID)); err != nil {
		return Message{}, err
	}
	if call.Expires <= time.Now().UnixMilli() {
		return Message{}, errors.New("call expired")
	}
	note, err := c.core.InviteCall(peer, call)
	return messageFrom(note), err
}

func (c *Client) UpdateCall(number int64, state string) error {
	return c.core.UpdateCall(number, state)
}
