package client

import (
	"context"
	"fmt"
	"math"
	"reflect"
	"sync"
	"testing"
	"time"

	"uniclog.io/sonoryx/internal/audio"
)

func TestPlayoutClockFollowsDeviceTicks(t *testing.T) {
	start := time.Unix(100, 0)
	clock := newPlayoutClock(start, true)
	// The device decides the pace: a tick is one frame even if it came late.
	if got := clock.advance(start.Add(25 * time.Millisecond)); !got.Equal(start.Add(frameDuration)) {
		t.Fatalf("device tick = %v, want %v", got.Sub(start), frameDuration)
	}
	for _, tc := range []struct{ wall, want time.Duration }{
		{30 * time.Millisecond, 25 * time.Millisecond},
		{125 * time.Millisecond, 40 * time.Millisecond},
		{0, 0},
	} {
		if got := clock.at(start.Add(tc.wall)); !got.Equal(start.Add(tc.want)) {
			t.Fatalf("at(%v) = %v, want %v", tc.wall, got.Sub(start), tc.want)
		}
	}

	timer := newPlayoutClock(start, false)
	wall := start.Add(37 * time.Millisecond)
	if got := timer.advance(wall); !got.Equal(wall) {
		t.Fatalf("timer tick = %v, want wall time", got.Sub(start))
	}
	if got := timer.at(start.Add(time.Second)); !got.Equal(start.Add(time.Second)) {
		t.Fatalf("timer at = %v, want wall time", got.Sub(start))
	}
}

// fakePlayoutClock is an output device for the jitter loop: play reports
// frames consumed by a device, a new id meaning another device took over.
type fakePlayoutClock struct {
	mu     sync.Mutex
	frames int
	device uint64
	ready  chan struct{}
}

func newFakePlayoutClock() *fakePlayoutClock {
	return &fakePlayoutClock{device: 1, ready: make(chan struct{}, 1)}
}

func (c *fakePlayoutClock) play(device uint64, frames int) {
	c.mu.Lock()
	if device != c.device {
		c.device, c.frames = device, 0
	}
	c.frames += frames
	c.mu.Unlock()
	select {
	case c.ready <- struct{}{}:
	default:
	}
}

func (c *fakePlayoutClock) PlayoutReady() <-chan struct{} { return c.ready }

func (c *fakePlayoutClock) TakePlayoutTicks() (int, uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	frames := c.frames
	c.frames = 0
	return frames, c.device
}

// startJitterLoop runs JitterLoopWithClock and returns its output.
func startJitterLoop(t *testing.T, device audio.PlayoutClock) <-chan audio.MediaFrame {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	ordered := make(chan audio.MediaFrame, 16)
	done := make(chan error, 1)
	go func() {
		done <- JitterLoopWithClock(ctx, make(chan audio.MediaFrame), ordered, DefaultJitterDepth, device)
	}()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != context.Canceled {
			t.Errorf("JitterLoopWithClock() = %v, want context.Canceled", err)
		}
	})
	return ordered
}

func expectMarker(t *testing.T, ordered <-chan audio.MediaFrame, within time.Duration, what string) {
	t.Helper()
	select {
	case frame := <-ordered:
		if !frame.PlayoutTick {
			t.Fatalf("%s released %+v, want a PlayoutTick marker", what, frame)
		}
	case <-time.After(within):
		t.Fatalf("%s did not produce a marker", what)
	}
}

func expectQuiet(t *testing.T, ordered <-chan audio.MediaFrame, during time.Duration, what string) {
	t.Helper()
	select {
	case frame := <-ordered:
		t.Fatalf("%s released %+v, want nothing", what, frame)
	case <-time.After(during):
	}
}

func TestJitterLoopTicksOnDeviceAndFallsBackToTimer(t *testing.T) {
	device := newFakePlayoutClock()
	ordered := startJitterLoop(t, device)

	device.play(1, 1)
	expectMarker(t, ordered, playoutDeviceTimeout/2, "device frame")
	// A device frame holds off the fallback timer for playoutDeviceTimeout.
	expectQuiet(t, ordered, playoutDeviceTimeout/3, "the loop before the device timeout")
	expectMarker(t, ordered, time.Second, "silent device")
	// That fallback tick covered an interval the same device has not
	// reported yet: its frame for it is skipped, the one after it plays.
	device.play(1, 1)
	expectQuiet(t, ordered, playoutDeviceTimeout/3, "device frame owed to the fallback")
	device.play(1, 1)
	expectMarker(t, ordered, playoutDeviceTimeout/2, "device frame after the debt")
}

func TestJitterLoopNewDeviceOwesNoFallbackDebt(t *testing.T) {
	device := newFakePlayoutClock()
	ordered := startJitterLoop(t, device)

	device.play(1, 1)
	expectMarker(t, ordered, playoutDeviceTimeout/2, "device frame")
	expectMarker(t, ordered, time.Second, "silent device")
	// The fallback frames went to the old device; the new one plays at once.
	device.play(2, 1)
	expectMarker(t, ordered, playoutDeviceTimeout/2, "first frame of the new device")
}

