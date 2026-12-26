package vad

import (
	"math"
	"testing"
)

func TestLevelDBFS(t *testing.T) {
	for _, samples := range [][]int16{nil, {}, {0, 0}} {
		if got := LevelDBFS(samples); got != SilenceDBFS {
			t.Fatalf("LevelDBFS(%v) = %g, want %g", samples, got, SilenceDBFS)
		}
	}
	if got := LevelDBFS([]int16{32767, -32768}); got < -0.01 || got > 0 {
		t.Fatalf("full-scale level = %g", got)
	}
	want := float32(20 * math.Log10(600.0/32768.0))
	if got := LevelDBFS([]int16{600, -600}); math.Abs(float64(got-want)) > 0.001 {
		t.Fatalf("level = %g, want %g", got, want)
	}
}
