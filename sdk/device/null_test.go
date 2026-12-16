package device

import (
	"errors"
	"testing"
	"time"
)

func TestNullAudioPacesAndUnblocks(t *testing.T) {
	format := DefaultFormat()
	if format.SampleRate != 48000 || format.Channels != 1 || format.SamplesPerFrame != 960 {
		t.Fatalf("format = %+v", format)
	}
	recorder, err := NullAudio{}.OpenRecorder(format)
	if err != nil {
		t.Fatal(err)
	}
	samples := make([]int16, format.SamplesPerFrame)
	samples[0] = 5
	start := time.Now()
	for range 3 {
		if n, err := recorder.Read(samples); err != nil || n != len(samples) {
			t.Fatalf("read = %d, %v", n, err)
		}
	}
	if elapsed := time.Since(start); elapsed < 50*time.Millisecond {
		t.Fatalf("three 20 ms frames took %s", elapsed)
	}
	if samples[0] != 0 {
		t.Fatal("recorder returned non-silent samples")
	}
	done := make(chan error, 1)
	go func() {
		recorder.(*nullRecorder).next = time.Now().Add(time.Hour)
		_, err := recorder.Read(samples)
		done <- err
	}()
	time.Sleep(10 * time.Millisecond)
	_ = recorder.Close()
	select {
	case err := <-done:
		if !errors.Is(err, errAudioClosed) {
			t.Fatalf("read after close = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Close did not unblock Read")
	}
}
