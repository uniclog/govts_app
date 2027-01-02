package voice

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"uniclog.io/sonoryx/apps/server/internal/persist"
	"uniclog.io/sonoryx/internal/appversion"
	"uniclog.io/sonoryx/internal/audio"
	"uniclog.io/sonoryx/internal/auth"
	"uniclog.io/sonoryx/internal/clientcore"
	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/internal/protocol"
	"uniclog.io/sonoryx/internal/transport/udp"
	"uniclog.io/sonoryx/sdk"
)

type callAudio struct {
	sdk.NullAudio
	heard atomic.Bool
}

func (a *callAudio) NewSession() audio.Session { return a }
func (a *callAudio) OpenRecorder(c audio.CodecConfig) (audio.Recorder, error) {
	recorder, err := a.NullAudio.OpenRecorder(sdk.DefaultAudioFormat())
	return callRecorder{recorder}, err
}
func (a *callAudio) OpenPlayer(c audio.CodecConfig) (audio.DeafenPlayer, error) {
	player, err := a.NullAudio.OpenPlayer(sdk.DefaultAudioFormat())
	return callPlayer{player, &a.heard}, err
}

type callRecorder struct{ audio.Recorder }

func (r callRecorder) Read(samples []int16) (int, error) {
	n, err := r.Recorder.Read(samples)
	for i := range samples[:n] {
		samples[i] = int16((i%96 - 48) * 120)
	}
	return n, err
}

type callPlayer struct {
	audio.DeafenPlayer
	heard *atomic.Bool
}

func (p callPlayer) Write(samples []int16) error {
	for _, sample := range samples {
		if sample > 500 || sample < -500 {
			p.heard.Store(true)
			break
		}
	}
	return p.DeafenPlayer.Write(samples)
}

func TestDirectCallOverUDP(t *testing.T) {
	testDirectCallOverUDP(t, false)
}

func TestCallRetriesTemporaryAdmissionFailure(t *testing.T) {
	testDirectCallOverUDP(t, true)
}

