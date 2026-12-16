package client

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"uniclog.io/sonoryx/internal/audio"
	"uniclog.io/sonoryx/internal/domain"
)

// Helpers used only by tests.

func (b *streamJitterBuffers) Push(frame audio.MediaFrame) []audio.MediaFrame {
	return b.PushAt(frame, time.Now())
}

func (b *jitterBuffer) Stats() jitterBufferStats {
	return b.stats
}

func (b *jitterBuffer) Push(frame audio.MediaFrame) []audio.MediaFrame {
	return b.PushBatch([]audio.MediaFrame{frame})
}

// mixPCMFrames sums frames with plain int16 saturation and no limiter state.
func mixPCMFrames(frames []audio.MediaPCMFrame) audio.PCMFrame {
	sums, mixed := sumPCMFrames(frames)
	mixed.Samples = make([]int16, len(sums))
	for i, sum := range sums {
		mixed.Samples[i] = clampInt16(int64(math.Round(float64(sum))))
	}
	return mixed
}

func ResolveChannel(snapshot domain.ServerSnapshot, selector string) (domain.ChannelID, error) {
	if id, err := strconv.ParseUint(selector, 10, 64); err == nil && id != 0 {
		for _, c := range snapshot.Channels {
			if uint64(c.ID) == id {
				return c.ID, nil
			}
		}
		return 0, fmt.Errorf("channel %d not found", id)
	}
	var found domain.ChannelID
	for _, c := range snapshot.Channels {
		if strings.EqualFold(c.Name, selector) {
			if found != 0 {
				return 0, fmt.Errorf("channel name %q is ambiguous; use channel ID", selector)
			}
			found = c.ID
		}
	}
	if found == 0 {
		return 0, fmt.Errorf("channel %q not found", selector)
	}
	return found, nil
}
