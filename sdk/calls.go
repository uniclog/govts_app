package sdk

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"time"

	"uniclog.io/sonoryx/internal/auth"
	"uniclog.io/sonoryx/internal/clientcore"
	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/sdk/network/friends"
)

type CallView = clientcore.CallView

func (c *Client) CallView() CallView        { return c.core.CallView() }
func (c *Client) MuteCall(muted bool) error { return c.core.MuteCall(muted) }

// callGrace lets an answer given at the last moment reach the caller.
const callGrace = 2 * time.Second

// How far a call has got. Only one of the two final values can be set.
const (
	callWaiting int32 = iota
	callAnswered
	callExpired
)

// callOutcome names the state to record once the voice session is over. It is
// empty when the card already has a final state: a local cancellation that
// follows the peer's refusal must not hide the refusal.
func callOutcome(recorded string, progress int32, guest, expired, cancelled bool, err error) string {
	switch {
	case progress == callAnswered:
		return "ended"
	case recorded != "ringing" && recorded != "accepted":
		return ""
	case progress == callExpired || expired:
		return "missed"
	case cancelled || err == nil && guest:
		return "cancelled"
	}
	// The caller also gets here when the guest leaves before the sound starts.
	// The guest's own, more exact state replaces this one.
	return "failed"
}

// RunFriendCall reserves a room on a selected server, or accepts the
// invitation identified by Number. Cancel the context to hang up.
type FriendCall struct {
	Contact string
	Address string
	Number  int64
	Name    string
	Invited func(int64)
}

func (c *Client) RunFriendCall(ctx context.Context, chat *friends.Client, request FriendCall) error {
	person, err := chat.LookupContact(request.Contact)
	if err != nil || person.State != friends.Friend {
		return friends.ErrNoContact
	}
	user, err := network.ParseContact(chat.Contact())
	if err != nil {
		return err
	}
	state := chat.State()
	if state.Replaced || len(state.Servers) == 0 {
		return errors.New("friends unavailable")
	}
	options := clientcore.CallOptions{User: user, Name: request.Name}
	if options.Name == "" {
		options.Name = "SonoNet"
	}
	number := request.Number
	var expires int64
	var progress atomic.Int32
	callCtx, stop := context.WithCancel(ctx)
	defer stop()
	var expiry *time.Timer
	defer func() {
		if expiry != nil {
			expiry.Stop()
		}
	}()
	if number == 0 {
		relay, err := c.Servers().NetworkAddress(request.Address)
		if err != nil {
			return err
		}
		server, err := network.ParseServerID(relay)
		if err != nil || !slices.ContainsFunc(state.Servers, func(s friends.Server) bool {
			key, err := network.ParseServerID(s.Server)
			return err == nil && key == server && s.Chosen && s.Online
		}) {
			return errors.New("server is not registered or unavailable")
		}
		peer, err := network.ParseContact(person.Contact)
		if err != nil {
			return err
		}
		id := network.NewNoteID()
		options.Call = auth.Call{ID: id, Peer: peer}
		options.Address, options.Server = request.Address, server
		guestAddress, err := chat.VoiceAddress(ctx, relay)
		if err != nil {
			return err
		}
		if guestAddress == "" {
			guestAddress = request.Address
		}
		options.Reserved = func() error {
			if err := ctx.Err(); err != nil {
				return err
			}
			encoded, _ := id.MarshalText()
			expires = time.Now().Add(network.CallLifetime).UnixMilli()
			message, err := chat.InviteCall(person.Contact, friends.Call{ID: string(encoded), Server: server.String(), Address: guestAddress, Expires: expires})
			if err == nil {
				number = message.Number
				// The server's notice of the expiry can be lost.
				expiry = time.AfterFunc(network.CallLifetime+callGrace, func() {
					if progress.CompareAndSwap(callWaiting, callExpired) {
						stop()
					}
				})
				if request.Invited != nil {
					request.Invited(number)
				}
			}
			return err
		}
	} else {
		message, err := chat.Message(number)
		if err != nil || message.Mine || message.Contact != person.Contact || message.Call == nil || message.Call.State != "ringing" {
			return errors.New("invalid call invitation")
		}
		invite := message.Call
		expires = invite.Expires
		if expires <= time.Now().UnixMilli() {
			return errors.New("call expired")
		}
		var id network.NoteID
		if err := id.UnmarshalText([]byte(invite.ID)); err != nil {
			return err
		}
		peer, err := network.ParseContact(person.Contact)
		if err != nil {
			return err
		}
		options.Call = auth.Call{ID: id, Peer: peer, Guest: true}
		options.Address = invite.Address
		options.Server, err = network.ParseServerID(invite.Server)
		if err != nil {
			return err
		}
	}
	options.Answered = func() error {
		if !progress.CompareAndSwap(callWaiting, callAnswered) {
			return context.Canceled
		}
		return chat.UpdateCall(number, "accepted")
	}
	err = c.core.RunCall(callCtx, options)
	if number == 0 {
		return err
	}
	if errors.Is(err, auth.ErrCallTaken) {
		return chat.UpdateCall(number, "answeredElsewhere")
	}
	message, readErr := chat.Message(number)
	if readErr != nil || message.Call == nil {
		return errors.Join(err, readErr)
	}
	// The server starts its minute a little earlier than the invitation.
	expired := time.Now().Add(callGrace).UnixMilli() >= expires
	outcome := callOutcome(message.Call.State, progress.Load(), request.Number != 0, expired, ctx.Err() != nil, err)
	if outcome == "missed" {
		err = nil
	}
	if outcome == "" {
		return err
	}
	return errors.Join(err, chat.UpdateCall(number, outcome))
}
