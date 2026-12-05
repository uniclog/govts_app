package nativeaudio

import (
	"encoding/binary"
	"sync"
)

// playbackBuffer queues mixed S16LE PCM for the device callback, which is also
// the playout clock: every frame of audio the device consumes, silence
// included, is one tick, and the receive pipeline answers each tick with one
// mixed frame. The queue therefore stays at the level it started with, the
// lead, instead of drifting between two clocks.
//
// The lead is one device period rounded up to whole codec frames, so the next
// frame has a full period to arrive. It is rebuilt with silence whenever the
// queue ran dry: at the start of every talkspurt and after a late frame.
//
// With fade set, every edge between audio and silence is smoothed: running
// dry inside a read fades the last audio out; running dry exactly at a read
// boundary, which the steady state does on every tick, is only known on the
// next read, so that read starts with a decay from the last sample played; a
// silent frame (the mixer's filler for an empty tick) starts with the same
// decay from the queued tail; the next audio fades in. An overflow drops to
// target in one cut spliced with a crossfade, rather than trimming samples
// mid-cycle. Zero frame, target or fade keeps the plain behaviour.
type playbackBuffer struct {
	mu    sync.Mutex
	data  []byte
	limit int
	// target is the level an overflow cuts the queue back to; never below
	// the lead.
	target int
	// fade is the ramp and crossfade length in bytes, a whole number of
	// sample frames.
	fade int
	// frame is one codec frame in bytes: the unit of ticks and of the lead.
	frame int
	// consumed counts bytes the device took since the last whole tick.
	consumed int
	// period is the largest single device read seen, in bytes.
	period int
	// starved reports that the device last read past the end of the audio,
	// so the next audio starts with a fade-in and a rebuilt lead.
	starved bool
	// sample is one sample frame in bytes (channels × 2); 0 means mono.
	sample int
	// played is the last sample frame the device read, the start of a decay
	// when the queue turns out to be empty.
	played []byte
	// silent reports that the last pushed data was all zero, so the next
	// audio fades in.
	silent bool
}

func (b *playbackBuffer) Read(dst []byte) (int, error) {
	b.read(dst)
	return len(dst), nil
}

// read fills dst for the device and reports how many whole codec frames the
// device has consumed with it.
func (b *playbackBuffer) read(dst []byte) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := copy(dst, b.data)
	clear(dst[n:])
	b.data = b.data[n:]
	if b.fade > 0 && n < len(dst) {
		if n > 0 {
			rampPCM(dst[:n], b.fade, false)
		} else if !b.starved {
			// The previous read ended the audio exactly at its boundary.
			decayPCM(dst, b.played, b.fade)
		}
		b.starved = true
	}
	if b.fade > 0 {
		b.played = append(b.played[:0], b.lastSample(dst[:n])...)
	}
	if b.frame <= 0 {
		return 0
	}
	b.period = max(b.period, len(dst))
	b.consumed += len(dst)
	ticks := b.consumed / b.frame
	b.consumed %= b.frame
	return ticks
}

// lead is the queue level a talkspurt starts with: one device period rounded
// up to whole codec frames, at least one frame.
func (b *playbackBuffer) lead() int {
	if b.frame <= 0 {
		return 0
	}
	return max(1, (b.period+b.frame-1)/b.frame) * b.frame
}