func TestJitterLoopTicksForEveryFramePlayed(t *testing.T) {
	device := newFakePlayoutClock()
	ordered := startJitterLoop(t, device)

	// A device that read three frames at once gets three ticks; frames are
	// counted, so none is lost however many pile up.
	device.play(1, 3)
	for i := range 3 {
		expectMarker(t, ordered, playoutDeviceTimeout/2, fmt.Sprintf("frame %d of 3", i+1))
	}
	expectQuiet(t, ordered, playoutDeviceTimeout/3, "a batch of three frames")
	// A loop far behind catches up at most playoutCatchUpMax ticks.
	device.play(1, 20)
	for i := range playoutCatchUpMax {
		expectMarker(t, ordered, playoutDeviceTimeout/2, fmt.Sprintf("catch-up tick %d", i+1))
	}
	expectQuiet(t, ordered, playoutDeviceTimeout/3, "the capped catch-up")
}

func TestPlayoutClockSkipsFramesItDidNotTick(t *testing.T) {
	start := time.Unix(100, 0)
	clock := newPlayoutClock(start, true)
	clock.skip(15, start.Add(time.Second))
	if got := clock.advance(start.Add(time.Second)); !got.Equal(start.Add(16 * frameDuration)) {
		t.Fatalf("playout time after skip = %v, want %v", got.Sub(start), 16*frameDuration)
	}
}

func TestJitterLoopTimerKeepsPaceWithoutDevice(t *testing.T) {
	ordered := startJitterLoop(t, nil)
	// Deadlines are absolute: wake-up delays do not add up, so the timer
	// ticks at the 20 ms rate of the senders' frames.
	const window = 600 * time.Millisecond
	deadline := time.After(window)
	markers := 0
	for counting := true; counting; {
		select {
		case <-ordered:
			markers++
		case <-deadline:
			counting = false
		}
	}
	if want := int(window / frameDuration); markers < want-2 || markers > want+1 {
		t.Fatalf("timer ticked %d times in %v, want %d", markers, window, want)
	}
}

func TestDecodeLoopForwardsPlayoutTick(t *testing.T) {
	input := make(chan audio.MediaFrame, 2)
	input <- audio.MediaFrame{SenderID: 1, Sequence: 1}
	input <- audio.MediaFrame{PlayoutTick: true}
	close(input)
	output := make(chan audio.MediaPCMFrame, 2)
	calls := 0
	err := DecodeLoop(context.Background(), func() (audio.Decoder, error) {
		return decoderFunc(func([]byte) ([]int16, error) {
			calls++
			return []int16{7}, nil
		}), nil
	}, input, output)
	if err != nil {
		t.Fatal(err)
	}
	var got []audio.MediaPCMFrame
	for frame := range output {
		got = append(got, frame)
	}
	want := []audio.MediaPCMFrame{
		{SenderID: 1, Sequence: 1, Samples: []int16{7}},
		{PlayoutTick: true},
	}
	if !reflect.DeepEqual(got, want) || calls != 1 {
		t.Fatalf("decoded = %+v (decoder calls %d), want %+v and 1 call", got, calls, want)
	}
}

func TestMixLoopMixesOncePerPlayoutTick(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	state := NewState(9, "alice")
	decoded := make(chan audio.MediaPCMFrame)
	mixed := make(chan audio.PCMFrame, 4)
	go func() { _ = MixLoopWithState(ctx, decoded, mixed, time.Hour, state) }()

	send := func(frame audio.MediaPCMFrame) {
		t.Helper()
		select {
		case decoded <- frame:
		case <-time.After(time.Second):
			t.Fatal("mixer did not take a frame")
		}
	}
	receive := func(want []int16) {
		t.Helper()
		select {
		case frame := <-mixed:
			if !reflect.DeepEqual(frame.Samples, want) {
				t.Fatalf("mixed samples = %v, want %v", frame.Samples, want)
			}
		case <-time.After(time.Second):
			t.Fatal("marker did not produce a mixed frame")
		}
	}

	send(audio.MediaPCMFrame{SenderID: 1, Samples: []int16{100}})
	send(audio.MediaPCMFrame{SenderID: 2, Samples: []int16{20}})
	send(audio.MediaPCMFrame{PlayoutTick: true})
	receive([]int16{120})

	// Without a marker nothing is mixed, however long the frame waits.
	send(audio.MediaPCMFrame{SenderID: 1, Samples: []int16{5}})
	select {
	case frame := <-mixed:
		t.Fatalf("mixed %v before the tick", frame.Samples)
	case <-time.After(50 * time.Millisecond):
	}
	send(audio.MediaPCMFrame{PlayoutTick: true})
	receive([]int16{5})
}

