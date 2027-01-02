package sdk

import (
	"uniclog.io/sonoryx/sdk/servers"

	"context"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"uniclog.io/sonoryx/sdk/internal/sdktest"
	"uniclog.io/sonoryx/sdk/sound"
)

// countingAudio is NullAudio whose players count the samples they get.
type countingAudio struct {
	NullAudio
	samples *atomic.Int64
}

type countingPlayer struct {
	Player
	samples *atomic.Int64
}

func (a countingAudio) OpenPlayer(format AudioFormat) (Player, error) {
	player, err := a.NullAudio.OpenPlayer(format)
	return countingPlayer{Player: player, samples: a.samples}, err
}

func (p countingPlayer) Write(samples []int16) error {
	if len(samples) != DefaultAudioFormat().SamplesPerFrame {
		panic("preview wrote a partial frame")
	}
	p.samples.Add(int64(len(samples)))
	return p.Player.Write(samples)
}

func TestPreviewsWithoutConnection(t *testing.T) {
	var samples atomic.Int64
	client, err := New(Config{DataDir: t.TempDir(), Audio: countingAudio{samples: &samples}})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close(context.Background())
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if err := client.Voice().TestMicrophone(ctx); err != nil {
		t.Fatal(err)
	}
	if err := client.Sound().Preview(t.Context()); err != nil {
		t.Fatal(err)
	}
	if samples.Load() == 0 {
		t.Fatal("sound preview played nothing")
	}
	if err := client.Sound().SetVolume(0); err != nil {
		t.Fatal(err)
	}
	before := samples.Load()
	if err := client.Sound().PreviewAnnouncements(t.Context()); err != nil || samples.Load() != before {
		t.Fatalf("muted preview played %d samples, %v", samples.Load()-before, err)
	}
	if len(sound.Cues()) == 0 || len(client.Preferences().SoundCues) != len(sound.Cues()) {
		t.Fatal("cue list and preferences disagree")
	}
}

func TestConnectStopsMicrophoneTest(t *testing.T) {
	server := sdktest.StartServer(t)
	client := newTestClient(t)
	done := make(chan error, 1)
	go func() { done <- client.Voice().TestMicrophone(context.Background()) }()
	time.Sleep(100 * time.Millisecond)
	if err := client.Connect(ConnectOptions{Name: "Mic", Server: server}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Connect did not stop the microphone test")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	waitState(ctx, t, client, connected)
	if err := client.Voice().TestMicrophone(ctx); err == nil {
		t.Fatal("microphone test ran during a session")
	}
}

func TestQueryServer(t *testing.T) {
	server := sdktest.StartServer(t)
	_, port, err := net.SplitHostPort(server)
	if err != nil {
		t.Fatal(err)
	}
	server = net.JoinHostPort("localhost", port)
	status, err := servers.Query(t.Context(), server)
	if err != nil || !status.Online || status.Version == "" {
		t.Fatalf("status = %+v, %v", status, err)
	}
	// A closed UDP port: offline, not an error.
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	address := conn.LocalAddr().String()
	_ = conn.Close()
	if status, err := servers.Query(t.Context(), address); err != nil || status.Online {
		t.Fatalf("closed port status = %+v, %v", status, err)
	}
	if _, err := servers.Query(t.Context(), "not an address"); err == nil {
		t.Fatal("invalid address accepted")
	}
}