// push reports how many queued or new bytes it discarded to stay in limit.
func (b *playbackBuffer) push(data []byte) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	silent := b.fade > 0 && silentPCM(data)
	if b.starved && len(b.data) == 0 && b.fade > 0 {
		b.starved = false
		resumed := make([]byte, max(0, b.lead()-len(data)), b.lead()+len(data))
		at := len(resumed)
		resumed = append(resumed, data...)
		rampPCM(resumed[at:], b.fade, true)
		data = resumed
	} else if b.fade > 0 && silent != b.silent {
		data = append([]byte(nil), data...)
		if silent {
			tail := b.played
			if len(b.data) > 0 {
				tail = b.lastSample(b.data)
			}
			decayPCM(data, tail, b.fade)
		} else {
			rampPCM(data, b.fade, true)
		}
	}
	if b.fade > 0 {
		b.silent = silent
	}
	if len(data) >= b.limit {
		dropped := len(b.data) + len(data) - b.limit
		b.data = append(b.data[:0], data[len(data)-b.limit:]...)
		return dropped
	}
	excess := len(b.data) + len(data) - b.limit
	if excess <= 0 {
		b.data = append(b.data, data...)
		return 0
	}
	target := max(b.target, b.lead())
	if b.target <= 0 || b.fade <= 0 || target < b.fade || target > b.limit {
		b.data = append(b.data[excess:], data...)
		return excess
	}
	combined := append(b.data, data...)
	cut := len(combined) - target
	// The device continues with combined[0:]; blend that into combined[cut:]
	// so the jump forward is continuous on both sides.
	spliced := make([]byte, target)
	crossfadePCM(spliced[:b.fade], combined[:b.fade], combined[cut:cut+b.fade])
	copy(spliced[b.fade:], combined[cut+b.fade:])
	b.data = spliced
	return cut
}

func (b *playbackBuffer) len() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.data)
}

func (b *playbackBuffer) clear() {
	b.mu.Lock()
	b.data = nil
	b.starved = true
	b.mu.Unlock()
}

// lastSample returns the last sample frame of pcm, nil when pcm is shorter.
func (b *playbackBuffer) lastSample(pcm []byte) []byte {
	size := b.sample
	if size <= 0 {
		size = 2
	}
	if len(pcm) < size {
		return nil
	}
	return pcm[len(pcm)-size:]
}

// silentPCM reports whether pcm is all zero.
func silentPCM(pcm []byte) bool {
	for _, value := range pcm {
		if value != 0 {
			return false
		}
	}
	return true
}

// decayPCM overwrites the start of silent pcm with a linear decay from the
// sample frame from towards zero over at most fade bytes, so audio that
// stopped at from continues to silence without a step.
func decayPCM(pcm, from []byte, fade int) {
	size := len(from)
	if size == 0 || size%2 != 0 {
		return
	}
	length := min(fade, len(pcm)) / size
	for i := 0; i < length; i++ {
		weight := 1 - float32(i+1)/float32(length+1)
		for c := 0; c < size; c += 2 {
			sample := float32(int16(binary.LittleEndian.Uint16(from[c:])))
			binary.LittleEndian.PutUint16(pcm[i*size+c:], uint16(int16(sample*weight)))
		}
	}
}

// rampPCM fades S16LE samples in at the start of pcm or out at its end over at
// most fade bytes.
func rampPCM(pcm []byte, fade int, in bool) {
	length := min(fade, len(pcm)) / 2
	if length == 0 {
		return
	}
	start := 0
	if !in {
		start = len(pcm)/2 - length
	}
	for i := 0; i < length; i++ {
		weight := float32(i+1) / float32(length+1)
		if !in {
			weight = 1 - weight
		}
		at := (start + i) * 2
		sample := float32(int16(binary.LittleEndian.Uint16(pcm[at:])))
		binary.LittleEndian.PutUint16(pcm[at:], uint16(int16(sample*weight)))
	}
}

// crossfadePCM writes from fading into to, sample by sample, into dst.
func crossfadePCM(dst, from, to []byte) {
	count := len(dst) / 2
	for i := 0; i < count; i++ {
		weight := float32(i+1) / float32(count+1)
		a := float32(int16(binary.LittleEndian.Uint16(from[i*2:])))
		b := float32(int16(binary.LittleEndian.Uint16(to[i*2:])))
		binary.LittleEndian.PutUint16(dst[i*2:], uint16(int16(a+(b-a)*weight)))
	}
}
