package sonoryx

import (
	"encoding/binary"
	"errors"
	"fmt"
	"sync"

	"uniclog.io/sonoryx/sdk"
)

// The PCM format of every voice session: signed 16-bit little-endian, mono.
const (
	SampleRate   = 48000
	Channels     = 1
	FrameSamples = 960 // 20 ms
	FrameBytes   = FrameSamples * 2
)

// AudioDevice is the microphone and speaker, implemented by the app (on
// Android with Oboe or AAudio, on iOS with AVAudioEngine). The SDK starts
// both streams when a voice session begins and stops them when it ends.
//
// ReadFrame and WriteFrame are called from Go threads at the frame rate
// (50 times a second each); they must not wait on the UI thread.
type AudioDevice interface {
	StartCapture() error
	// ReadFrame blocks until the next captured frame is ready and returns
	// it: FrameBytes of PCM. StopCapture must make a pending ReadFrame
	// return an error.
	ReadFrame() ([]byte, error)
	StopCapture() error

	StartPlayback() error
	// WriteFrame queues FrameBytes of PCM, blocking while the output buffer
	// is full.
	WriteFrame(pcm []byte) error
	// SetDeafened is called when the user deafens: drop buffered output so
	// the sound stops at once.
	SetDeafened(deafened bool) error
	StopPlayback() error
}

// deviceAdapter turns an AudioDevice into the SDK's PCM interfaces.
type deviceAdapter struct {
	device AudioDevice

	mu       sync.Mutex
	recorder *recorder
}

func checkFormat(format sdk.AudioFormat) error {
	if format.SampleRate != SampleRate || format.Channels != Channels || format.SamplesPerFrame != FrameSamples {
		return fmt.Errorf("unsupported audio format %+v", format)
	}
	return nil
}

func (a *deviceAdapter) OpenRecorder(format sdk.AudioFormat) (sdk.Recorder, error) {
	if err := checkFormat(format); err != nil {
		return nil, err
	}
	if err := a.device.StartCapture(); err != nil {
		return nil, err
	}
	r := &recorder{device: a.device, available: true}
	a.mu.Lock()
	a.recorder = r
	a.mu.Unlock()
	return r, nil
}

func (a *deviceAdapter) OpenPlayer(format sdk.AudioFormat) (sdk.Player, error) {
	if err := checkFormat(format); err != nil {
		return nil, err
	}
	if err := a.device.StartPlayback(); err != nil {
		return nil, err
	}
	return &player{device: a.device, buffer: make([]byte, 0, FrameBytes)}, nil
}

// setCaptureAvailable reports a lost or restored microphone to the session.
func (a *deviceAdapter) setCaptureAvailable(available bool) {
	a.mu.Lock()
	r := a.recorder
	a.mu.Unlock()
	if r != nil {
		r.setAvailable(available)
	}
}

type recorder struct {
	device  AudioDevice
	pending []int16 // samples of the last frame not yet read

	mu        sync.Mutex
	available bool
	handler   func(bool)
	closed    bool
}

func (r *recorder) Read(samples []int16) (int, error) {
	n := 0
	for n < len(samples) {
		if len(r.pending) == 0 {
			frame, err := r.device.ReadFrame()
			if err != nil {
				return n, err
			}
			if len(frame) == 0 || len(frame)%2 != 0 {
				return n, errors.New("ReadFrame returned no whole samples")
			}
			r.pending = decodePCM(frame, r.pending[:0])
		}
		copied := copy(samples[n:], r.pending)
		r.pending = r.pending[copied:]
		n += copied
	}
	return n, nil
}

func (r *recorder) Close() error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil
	}
	r.closed = true
	r.mu.Unlock()
	return r.device.StopCapture()
}

func (r *recorder) Available() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.available
}

func (r *recorder) SetAvailabilityHandler(handler func(bool)) {
	r.mu.Lock()
	r.handler = handler
	r.mu.Unlock()
}

func (r *recorder) setAvailable(available bool) {
	r.mu.Lock()
	if r.available == available || r.closed {
		r.mu.Unlock()
		return
	}
	r.available = available
	handler := r.handler
	r.mu.Unlock()
	if handler != nil {
		handler(available)
	}
}

type player struct {
	device AudioDevice
	buffer []byte
}

func (p *player) Write(samples []int16) error {
	p.buffer = encodePCM(samples, p.buffer[:0])
	return p.device.WriteFrame(p.buffer)
}

func (p *player) SetDeafened(deafened bool) error { return p.device.SetDeafened(deafened) }

func (p *player) Close() error { return p.device.StopPlayback() }

func decodePCM(data []byte, out []int16) []int16 {
	for i := 0; i+1 < len(data); i += 2 {
		out = append(out, int16(binary.LittleEndian.Uint16(data[i:])))
	}
	return out
}

func encodePCM(samples []int16, out []byte) []byte {
	for _, sample := range samples {
		out = binary.LittleEndian.AppendUint16(out, uint16(sample))
	}
	return out
}
