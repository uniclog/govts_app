//go:build (production || aec3) && windows && amd64 && cgo

package aec3

import (
	"encoding/binary"
	"math"
	"math/rand"
	"testing"
	"time"
)

const frame = 2 * block

// room plays a synthetic voice and returns it to the microphone 40 ms later.
// Noise would not do: WebRTC takes it for the background of the room.
type room struct {
	phase  float64
	quiet  bool
	played []int16
}

func newRoom() *room {
	return &room{played: make([]int16, 2*frame)}
}

func (r *room) frame(ref *Reference) []int16 {
	pcm := make([]byte, frame*2)
	mic := make([]int16, frame)
	for i := range mic {
		at := len(r.played)
		// The pitch glides between 90 and 170 Hz, like intonation.
		r.phase += 2 * math.Pi * (130 + 40*math.Sin(2*math.Pi*0.7*float64(at)/48000)) / 48000
		value := 0.0
		for h := 1.0; h <= 30; h++ {
			value += math.Sin(h*r.phase) / h
		}
		sample := int16(9000 * value * syllable(at))
		if r.quiet {
			sample = 0
		}
		binary.LittleEndian.PutUint16(pcm[i*2:], uint16(sample))
		r.played = append(r.played, sample)
		mic[i] = r.played[len(r.played)-1-2*frame] / 3
	}
	ref.Push(pcm)
	return mic
}

// syllable is a loudness envelope: 4 syllables a second with pauses between.
func syllable(at int) float64 {
	return max(0, math.Sin(2*math.Pi*4*float64(at)/48000))
}

func energy(samples []int16) (sum float64) {
	for _, sample := range samples {
		sum += float64(sample) * float64(sample)
	}
	return sum
}

func start(t *testing.T) (*Canceller, *Reference) {
	t.Helper()
	ref := &Reference{}
	c := New(ref)
	t.Cleanup(c.Close)
	process(t, c, make([]int16, frame), 1)
	return c, ref
}

func process(t *testing.T, c *Canceller, mic []int16, epoch uint64) {
	t.Helper()
	if err := c.Process(mic, true, epoch, 1); err != nil {
		t.Fatal(err)
	}
}

func TestEchoIsRemovedAlsoAfterMute(t *testing.T) {
	c, ref := start(t)
	r := newRoom()
	var spent time.Duration
	reduction := func(frames int, epoch uint64) float64 {
		var in, out float64
		for range frames {
			mic := r.frame(ref)
			in += energy(mic)
			began := time.Now()
			process(t, c, mic, epoch)
			spent += time.Since(began)
			out += energy(mic)
		}
		return 10 * math.Log10((in+1)/(out+1))
	}
	reduction(250, 1)
	before := reduction(50, 1)
	for range 100 {
		if err := c.ObserveMuted(r.frame(ref), true, 1); err != nil {
			t.Fatal(err)
		}
	}
	after := reduction(25, 2)
	r.quiet = true
	reduction(150, 2)
	r.quiet = false
	pause := reduction(25, 2)
	t.Logf("echo reduction %.1f dB, %.1f dB after a mute, %.1f dB after a pause; %v per 20 ms", before, after, pause, spent/500)
	if before < 25 || after < 25 || pause < 20 {
		t.Fatal("the echo is audible")
	}
}

func TestVoiceSurvivesPlayback(t *testing.T) {
	c, ref := start(t)
	r := newRoom()
	for range 250 {
		process(t, c, r.frame(ref), 1)
	}
	for _, quiet := range []bool{false, true} {
		r.quiet = quiet
		var voice, out float64
		for n := range 100 {
			mic := r.frame(ref)
			own := make([]int16, frame)
			for i := range own {
				at := float64(n*frame+i) / 48000
				// Syllables of a harmonic voice, 5 Hz.
				envelope := 0.5 - 0.5*math.Cos(2*math.Pi*5*at)
				for h := 1.0; h <= 8; h++ {
					own[i] += int16(envelope * 4000 / h * math.Sin(2*math.Pi*160*h*at))
				}
				mic[i] += own[i]
			}
			process(t, c, mic, 1)
			if n >= 20 {
				voice += energy(own)
				out += energy(mic)
			}
		}
		change := 10 * math.Log10(out/voice)
		t.Logf("silent speakers %t: voice changed by %.1f dB", quiet, change)
		if change < -6 || change > 3 {
			t.Errorf("silent speakers %t: voice changed by %.1f dB", quiet, change)
		}
	}
}

func TestMutedAudioIsNotReplayed(t *testing.T) {
	c, _ := start(t)
	random := rand.New(rand.NewSource(3))
	// 53 frames end in the middle of a syllable.
	for n := range 53 {
		mic := make([]int16, frame)
		for i := range mic {
			mic[i] = int16(syllable(n*frame+i) * float64(random.Intn(20000)-10000))
		}
		if err := c.ObserveMuted(mic, true, 1); err != nil {
			t.Fatal(err)
		}
	}
	for n := range 8 {
		mic := make([]int16, frame)
		process(t, c, mic, 2)
		for i, sample := range mic {
			if sample > 10 || sample < -10 {
				t.Fatalf("frame %d sample %d after the mute carries %d", n, i, sample)
			}
		}
	}
}
