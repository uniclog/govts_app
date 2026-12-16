package sdk

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"testing"
	"time"

	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
	"uniclog.io/sonoryx/sdk/internal/sdktest"
	"uniclog.io/sonoryx/sdk/screen"
)

// peerOffer builds a gathered WebRTC offer with one video transceiver.
func peerOffer(ctx context.Context, t *testing.T, direction webrtc.RTPTransceiverDirection) (*webrtc.PeerConnection, *webrtc.TrackLocalStaticRTP, screen.SessionDescription) {
	var track *webrtc.TrackLocalStaticRTP
	t.Helper()
	pc, err := webrtc.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pc.Close() })
	if direction == webrtc.RTPTransceiverDirectionSendonly {
		track, err = webrtc.NewTrackLocalStaticRTP(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeVP8, ClockRate: 90000}, "screen", "sdk")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pc.AddTransceiverFromTrack(track, webrtc.RTPTransceiverInit{Direction: direction}); err != nil {
			t.Fatal(err)
		}
	} else if _, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeVideo, webrtc.RTPTransceiverInit{Direction: direction}); err != nil {
		t.Fatal(err)
	}
	offer, err := pc.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	gathered := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(offer); err != nil {
		t.Fatal(err)
	}
	select {
	case <-gathered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	local := pc.LocalDescription()
	return pc, track, screen.SessionDescription{Type: local.Type.String(), SDP: local.SDP}
}

func applyAnswer(t *testing.T, pc *webrtc.PeerConnection, answer screen.SessionDescription) {
	t.Helper()
	if answer.Type != "answer" || answer.SDP == "" {
		t.Fatalf("answer = %+v", answer)
	}
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer.SDP}); err != nil {
		t.Fatal(err)
	}
}

func trustMedia(ctx context.Context, t *testing.T, client *Client) {
	t.Helper()
	identity, err := client.Screen().Identity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if identity.Known || identity.Trusted || identity.Fingerprint == "" {
		t.Fatalf("first identity = %+v", identity)
	}
	if _, _, err := client.Screen().Share(ctx, screen.SessionDescription{Type: "offer", SDP: "v=0"}); err == nil {
		t.Fatal("screen published before the key was trusted")
	}
	if err := client.Screen().Trust(ctx, identity); err != nil {
		t.Fatal(err)
	}
	identity, err = client.Screen().Identity(ctx)
	if err != nil || !identity.Trusted || !identity.Known {
		t.Fatalf("identity after trust = %+v, %v", identity, err)
	}
}

func TestScreenShareAndWatch(t *testing.T) {
	server := sdktest.Start(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	alice, bob := newTestClient(t), newTestClient(t)
	for name, client := range map[string]*Client{"Alice": alice, "Bob": bob} {
		if err := client.Connect(ConnectOptions{Name: name, Server: server.Address}); err != nil {
			t.Fatal(err)
		}
		waitState(ctx, t, client, connected)
	}
	trustMedia(ctx, t, alice)
	if identity, err := alice.Screen().Identity(ctx); err != nil || identity.Fingerprint != server.MediaFingerprint {
		t.Fatalf("pinned %q, server presents %q (%v)", identity.Fingerprint, server.MediaFingerprint, err)
	}
	trustMedia(ctx, t, bob)
	if _, err := alice.Screen().Capabilities(ctx); err != nil {
		t.Fatal(err)
	}

	publisher, track, offer := peerOffer(ctx, t, webrtc.RTPTransceiverDirectionSendonly)
	streamID, answer, err := alice.Screen().Share(ctx, offer)
	if err != nil {
		t.Fatal(err)
	}
	applyAnswer(t, publisher, answer)
	go sendKeyFrames(ctx, track)
	waitState(ctx, t, bob, func(s State) bool {
		for _, stream := range s.ScreenStreams {
			if stream.ID == streamID {
				return true
			}
		}
		return false
	})

	var id [8]byte
	_, _ = rand.Read(id[:])
	subscriber := hex.EncodeToString(id[:])
	viewer, _, offer := peerOffer(ctx, t, webrtc.RTPTransceiverDirectionRecvonly)
	answer, err = bob.Screen().Watch(ctx, streamID, subscriber, offer)
	if err != nil {
		t.Fatal(err)
	}
	applyAnswer(t, viewer, answer)
	if err := bob.Screen().StopWatching(ctx, streamID, subscriber); err != nil {
		t.Fatal(err)
	}
	if err := alice.Screen().StopSharing(ctx, streamID); err != nil {
		t.Fatal(err)
	}
	waitState(ctx, t, bob, func(s State) bool { return len(s.ScreenStreams) == 0 })
}

// sendKeyFrames streams one-packet VP8 key frames: the server announces a
// screen only after its first video packet.
func sendKeyFrames(ctx context.Context, track *webrtc.TrackLocalStaticRTP) {
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	var sequence uint16
	var timestamp uint32
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		payload := make([]byte, 100)
		payload[0] = 0x10 // start of a VP8 partition; payload[1] 0 marks a key frame
		timestamp += 4500
		_ = track.WriteRTP(&rtp.Packet{Header: rtp.Header{Version: 2, SequenceNumber: sequence, Timestamp: timestamp, Marker: true}, Payload: payload})
		sequence++
	}
}
