package sdk

import (
	"context"
	"errors"
	"time"

	"uniclog.io/sonoryx/internal/audio"
	"uniclog.io/sonoryx/internal/clientcore"
	"uniclog.io/sonoryx/internal/serverstatus"
	"uniclog.io/sonoryx/internal/soundprefs"
)

// Sound packs for SetSoundPack.
const (
	SoundPackShort  = soundprefs.SoundPackShort
	SoundPackSoft   = soundprefs.SoundPackSoft
	SoundPackLow    = soundprefs.SoundPackLow
	SoundPackDouble = soundprefs.SoundPackDouble
	SoundPackSignal = soundprefs.SoundPackSignal
)

// SoundCues lists the cue IDs of SetSoundCue, in a stable order: the user's
// own actions (mic-off, away, message-sent and so on), then other
// participants joining and leaving.
func SoundCues() []string { return append([]string(nil), soundprefs.ButtonCues...) }

var errPreviewBusy = errors.New("the microphone is in use by the voice session")

// errNoDevice: a hosted client plays previews through its own audio.
var errNoDevice = errors.New("this client has no SDK audio device")

type micTest struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// TestMicrophone runs the microphone through the noise filter and voice gate
// without a connection, until ctx ends: watch AudioMeter for the levels and
// State.Audio.Transmitting for the gate. It fails while a session holds the
// microphone; Connect and a new TestMicrophone end it.
func (c *Client) TestMicrophone(ctx context.Context) error {
	if c.audio == nil {
		return errNoDevice
	}
	c.stopMicTest()
	if active, _, _ := c.core.AudioConnectionState(); active {
		return errPreviewBusy
	}
	ctx, cancel := context.WithCancel(ctx)
	test := &micTest{cancel: cancel, done: make(chan struct{})}
	c.mu.Lock()
	c.micTest = test
	c.mu.Unlock()
	defer func() {
		cancel()
		c.mu.Lock()
		if c.micTest == test {
			c.micTest = nil
		}
		c.mu.Unlock()
		close(test.done)
	}()
	err := c.core.RunMicrophonePreview(ctx, func(config audio.CodecConfig) (audio.Recorder, error) {
		return c.audio.OpenRecorder(formatOf(config))
	})
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return nil
	}
	return err
}

// stopMicTest ends a running TestMicrophone and waits for the microphone.
func (c *Client) stopMicTest() {
	c.mu.Lock()
	test := c.micTest
	c.mu.Unlock()
	if test != nil {
		test.cancel()
		<-test.done
	}
}

// PreviewSounds plays every notification of the current sound pack at the
// sound volume. It plays through the session while connected and opens its
// own player otherwise. It returns when done or when ctx ends.
func (c *Client) PreviewSounds(ctx context.Context) error {
	pack, volume := c.core.SoundPreviewSettings()
	return c.playPreview(ctx, volume,
		func(ctx context.Context) bool { return c.core.PlaySoundPreviewInSession(ctx, pack) },
		func() [][]int16 { return c.core.RenderSoundPreview(pack, volume) },
		100*time.Millisecond)
}

// PreviewAnnouncements speaks every phrase in the selected voice and
// language, as PreviewSounds plays the sounds.
func (c *Client) PreviewAnnouncements(ctx context.Context) error {
	_, volume := c.core.SoundPreviewSettings()
	return c.playPreview(ctx, volume, c.core.PlayAnnouncementPreviewInSession, c.core.RenderAnnouncementPreview, 800*time.Millisecond)
}

func (c *Client) playPreview(ctx context.Context, volume float32, inSession func(context.Context) bool, render func() [][]int16, pause time.Duration) error {
	if volume <= 0 || inSession(ctx) {
		return nil
	}
	if c.audio == nil {
		return errNoDevice
	}
	format := DefaultAudioFormat()
	player, err := c.audio.OpenPlayer(format)
	if err != nil {
		return err
	}
	defer func() { _ = player.Close() }()
	frame := format.SamplesPerFrame * format.Channels
	for _, samples := range render() {
		// Whole frames, the last one padded with silence; Write paces them.
		for start := 0; start < len(samples); start += frame {
			chunk := make([]int16, frame)
			copy(chunk, samples[start:min(start+frame, len(samples))])
			if err := player.Write(chunk); err != nil {
				return err
			}
			if ctx.Err() != nil {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(pause):
		}
	}
	return nil
}

// ServerStatus is a server's public status, readable without connecting.
type ServerStatus struct {
	Online       bool   `json:"online"`
	Participants int    `json:"participants"`
	Version      string `json:"version"`
	PingMS       int64  `json:"pingMs"`
}

// QueryServer asks a server for its status in at most two seconds, for a
// server list. An unreachable server, or one that keeps its status private
// (the server option PublicStatus), is not an error: Online is false.
func QueryServer(ctx context.Context, address string) (ServerStatus, error) {
	endpoint, err := clientcore.ParseServerEndpoint(address)
	if err != nil {
		return ServerStatus{}, err
	}
	started := time.Now()
	count, version, err := serverstatus.QueryDetails(ctx, endpoint)
	if err != nil {
		if ctx.Err() != nil {
			return ServerStatus{}, ctx.Err()
		}
		return ServerStatus{}, nil
	}
	return ServerStatus{Online: true, Participants: int(count), Version: version, PingMS: time.Since(started).Milliseconds()}, nil
}