func testDirectCallOverUDP(t *testing.T, retry bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 22*time.Second)
	defer cancel()
	hub := NewHub()
	version, err := appversion.Parse(appversion.MinimumServerVersion)
	if err != nil {
		t.Fatal(err)
	}
	hub.SetServerVersion(version)
	codec := protocol.NewSecureDatagramCodec(true)
	authenticator := newTestAuthenticator(t, codec)
	raw, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := udp.NewServerPacketConn(raw, codec)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	newClient := func(key ed25519.PrivateKey) (*clientcore.App, network.ID, *callAudio) {
		if key == nil {
			_, generated, err := ed25519.GenerateKey(rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			key = generated
		}
		keys, err := network.DeriveChatKeys(key.Seed())
		if err != nil {
			t.Fatal(err)
		}
		device := &callAudio{}
		app := clientcore.New(clientcore.Options{Audio: device, PinsPath: filepath.Join(t.TempDir(), "pins.json"), Identity: func() (ed25519.PrivateKey, error) { return key, nil }})
		app.SetVADEnabled(false)
		if err := app.SetNoiseSuppressor(audio.NoiseOff); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = app.Close(context.Background()) })
		return app, keys.ID(), device
	}
	caller, callerID, callerAudio := newClient(nil)
	_, guestKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	guest, guestID, guestAudio := newClient(guestKey)
	other, otherID, _ := newClient(nil)
	var rejectOnce atomic.Bool
	authenticator.AllowCall = func(id network.ID, initiator bool) (bool, error) {
		if initiator && rejectOnce.Swap(false) {
			return false, errors.New("temporary lookup failure")
		}
		return !initiator || id == callerID, nil
	}
	go ServeUDP(ctx, conn, hub, NewRequestCache(), authenticator, nil)
	go DispatchEvents(ctx, hub, conn)
	id := network.NewNoteID()
	options := clientcore.CallOptions{Address: raw.LocalAddr().String(), Server: network.PublicID(authenticator.signer), Call: auth.Call{ID: id, Peer: callerID, Guest: true}, Name: "Guest"}
	reserved := make(chan struct{})
	callerDone := make(chan error, 1)
	go func() {
		request := options
		request.Call.Guest = false
		request.Name, request.User, request.Call.Peer = "Caller", callerID, guestID
		request.Reserved = func() error { close(reserved); return nil }
		callerDone <- caller.RunCall(ctx, request)
	}()
	select {
	case <-reserved:
	case err := <-callerDone:
		t.Fatal(err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	options.User = otherID
	if err := other.RunCall(ctx, options); err == nil || ctx.Err() != nil {
		t.Fatalf("third participant: %v", err)
	}
	options.User = guestID
	guestCtx, end := context.WithCancel(ctx)
	defer end()
	guestDone := make(chan error, 1)
	go func() { guestDone <- guest.RunCall(guestCtx, options) }()
	for caller.CallView().Phase != "connected" || guest.CallView().Phase != "connected" || !callerAudio.heard.Load() || !guestAudio.heard.Load() {
		select {
		case err := <-callerDone:
			t.Fatalf("caller: %v", err)
		case err := <-guestDone:
			t.Fatalf("guest: %v", err)
		case <-ctx.Done():
			t.Fatalf("caller %v heard=%v, guest %v heard=%v", caller.CallView(), callerAudio.heard.Load(), guest.CallView(), guestAudio.heard.Load())
		case <-time.After(20 * time.Millisecond):
		}
	}
	if snapshot := hub.ClientSnapshot(); len(snapshot.Participants) != 0 || len(snapshot.Channels) != 1 || hub.Count() != 0 {
		t.Fatalf("call leaked to space: %+v", snapshot)
	}
	second, _, _ := newClient(guestKey)
	if err := second.RunCall(ctx, options); !errors.Is(err, auth.ErrCallTaken) {
		t.Fatalf("second guest device: %v", err)
	}
	if guest.CallView().Phase != "connected" || caller.CallView().Phase != "connected" {
		t.Fatal("the losing device interrupted the conversation")
	}
	if retry {
		hub.mu.Lock()
		room := hub.calls[id]
		previous := room.sessions[0]
		rejectOnce.Store(true)
		hub.detachCallLocked(hub.sessions[previous], time.Now())
		hub.mu.Unlock()
		for {
			hub.mu.RLock()
			current := room.sessions[0]
			hub.mu.RUnlock()
			if current != 0 && current != previous && caller.CallView().Phase == "connected" {
				break
			}
			select {
			case err := <-callerDone:
				t.Fatalf("caller ended after temporary refusal: %v", err)
			case <-ctx.Done():
				t.Fatal("caller failed to reconnect")
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	end()
	if err := <-guestDone; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	for {
		hub.mu.RLock()
		empty := len(hub.calls) == 0 && len(hub.sessions) == 0
		hub.mu.RUnlock()
		if empty {
			break
		}
		if ctx.Err() != nil {
			t.Fatal("call was not released")
		}
		time.Sleep(10 * time.Millisecond)
	}
	select {
	case err := <-callerDone:
		if err != nil {
			t.Fatalf("normal hangup reported as a failure: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("caller did not receive the end of the call")
	}
}

func TestSpaceModerationCannotRemoveCallParticipants(t *testing.T) {
	h := NewHub()
	h.SetMaxSessions(3)
	addr := func(port int) *net.UDPAddr { return &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port} }
	permissions := uint8(persist.PermissionKick | persist.PermissionBan | persist.PermissionDrag)
	moderator, _, err := h.CreateAuthenticatedSession("moderator", addr(1), 5, 0, permissions, false)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	user, peer := [32]byte{1}, [32]byte{2}
	id := network.NewNoteID()
	caller, _, err := h.connectCall(user, auth.Call{ID: id, Peer: peer}, "caller", addr(2), now)
	if err != nil {
		t.Fatal(err)
	}
	guest, _, err := h.connectCall(peer, auth.Call{ID: id, Peer: user, Guest: true}, "guest", addr(3), now)
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []uint64{caller.ID, guest.ID} {
		for _, permission := range []uint8{persist.PermissionKick, persist.PermissionBan, persist.PermissionDrag} {
			if _, err := h.CheckModeration(moderator.ID, target, permission); !errors.Is(err, ErrPermissionDenied) {
				t.Fatalf("moderation permission %d: %v", permission, err)
			}
		}
		if _, err := h.Kick(moderator.ID, target); !errors.Is(err, ErrPermissionDenied) {
			t.Fatalf("kick: %v", err)
		}
	}
	h.Remove(guest.ID)
	if len(h.calls) != 0 || len(h.sessions) != 1 || h.reservedSeatsLocked() != 0 {
		t.Fatal("call seats were not released on hangup")
	}
}

func TestCallSeatAndExpiry(t *testing.T) {
	h := NewHub()
	h.SetMaxSessions(2)
	now := time.Now()
	caller, guest := [32]byte{1}, [32]byte{2}
	id := network.NewNoteID()
	start := auth.Call{ID: id, Peer: guest}
	accept := auth.Call{ID: id, Peer: caller, Guest: true}
	addr := func(port int) *net.UDPAddr { return &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port} }
	first, _, err := h.connectCall(caller, start, "caller", addr(1), now)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.CreateAuthenticatedSession("space", addr(3), 1, 0, 0, false); !errors.Is(err, ErrServerFull) {
		t.Fatalf("reserved seat was reused: %v", err)
	}
	if _, _, err := h.connectCall(guest, accept, "guest", addr(2), now.Add(network.CallLifetime)); !errors.Is(err, errCallUnavailable) {
		t.Fatalf("late join: %v", err)
	}
	second, _, err := h.connectCall(guest, accept, "guest", addr(2), now.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.connectCall(guest, accept, "guest", addr(3), now.Add(2*time.Second)); !errors.Is(err, errCallUnavailable) {
		t.Fatalf("second device: %v", err)
	}
	if err := h.JoinChannel(second.ID, DefaultChannelID); !errors.Is(err, ErrChannelForbidden) {
		t.Fatalf("guest joined space: %v", err)
	}
	accept.Previous = second.ID
	reconnected, replaced, err := h.connectCall(guest, accept, "guest", addr(3), now.Add(3*time.Second))
	if err != nil || len(replaced) != 1 || reconnected.ChannelID != first.ChannelID || reconnected.ID == second.ID {
		t.Fatalf("reconnect: %v %v", replaced, err)
	}
	// The acknowledgement was lost: the client still knows only the old ID.
	again, replaced, err := h.connectCall(guest, accept, "guest", addr(4), now.Add(4*time.Second))
	if err != nil || len(replaced) != 1 || replaced[0] != reconnected.ID {
		t.Fatalf("reconnect after a lost acknowledgement: %v %v", replaced, err)
	}
	h.confirmCallSession(again.ID)
	if _, _, err := h.connectCall(guest, accept, "guest", addr(2), now.Add(5*time.Second)); !errors.Is(err, errCallUnavailable) {
		t.Fatalf("replayed reconnect: %v", err)
	}
	h.RemoveInactive(now.Add(40*time.Second), 30*time.Second)
	h.RemoveInactive(now.Add(71*time.Second), 30*time.Second)
	if len(h.calls) != 0 || len(h.sessions) != 0 {
		t.Fatal("abandoned room was not released")
	}
}

type callEndedWriter []uint64

func (w *callEndedWriter) WritePacket(id uint64, _ *net.UDPAddr, packet protocol.VoicePacket) error {
	if packet.Type == protocol.PacketCallEnded {
		*w = append(*w, id)
	}
	return nil
}

func TestExpiredCallNotifiesCaller(t *testing.T) {
	h := NewHub()
	now := time.Now()
	caller, _, err := h.connectCall([32]byte{1}, auth.Call{ID: network.NewNoteID(), Peer: [32]byte{2}}, "caller", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1}, now)
	if err != nil {
		t.Fatal(err)
	}
	removed := h.RemoveInactive(now.Add(network.CallLifetime), 2*network.CallLifetime)
	var sent callEndedWriter
	for _, s := range removed {
		NotifyExpiredCall(&sent, s)
	}
	if len(removed) != 1 || len(sent) != 3 || sent[0] != caller.ID {
		t.Fatalf("removed %d sessions, notices %v", len(removed), sent)
	}
}
