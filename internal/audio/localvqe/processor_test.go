//go:build (production || localvqe) && windows && amd64 && cgo

package localvqe

import (
	"crypto/sha256"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func readyProcessor(t *testing.T) *Processor {
	t.Helper()
	if !Supported() {
		t.Skip("LocalVQE needs AVX2")
	}
	if !Available() {
		loadTestDLL(t)
	}
	p := NewProcessor()
	t.Cleanup(p.Close)
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		loading, err := p.Process(make([]int16, frame), true, 1, 1)
		if err != nil {
			t.Fatal(err)
		}
		if !loading {
			return p
		}
	}
	t.Fatal("the model did not load")
	return nil
}

func loadTestDLL(t *testing.T) {
	t.Helper()
	path, err := filepath.Abs("../../../bin/localvqe/LocalVQE.dll")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(data)
	if err := Load(path, digest[:]); err != nil {
		t.Fatal(err)
	}
}

func TestNoiseIsRemoved(t *testing.T) {
	p := readyProcessor(t)
	random := rand.New(rand.NewSource(3))
	var in, out float64
	var spent time.Duration
	const frames = 150
	for n := range frames {
		mic := make([]int16, frame)
		for i := range mic {
			mic[i] = int16(random.NormFloat64() * 1000)
		}
		if n >= 100 {
			in += energy(mic)
		}
		began := time.Now()
		if _, err := p.Process(mic, true, 1, 1); err != nil {
			t.Fatal(err)
		}
		spent += time.Since(began)
		if n >= 100 {
			out += energy(mic)
		}
	}
	reduction := 10 * math.Log10((in+1)/(out+1))
	t.Logf("noise reduction %.1f dB, %v per 20 ms", reduction, spent/frames)
	if reduction < 20 {
		t.Fatalf("noise reduction = %.1f dB", reduction)
	}
}

func energy(samples []int16) (sum float64) {
	for _, sample := range samples {
		sum += float64(sample) * float64(sample)
	}
	return sum
}

func TestUpsamplerMatchesZeroInsertion(t *testing.T) {
	random := rand.New(rand.NewSource(5))
	var filter lowPass
	var fast upsampler
	for n := range 1000 {
		sample := int16(random.Intn(65536) - 32768)
		var got [ratio]int16
		fast.push(sample, got[:])
		for phase := range ratio {
			value := 0.0
			if phase == 0 {
				value = float64(sample) * ratio
			}
			filter.push(value)
			// Summing in another order may round a tie differently.
			if d := int(got[phase]) - int(filter.sample()); d < -1 || d > 1 {
				t.Fatalf("sample %d phase %d differs by %d", n, phase, d)
			}
		}
	}
}
