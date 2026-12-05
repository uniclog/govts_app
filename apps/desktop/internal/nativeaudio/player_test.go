package nativeaudio

import (
	"bytes"
	"encoding/binary"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
)

func TestPlaybackBufferBoundedAndClear(t *testing.T) {
	b := &playbackBuffer{limit: 4}
	b.push([]byte{1, 2, 3, 4})
	b.push([]byte{5, 6})
	out := make([]byte, 6)
	n, err := b.Read(out)
	if err != nil || n != 6 || !bytes.Equal(out, []byte{3, 4, 5, 6, 0, 0}) {
		t.Fatalf("read=%v %d %v", out, n, err)
	}
	b.push([]byte{1, 2, 3, 4, 5, 6})
	b.clear()
	b.Read(out)
	if !bytes.Equal(out, make([]byte, 6)) {
		t.Fatal("clear left old playback")
	}
}

func TestPlaybackBufferConcurrentReadWriteClear(t *testing.T) {
	b := &playbackBuffer{limit: 1920}
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 1000; j++ {
				switch i {
				case 0:
					b.push(make([]byte, 960))
				case 1:
					b.Read(make([]byte, 512))
				case 2:
					b.clear()
				}
			}
		}(i)
	}
	wg.Wait()
}

func pcm(samples ...int16) []byte {
	out := make([]byte, 2*len(samples))
	for i, sample := range samples {
		binary.LittleEndian.PutUint16(out[2*i:], uint16(sample))
	}
	return out
}

func samplesOf(data []byte) []int16 {
	out := make([]int16, len(data)/2)
	for i := range out {
		out[i] = int16(binary.LittleEndian.Uint16(data[2*i:]))
	}
	return out
}

func TestPlaybackBufferCountsDeviceTicks(t *testing.T) {
	b := &playbackBuffer{limit: 40, frame: 4}
	if ticks := b.read(make([]byte, 6)); ticks != 1 {
		t.Fatalf("first read ticks = %d, want 1", ticks)
	}
	// Silence counts too: the device clock runs whether or not audio is queued.
	if ticks := b.read(make([]byte, 2)); ticks != 1 {
		t.Fatalf("second read ticks = %d, want 1", ticks)
	}
	if ticks := b.read(make([]byte, 3)); ticks != 0 {
		t.Fatalf("partial read ticks = %d, want 0", ticks)
	}
}

func TestPlaybackBufferRebuildsLeadAfterRunningDry(t *testing.T) {
	b := &playbackBuffer{limit: 40, frame: 4, fade: 2, starved: true}
	// The device reads 8 bytes per period, so the lead is two 4-byte frames.
	b.read(make([]byte, 8))
	b.push(pcm(1000, 1000))
	out := make([]byte, 8)
	b.read(out)
	if got, want := samplesOf(out), []int16{0, 0, 500, 1000}; !slices.Equal(got, want) {
		t.Fatalf("resumed playback = %v, want %v", got, want)
	}
}

func TestPlaybackBufferFadesOutWhenRunningDry(t *testing.T) {
	b := &playbackBuffer{limit: 40, fade: 4}
	b.push(pcm(1000, 1000, 1000, 1000))
	out := make([]byte, 12)
	b.read(out)
	if got, want := samplesOf(out), []int16{1000, 1000, 666, 333, 0, 0}; !slices.Equal(got, want) {
		t.Fatalf("drained playback = %v, want %v", got, want)
	}
	if !b.starved {
		t.Fatal("running dry did not mark the buffer starved")
	}
}

func TestPlaybackBufferOverflowSplicesDownToTarget(t *testing.T) {
	b := &playbackBuffer{limit: 16, target: 8, fade: 4}
	b.push(pcm(100, 100, 100, 100, 100, 100))
	if dropped := b.push(pcm(200, 200, 200)); dropped != 10 {
		t.Fatalf("dropped = %d bytes, want 10", dropped)
	}
	out := make([]byte, 8)
	b.read(out)
	if got, want := samplesOf(out), []int16{100, 166, 200, 200}; !slices.Equal(got, want) {
		t.Fatalf("spliced playback = %v, want %v", got, want)
	}
}

func TestPlaybackBufferDecaysWhenAudioEndsOnReadBoundary(t *testing.T) {
	b := &playbackBuffer{limit: 40, fade: 4}
	b.push(pcm(1000, 1000))
	b.read(make([]byte, 4))
	// The audio ended exactly where the last read did; the next read finds
	// nothing and continues from the last sample down to silence.
	out := make([]byte, 6)
	b.read(out)
	if got, want := samplesOf(out), []int16{666, 333, 0}; !slices.Equal(got, want) {
		t.Fatalf("playback after the boundary = %v, want %v", got, want)
	}
	if !b.starved {
		t.Fatal("running dry on a boundary did not mark the buffer starved")
	}
}

func TestPlaybackBufferSmoothsSilentFrame(t *testing.T) {
	b := &playbackBuffer{limit: 40, fade: 4}
	b.push(pcm(1000, 1000))
	silence := pcm(0, 0, 0)
	b.push(silence)
	b.push(pcm(1000, 1000, 1000))
	out := make([]byte, 16)
	b.read(out)
	if got, want := samplesOf(out), []int16{1000, 1000, 666, 333, 0, 333, 666, 1000}; !slices.Equal(got, want) {
		t.Fatalf("playback across the silent frame = %v, want %v", got, want)
	}
	if !slices.Equal(samplesOf(silence), []int16{0, 0, 0}) {
		t.Fatal("push changed the caller's frame")
	}
}

func TestPlayoutTicksCountOnlyTheCurrentDevice(t *testing.T) {
	ticks := newPlayoutTicks()
	ticks.handOver(1)
	device := func(id uint64) func(output, _ []byte, _ uint32) {
		return playbackCallback(&playbackBuffer{limit: 40, frame: 4}, &atomic.Int64{}, ticks, id)
	}
	old, next := device(1), device(2)
	take := func(wantFrames int, wantDevice uint64) {
		t.Helper()
		if frames, id := ticks.take(); frames != wantFrames || id != wantDevice {
			t.Fatalf("take() = %d frames of device %d, want %d of device %d", frames, id, wantFrames, wantDevice)
		}
	}

	// A device opened for a switch counts nothing until it is handed over.
	next(make([]byte, 8), nil, 0)
	take(0, 1)
	old(make([]byte, 8), nil, 0)
	take(2, 1)
	// The hand-over drops what the old device counted, and its callback,
	// still running until it is closed, counts nothing any more.
	old(make([]byte, 8), nil, 0)
	ticks.handOver(2)
	old(make([]byte, 8), nil, 0)
	take(0, 2)
	next(make([]byte, 8), nil, 0)
	take(2, 2)
}

func TestPlayoutTicksNeverDropFrames(t *testing.T) {
	ticks := newPlayoutTicks()
	ticks.handOver(1)
	for range 100 {
		ticks.add(1, 1)
	}
	if len(ticks.ready) != 1 {
		t.Fatalf("ready holds %d signals, want 1", len(ticks.ready))
	}
	if frames, _ := ticks.take(); frames != 100 {
		t.Fatalf("take() = %d frames, want all 100", frames)
	}
}
