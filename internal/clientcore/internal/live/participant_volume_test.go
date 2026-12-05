package client

import (
	"math"
	"testing"
	"time"
)

func TestParticipantVolumeValidationAndCleanup(t *testing.T) {
	audio := NewAudioControlState(nil)
	if err := audio.SetParticipantVolume(7, 1.5); err != nil {
		t.Fatal(err)
	}
	if got := audio.ParticipantVolume(7); got != 1.5 {
		t.Fatalf("volume = %v", got)
	}
	for _, value := range []float32{-0.1, MaxParticipantVolume + 0.1, float32(math.NaN()), float32(math.Inf(1))} {
		if err := audio.SetParticipantVolume(7, value); err == nil {
			t.Fatalf("accepted invalid volume %v", value)
		}
	}
	audio.RemoveParticipantVolume(7)
	if got := audio.ParticipantVolume(7); got != 1 {
		t.Fatalf("volume after cleanup = %v", got)
	}
}

func equalSamples(a, b []int16) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestNotificationFramesArePlaybackSizedAndBounded(t *testing.T) {
	frames := notificationFrames(NotificationSound{Kind: NotificationScreenStarted, PlaybackEpoch: 4})
	want := int((NotificationCueDuration("", NotificationScreenStarted) + 19*time.Millisecond) / (20 * time.Millisecond))
	if len(frames) != want {
		t.Fatalf("frame count = %d, want %d", len(frames), want)
	}
	for _, frame := range frames {
		if len(frame.Samples) != 960 || frame.PlaybackEpoch != 4 {
			t.Fatalf("invalid notification frame: samples=%d epoch=%d", len(frame.Samples), frame.PlaybackEpoch)
		}
	}
}