func TestPCMMixerAppliesParticipantGainToTheSum(t *testing.T) {
	mixer := newPCMMixer()
	mixer.Push(audio.MediaPCMFrame{SenderID: 1, Samples: []int16{1000, -1000}, Gain: 2})
	mixer.Push(audio.MediaPCMFrame{SenderID: 2, Samples: []int16{500, 500}})
	frame, ok := mixer.Mix()
	if !ok || !reflect.DeepEqual(frame.Samples, []int16{2500, -1500}) {
		t.Fatalf("Mix() = %v %v, want [2500 -1500]", frame.Samples, ok)
	}
}

func TestPCMMixerLimitsLoudMixWithoutFlatteningIt(t *testing.T) {
	sine := func(frame int) []int16 {
		samples := make([]int16, 960)
		for i := range samples {
			samples[i] = int16(25000 * math.Sin(2*math.Pi*200*float64(frame*960+i)/48000))
		}
		return samples
	}
	mixer := newPCMMixer()
	for frame := 0; frame < 2; frame++ {
		mixer.Push(audio.MediaPCMFrame{SenderID: 1, Samples: sine(frame)})
		mixer.Push(audio.MediaPCMFrame{SenderID: 2, Samples: sine(frame)})
	}
	if _, ok := mixer.Mix(); !ok {
		t.Fatal("first Mix() returned no frame")
	}
	second, ok := mixer.Mix()
	if !ok {
		t.Fatal("second Mix() returned no frame")
	}
	// Once the peak is known the gain holds: the frame is the sum scaled by
	// one factor, not clipped at full scale.
	input := sine(1)
	gain := float64(mixLimitThreshold) / 50000
	for i, sample := range second.Samples {
		if math.Abs(float64(sample)) > mixLimitThreshold {
			t.Fatalf("sample %d = %d exceeds the limiter threshold", i, sample)
		}
		want := 2 * float64(input[i]) * gain
		if math.Abs(float64(sample)-want) > 2 {
			t.Fatalf("sample %d = %d, want %.0f (sum scaled by %.3f)", i, sample, want, gain)
		}
	}
}

func TestPCMMixerLimiterResetsWhenIdle(t *testing.T) {
	mixer := newPCMMixer()
	mixer.Push(audio.MediaPCMFrame{SenderID: 1, Samples: []int16{30000}})
	mixer.Push(audio.MediaPCMFrame{SenderID: 2, Samples: []int16{30000}})
	if frame, ok := mixer.Mix(); !ok || frame.Samples[0] != mixLimitThreshold {
		t.Fatalf("loud Mix() = %v %v, want [%d]", frame.Samples, ok, mixLimitThreshold)
	}
	if _, ok := mixer.Mix(); ok {
		t.Fatal("idle Mix() returned a frame")
	}
	mixer.Push(audio.MediaPCMFrame{SenderID: 1, Samples: []int16{1000}})
	if frame, ok := mixer.Mix(); !ok || frame.Samples[0] != 1000 {
		t.Fatalf("Mix() after idle = %v %v, want [1000] at full gain", frame.Samples, ok)
	}
}

func TestMixLoopFillsPausesAfterAudioWithSilence(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	state := NewState(9, "alice")
	decoded := make(chan audio.MediaPCMFrame)
	mixed := make(chan audio.PCMFrame, 8)
	go func() { _ = MixLoopWithState(ctx, decoded, mixed, time.Hour, state) }()

	send := func(frame audio.MediaPCMFrame) {
		t.Helper()
		select {
		case decoded <- frame:
		case <-time.After(time.Second):
			t.Fatal("mixer did not take a frame")
		}
	}
	receive := func(want []int16) {
		t.Helper()
		select {
		case frame := <-mixed:
			if !reflect.DeepEqual(frame.Samples, want) {
				t.Fatalf("mixed samples = %v, want %v", frame.Samples, want)
			}
		case <-time.After(time.Second):
			t.Fatal("tick did not produce a mixed frame")
		}
	}
	tick := func() { t.Helper(); send(audio.MediaPCMFrame{PlayoutTick: true}) }

	send(audio.MediaPCMFrame{SenderID: 1, Samples: []int16{100, 100}})
	tick()
	receive([]int16{100, 100})
	// A pause keeps its length in the output: every empty tick up to the
	// queue's 100 ms sends a silent frame.
	for range mixSilenceFill {
		tick()
		receive([]int16{0, 0})
	}
	// Then the output drains between talkspurts.
	tick()
	select {
	case frame := <-mixed:
		t.Fatalf("empty tick after the fill mixed %v", frame.Samples)
	case <-time.After(50 * time.Millisecond):
	}
	send(audio.MediaPCMFrame{SenderID: 1, Samples: []int16{7, 7}})
	tick()
	receive([]int16{7, 7})
	tick()
	receive([]int16{0, 0})
}
