package friendchat

import (
	"context"
	"errors"
	"strconv"
	"time"

	"uniclog.io/sonoryx/sdk"
	"uniclog.io/sonoryx/sdk/network/friends"
)

type activeCall struct {
	contact string
	name    string
	number  int64
	cancel  context.CancelFunc
	done    chan struct{}
}

type CallView struct {
	sdk.CallView
	Name      string `json:"name"`
	Contact   string `json:"contact"`
	MessageID string `json:"messageId,omitempty"`
	Error     bool   `json:"error"`
}

// CallTarget describes one window. A pending invitation is checked against
// the local database again when the webview starts and before accepting.
type CallTarget struct {
	Address   string `json:"address,omitempty"`
	Contact   string `json:"contact"`
	Name      string `json:"name"`
	MessageID string `json:"messageId,omitempty"`
	Expires   int64  `json:"expires,omitempty"`
}

func (s *Chat) CallTarget(contact, message string) (CallTarget, error) {
	client, err := s.Client()
	if err != nil {
		return CallTarget{}, err
	}
	person, err := client.LookupContact(contact)
	if err != nil || person.State != friends.Friend {
		return CallTarget{}, friends.ErrNoContact
	}
	target := CallTarget{Contact: contact, Name: (names{person: person}).displayName(), MessageID: message}
	if message == "" {
		return target, nil
	}
	number, err := strconv.ParseInt(message, 10, 64)
	if err != nil || number <= 0 {
		return CallTarget{}, errors.New("invalid invitation")
	}
	note, err := client.Message(number)
	if err != nil || note.Mine || note.Contact != contact || note.Call == nil || note.Call.State != "ringing" || note.Call.Expires <= time.Now().UnixMilli() {
		return CallTarget{}, errors.New("invalid invitation")
	}
	target.Expires = note.Call.Expires
	target.Address = note.Call.Address
	return target, nil
}

func (s *Chat) StartCall(voice *sdk.Client, contact, address, message string) error {
	target, err := s.CallTarget(contact, message)
	if err != nil {
		return err
	}
	client, err := s.Client()
	if err != nil {
		return err
	}
	var number int64
	if message != "" {
		number, _ = strconv.ParseInt(message, 10, 64)
	}
	ctx, cancel := context.WithCancel(context.Background())
	call := &activeCall{contact: contact, name: target.Name, number: number, cancel: cancel, done: make(chan struct{})}
	s.mu.Lock()
	if s.call != nil || s.client != client {
		s.mu.Unlock()
		cancel()
		return errors.New("call unavailable")
	}
	s.call = call
	s.callFailed = false
	s.mu.Unlock()
	if s.Event != nil {
		s.Event("call")
	}
	go func() {
		defer close(call.done)
		defer cancel()
		err := voice.RunFriendCall(ctx, client, sdk.FriendCall{
			Contact: contact, Address: address, Number: number, Name: s.ownName(),
			Invited: func(number int64) {
				s.mu.Lock()
				call.number = number
				s.mu.Unlock()
			},
		})
		s.mu.Lock()
		s.call = nil
		s.callFailed = s.callFailed || err != nil && ctx.Err() == nil
		s.mu.Unlock()
		if s.Event != nil {
			s.Event("call")
		}
	}()
	return nil
}

func (s *Chat) CallView(voice *sdk.Client) CallView {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.call == nil {
		failed := s.callFailed
		s.callFailed = false
		return CallView{Error: failed}
	}
	view := voice.CallView()
	if view.Phase == "" {
		view.Phase = "connecting"
	}
	result := CallView{CallView: view, Contact: s.call.contact, Name: s.call.name}
	if s.call.number != 0 {
		result.MessageID = strconv.FormatInt(s.call.number, 10)
	}
	return result
}

func (s *Chat) EndCall() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.call != nil {
		s.call.cancel()
	}
}

func (s *Chat) DeclineCall(contact, message string) error {
	if _, err := s.CallTarget(contact, message); err != nil || message == "" {
		return errors.New("invalid invitation")
	}
	client, err := s.Client()
	if err != nil {
		return err
	}
	number, _ := strconv.ParseInt(message, 10, 64)
	return client.UpdateCall(number, "declined")
}
