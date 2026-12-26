package aec3

import (
	"errors"
	"slices"
	"testing"
	"time"
)

type testFilter struct {
	captures int
	failAt   int
	closed   bool
}

func (*testFilter) render(*[block]int16) error { return nil }
func (f *testFilter) close()                   { f.closed = true }

func (f *testFilter) capture(samples *[block]int16) error {
	f.captures++
	clear(samples[:])
	if f.captures == f.failAt {
		return errors.New("capture failed")
	}
	return nil
}

func TestRetryPreservesEntireFrame(t *testing.T) {
	first := &testFilter{failAt: 2}
	c := &Canceller{reference: &Reference{}, create: func() (echoFilter, error) {
		if !first.closed {
			return first, nil
		}
		return &testFilter{}, nil
	}}
	defer c.Close()
	mic := make([]int16, 2*block)
	for i := range mic {
		mic[i] = int16(i + 1)
	}
	original := slices.Clone(mic)
	if err := c.Process(mic, true, 1, 1); err == nil || !first.closed || !slices.Equal(mic, original) {
		t.Fatal("failed frame must pass through intact and release the filter")
	}
	if err := c.Process(mic, true, 1, 1); err != nil || !slices.Equal(mic, make([]int16, len(mic))) {
		t.Fatal("the next frame must use a fresh filter")
	}
}

func TestRepeatedFailuresAndDisableWhileMuted(t *testing.T) {
	attempts := 0
	c := &Canceller{reference: &Reference{}, create: func() (echoFilter, error) {
		attempts++
		if attempts <= 2 {
			return nil, errors.New("create failed")
		}
		return &testFilter{}, nil
	}}
	defer c.Close()
	mic := make([]int16, block)
	for range 2 {
		if err := c.Process(mic, true, 1, 1); err == nil {
			t.Fatal("expected creation failure")
		}
	}
	if err := c.Process(mic, true, 1, 1); err != nil || attempts != 2 {
		t.Fatal("repeated failures must delay the next attempt")
	}
	c.retryAfter = time.Now().Add(-time.Second)
	if err := c.Process(mic, true, 1, 1); err != nil || attempts != 3 {
		t.Fatal("the retry must run after the delay")
	}
	mic[0] = 123
	if err := c.ObserveMuted(mic, true, 1); err != nil || mic[0] != 123 {
		t.Fatal("muted samples must stay intact")
	}
	if err := c.ObserveMuted(mic, false, 1); err != nil || c.filter != nil || c.reference.enabled {
		t.Fatal("disabling echo while muted must stop the filter and playback reference")
	}
}
