package nativeaudio

import (
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"
	"uniclog.io/sonoryx/internal/audio"
	"uniclog.io/sonoryx/internal/audio/localvqe"

	"github.com/gen2brain/malgo"
)

type MalgoPlayer struct {
	context *malgo.AllocatedContext
	device  *malgo.Device
	buffer  *playbackBuffer

	mu       sync.Mutex
	closed   bool
	deafened bool

	bytesPerMS      int
	overflowBytes   int
	overflowLogged  time.Time
	overflowStarted time.Time

	// lastCallback is the UnixNano of the device's last data pull.
	lastCallback *atomic.Int64
	// ticks counts the codec frames this device consumed while it is the
	// current device of ticks; id identifies it there.
	ticks *playoutTicks
	id    uint64
}

// playbackOverflowLogInterval keeps a steady clock drift to one line per window.
const playbackOverflowLogInterval = 10 * time.Second

// The output queue holds at most playbackLimitFrames mixer frames (100 ms). An
// overflow cuts it back to playbackTargetFrames (40 ms, or the lead if that is
// longer) at once, so a stall followed by a burst costs one spliced jump.
// playbackFadeTenthMS (2.5 ms) is the length of the ramps on underrun and
// resume and the crossfade across that cut.
const (
	playbackLimitFrames  = 5
	playbackTargetFrames = 2
	playbackFadeTenthMS  = 25
)

func NewMalgoPlayer(config audio.CodecConfig, deviceID string) (*MalgoPlayer, error) {
	ticks := newPlayoutTicks()
	ticks.handOver(1)
	return newMalgoPlayer(config, deviceID, ticks, 1)
}

// newMalgoPlayer opens a player that counts its device's frames in ticks,
// which a SwitchablePlayer keeps across device changes. The frames count only
// while id is the current device of ticks (playoutTicks.handOver).
func newMalgoPlayer(config audio.CodecConfig, deviceID string, ticks *playoutTicks, id uint64) (*MalgoPlayer, error) {
	frameBytes := config.SamplesPerFrame * config.Channels * 2
	buffer := &playbackBuffer{
		limit:   frameBytes * playbackLimitFrames,
		target:  frameBytes * playbackTargetFrames,
		fade:    config.SampleRate * playbackFadeTenthMS / 10000 * config.Channels * 2,
		frame:   frameBytes,
		sample:  config.Channels * 2,
		starved: true,
	}
	lastCallback := &atomic.Int64{}
	callbacks := malgo.DeviceCallbacks{Data: playbackCallback(buffer, lastCallback, ticks, id)}
	context, device, _, err := openMalgoStream(malgo.Playback, config, deviceID, callbacks)
	if err != nil {
		return nil, err
	}
	return &MalgoPlayer{context: context, device: device, buffer: buffer, bytesPerMS: config.SampleRate * config.Channels * 2 / 1000, lastCallback: lastCallback, ticks: ticks, id: id}, nil
}

// playbackCallback fills the device output and counts the codec frames the
// device consumed as device id.
func playbackCallback(buffer *playbackBuffer, lastCallback *atomic.Int64, ticks *playoutTicks, id uint64) func(output, _ []byte, _ uint32) {
	trace := audio.PlayoutLogEnabled()
	return func(output, _ []byte, _ uint32) {
		consumed, missing := buffer.readWithUnderrun(output, trace)
		if localvqe.Compiled && ticks != nil {
			ticks.recordOutput(id, output)
		}
		now := time.Now()
		lastCallback.Store(now.UnixNano())
		ticks.add(id, consumed)
		if missing > 0 {
			audio.RecordOutputUnderrun(now, id, len(output), missing)
		}
	}
}

// PlayoutReady implements audio.PlayoutClock.
func (p *MalgoPlayer) PlayoutReady() <-chan struct{} {
	return p.ticks.ready
}

// TakePlayoutTicks implements audio.PlayoutClock.
func (p *MalgoPlayer) TakePlayoutTicks() (int, uint64) {
	return p.ticks.take()
}

func (p *MalgoPlayer) PlaybackStats() (time.Duration, time.Duration) {
	var buffered time.Duration
	if p.bytesPerMS > 0 {
		buffered = time.Duration(p.buffer.len()/p.bytesPerMS) * time.Millisecond
	}
	sinceCallback := time.Duration(-1)
	if last := p.lastCallback.Load(); last != 0 {
		sinceCallback = time.Since(time.Unix(0, last))
	}
	return buffered, sinceCallback
}

func (p *MalgoPlayer) Write(samples []int16) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return io.ErrClosedPipe
	}
	if !p.deafened {
		if dropped := p.buffer.push(audio.PCMBytes(samples)); dropped > 0 && audio.SoundLogEnabled() {
			p.recordOverflow(dropped)
		}
	}
	return nil
}

// recordOverflow logs audio the device did not take in time. Voice and app
// sounds are cut here when the output consumes slower than the 20 ms mixer.
func (p *MalgoPlayer) recordOverflow(dropped int) {
	now := time.Now()
	if p.overflowBytes == 0 {
		p.overflowStarted = now
	}
	p.overflowBytes += dropped
	if now.Sub(p.overflowLogged) < playbackOverflowLogInterval {
		return
	}
	droppedMS := 0
	if p.bytesPerMS > 0 {
		droppedMS = p.overflowBytes / p.bytesPerMS
	}
	audio.SoundLogf("playback buffer overflow: dropped_ms=%d window=%s", droppedMS, now.Sub(p.overflowStarted).Round(time.Millisecond))
	p.overflowBytes = 0
	p.overflowLogged = now
}

func (p *MalgoPlayer) SetDeafened(value bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return io.ErrClosedPipe
	}
	p.deafened = value
	if value {
		p.buffer.clear()
	}
	return nil
}

func (p *MalgoPlayer) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil
	}
	p.closed = true
	p.buffer.clear()
	var stopErr, contextErr error
	if p.device != nil {
		if err := p.device.Stop(); err != nil {
			stopErr = fmt.Errorf("stop playback device: %w", err)
		}
		p.device.Uninit()
	}
	if p.context != nil {
		if err := p.context.Uninit(); err != nil {
			contextErr = fmt.Errorf("uninitialize playback context: %w", err)
		}
		p.context.Free()
	}
	return errors.Join(stopErr, contextErr)
}

var _ audio.DeafenPlayer = (*MalgoPlayer)(nil)
