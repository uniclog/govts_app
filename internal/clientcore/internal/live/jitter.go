package client

import (
	"context"
	"math"
	"time"

	"uniclog.io/sonoryx/internal/audio"
	"uniclog.io/sonoryx/internal/protocol"
	"uniclog.io/sonoryx/internal/voiceflow"
)

const DefaultJitterDepth = 3

// maxConcealedFrames bounds how many lost frames in one gap are replaced with
// Missing placeholders. Longer gaps end playout until the next real frame
// instead of synthesizing speech indefinitely.
const maxConcealedFrames = 3

const (
	DefaultStreamIdleTimeout = 30 * time.Second
	streamCleanupInterval    = 5 * time.Second
)

type jitterBufferStats struct {
	Lost       uint64
	Concealed  uint64
	Duplicates uint64
	TooOld     uint64
}

type jitterBuffer struct {
	depth       int
	initialized bool
	started     bool
	waitTicks   int
	next        uint32
	pending     map[uint32]audio.MediaFrame
	stats       jitterBufferStats
	// onGap, when set, observes the length of every confirmed gap.
	onGap func(length uint32)
}

func newJitterBuffer(depth int) *jitterBuffer {
	if depth < 1 {
		depth = 1
	}
	return &jitterBuffer{
		depth:   depth,
		pending: make(map[uint32]audio.MediaFrame),
	}
}

// Insert every copy before deciding whether a gap requires PLC.
func (b *jitterBuffer) PushBatch(frames []audio.MediaFrame) []audio.MediaFrame {
	for _, frame := range frames {
		if !b.initialized {
			b.initialized = true
			b.next = frame.Sequence
		} else if b.started && sequenceBefore(frame.Sequence, b.next) {
			b.stats.TooOld++
			continue
		}
		if _, exists := b.pending[frame.Sequence]; exists {
			b.stats.Duplicates++
			continue
		}
		// Wire input cannot create an unbounded pending map.
		if frame.Voice.Generation != 0 && len(b.pending) >= 128 {
			continue
		}
		b.pending[frame.Sequence] = frame
		if !b.started && sequenceBefore(frame.Sequence, b.next) {
			b.next = frame.Sequence
		}
	}
	if !b.started {
		if len(b.pending) < b.depth {
			return nil
		}
		b.started = true
	}
	ready := b.release(false)
	if len(ready) > 0 {
		b.waitTicks = 0
	}
	return ready
}

func (b *jitterBuffer) Tick() []audio.MediaFrame {
	if len(b.pending) == 0 {
		b.waitTicks = 0
		return nil
	}

	b.waitTicks++
	if b.waitTicks < b.depth {
		return nil
	}

	b.waitTicks = 0
	b.started = true
	return b.release(true)
}

func (b *jitterBuffer) Flush() []audio.MediaFrame {
	if !b.initialized {
		return nil
	}
	b.started = true
	return b.release(true)
}

func (b *jitterBuffer) release(flush bool) []audio.MediaFrame {
	var ready []audio.MediaFrame
	for len(b.pending) > 0 {
		if frame, ok := b.pending[b.next]; ok {
			ready = append(ready, frame)
			delete(b.pending, b.next)
			b.next++
			continue
		}

		if !flush && len(b.pending) < b.depth {
			break
		}

		sequence, distance := b.nearestPending()
		b.stats.Lost += uint64(distance)
		if b.onGap != nil {
			b.onGap(distance)
		}
		ready = b.appendMissing(ready, b.pending[sequence], distance)
		b.next = sequence
	}
	return ready
}

// appendMissing emits placeholders for the first frames of a confirmed gap so
// the decoder can conceal them and the stream keeps one frame per interval.
func (b *jitterBuffer) appendMissing(
	ready []audio.MediaFrame,
	following audio.MediaFrame,
	distance uint32,
) []audio.MediaFrame {
	count := min(distance, maxConcealedFrames)
	for i := uint32(0); i < count; i++ {
		ready = append(ready, audio.MediaFrame{
			Voice:    following.Voice,
			SenderID: following.SenderID,
			Sequence: b.next + i,
			Duration: following.Duration,
			Missing:  true,
		})
	}
	b.stats.Concealed += uint64(count)
	return ready
}

func (b *jitterBuffer) nearestPending() (uint32, uint32) {
	nearest := uint32(0)
	distance := uint32(math.MaxUint32)
	for sequence := range b.pending {
		candidateDistance := sequence - b.next
		if candidateDistance < distance {
			nearest = sequence
			distance = candidateDistance
		}
	}
	return nearest, distance
}

func sequenceBefore(left uint32, right uint32) bool {
	// Converting the unsigned distance to int32 also keeps comparison valid
	// when uint32 wraps from MaxUint32 back to zero.
	return int32(left-right) < 0
}

type streamJitterBuffers struct {
	pruned     voiceMediaStamp
	depth      int
	bySender   map[uint64]jitterStream
	onGap      func(length uint32)
	onMetric   func(sequence, restored, late uint32)
	onLate     func(VoiceLateEvent)
	onProtocol func()
}

type jitterStream struct {
	clock    *deadlineJitter
	identity audio.VoiceIdentity
	history  *voiceflow.Window
	buffer   *jitterBuffer
	lastSeen time.Time
}

func newStreamJitterBuffers(depth int) *streamJitterBuffers {
	return &streamJitterBuffers{
		depth:    depth,
		bySender: make(map[uint64]jitterStream),
	}
}

func (b *streamJitterBuffers) PushAt(
	frame audio.MediaFrame,
	now time.Time,
) []audio.MediaFrame {
	frames := frame.Batch
	if len(frames) == 0 {
		frames = []audio.MediaFrame{frame}
	}
	frame = frames[0]
	stream, ok := b.bySender[frame.SenderID]
	if !ok || stream.identity != frame.Voice {
		stream.identity = frame.Voice
		stream.history = &voiceflow.Window{}
		stream.buffer = newJitterBuffer(b.depth)
		stream.buffer.onGap = b.onGap
		if frame.Voice.Generation != 0 {
			stream.clock = newDeadlineJitter()
			stream.clock.onGap = b.onGap
			stream.clock.onMetric = b.onMetric
			stream.clock.onLate = b.onLate
		}
	}
	if frame.Voice.Generation != 0 {
		wire := make([]protocol.VoiceBundleFrame, 0, len(frames))
		for _, f := range frames {
			wire = append(wire, protocol.VoiceBundleFrame{Sequence: f.Sequence, Payload: f.Data})
		}
		lateBefore := stream.history.Late
		added, err := stream.history.Accept(wire, now)
		if err != nil {
			if b.onProtocol != nil {
				b.onProtocol()
			}
			return nil
		}
		originals := frames
		if late := uint32(stream.history.Late - lateBefore); late > 0 {
			if b.onMetric != nil {
				b.onMetric(frame.DatagramSequence, 0, late)
			}
			if b.onLate != nil {
				b.onLate(VoiceLateEvent{SenderSessionID: frame.SenderID, Reason: VoiceLateHistoryWindow, Frames: late})
			}
		}
		frames = nil
		for _, f := range added {
			copy := frame
			for _, original := range originals {
				if original.Sequence == f.Sequence {
					copy = original
					break
				}
			}
			copy.Sequence = f.Sequence
			copy.Data = f.Payload
			frames = append(frames, copy)
		}
	}
	stream.lastSeen = now
	b.bySender[frame.SenderID] = stream
	if stream.clock != nil {
		stream.clock.Push(frames, now)
		return nil
	}
	return stream.buffer.PushBatch(frames)
}

func (b *streamJitterBuffers) Flush() []audio.MediaFrame {
	var ready []audio.MediaFrame
	for _, stream := range b.bySender {
		if stream.clock != nil {
			continue
		}
		ready = append(ready, stream.buffer.Flush()...)
	}
	return ready
}

// TickAt reports per-source software tick timing when observe is set.
func (b *streamJitterBuffers) TickAt(now time.Time, timing VoicePlayoutTiming, observe func(VoicePlayoutTiming)) []audio.MediaFrame {
	var ready []audio.MediaFrame
	for sender, stream := range b.bySender {
		if stream.clock != nil {
			if observe != nil && stream.clock.initialized {
				timing.SenderSessionID = sender
				ready = append(ready, stream.clock.tickWithTiming(now, timing, observe)...)
			} else {
				ready = append(ready, stream.clock.Tick(now)...)
			}
			continue
		}
		ready = append(ready, stream.buffer.Tick()...)
	}
	return ready
}

func (b *streamJitterBuffers) RemoveInactive(now time.Time, timeout time.Duration) int {
	removed := 0
	for senderID, stream := range b.bySender {
		if now.Sub(stream.lastSeen) < timeout {
			continue
		}
		delete(b.bySender, senderID)
		removed++
	}
	return removed
}

func (b *streamJitterBuffers) Prune(state *State) {
	if state == nil {
		return
	}
	stamp := state.mediaStamp()
	if stamp == b.pruned {
		return
	}
	b.pruned = stamp
	for id, stream := range b.bySender {
		if !state.VoiceMediaAllowed(id, stream.identity) {
			delete(b.bySender, id)
		}
	}
}

// playoutDeviceTimeout is how long the jitter loop waits for a device tick
// before it ticks on its own timer: the device was switched, unplugged or
// stalled. Ticks from the device take over again as soon as they return.
const playoutDeviceTimeout = 3 * frameDuration

// playoutFallbackDebtMax bounds how many fallback ticks later device frames
// repay. A fallback tick released a frame for an interval the device has not
// reported yet: the loop was busy while the device counted frames, or the
// device period is longer than the watchdog. The device frame for that
// interval is skipped so the interval is not played twice. The debt is owed
// only by the device that was current when it arose: a newly opened device
// starts with an empty queue and none of the fallback frames, so its frames
// all play.
const playoutFallbackDebtMax = 2

// playoutCatchUpMax bounds how many ticks one batch of device frames runs. A
// loop that fell further behind (a stall, a busy machine) moves the playout
// clock over the rest without releasing frames for it: the output queue holds
// at most 100 ms, so more frames would only be cut by its overflow.
const playoutCatchUpMax = 5

// playoutClock maps wall time to playout time. Driven by the device, playout
// time advances one frame per device tick, so jitter deadlines are kept on
// the sound card's clock: a device a little faster or slower than the system
// clock no longer leaves a tick without a frame or skips one. Arrival times
// between ticks are placed by the wall time since the last tick, bounded by
// one frame so playout time stays monotonic. Without a device playout time
// is wall time, as it always was.
type playoutClock struct {
	device bool
	base   time.Time
	wall   time.Time
}

func newPlayoutClock(now time.Time, device bool) *playoutClock {
	return &playoutClock{device: device, base: now, wall: now}
}

// advance records a tick at wall time and returns its playout time.
func (c *playoutClock) advance(wall time.Time) time.Time {
	if c.device {
		c.base = c.base.Add(frameDuration)
	} else {
		c.base = wall
	}
	c.wall = wall
	return c.base
}

// skip moves playout time over frames the device played that the loop did
// not tick for.
func (c *playoutClock) skip(frames int, wall time.Time) {
	if c.device {
		c.base = c.base.Add(time.Duration(frames) * frameDuration)
		c.wall = wall
	}
}

func (c *playoutClock) at(wall time.Time) time.Time {
	if !c.device {
		return wall
	}
	elapsed := min(frameDuration, max(-frameDuration, wall.Sub(c.wall)))
	return c.base.Add(elapsed)
}

// JitterLoopWithClock releases each stream's due frame once per playout tick
// and then sends a PlayoutTick marker, so the mixer mixes exactly once per
// tick and always after every frame of it. device paces the ticks by the
// output device, one per frame it played; nil or a silent device falls back
// to a 20 ms timer. The timer keeps absolute deadlines, so the delay of each
// wake-up does not add up and the ticks keep pace with the 20 ms frames the
// senders produce.
func JitterLoopWithClock(
	ctx context.Context,
	mediaCh <-chan audio.MediaFrame,
	orderedCh chan<- audio.MediaFrame,
	depth int,
	device audio.PlayoutClock,
	states ...*State,
) error {
	defer close(orderedCh)
	buffers := newStreamJitterBuffers(depth)
	var state *State
	var observeTiming func(VoicePlayoutTiming)
	var changes <-chan struct{}
	if len(states) > 0 {
		state = states[0]
		var unsubscribe func()
		changes, unsubscribe = state.Subscribe(ctx)
		defer unsubscribe()
	}
	if len(states) > 0 {
		buffers.onGap = states[0].RecordVoiceLossBurst
		buffers.onLate = states[0].OnVoiceLate
		if device == nil {
			observeTiming = states[0].OnVoicePlayoutTiming
		}
		endpoint := states[0].VoiceEndpoint()
		buffers.onProtocol = endpoint.ProtocolDrop
		buffers.onMetric = func(sequence, restored, late uint32) {
			endpoint.Frame(sequence, 0, restored)
			endpoint.Frame(sequence, 1, late)
		}
	}
	var deviceReady <-chan struct{}
	// source is the device the debt is owed by, known from its first frames.
	var source uint64
	sourceKnown := false
	if device != nil {
		deviceReady = device.PlayoutReady()
	}
	clock := newPlayoutClock(time.Now(), device != nil)
	// Without a device the timer ticks every frame; with one it is the
	// watchdog that takes over while the device is silent.
	fallback := time.NewTimer(time.Hour)
	defer fallback.Stop()
	var deadline time.Time
	arm := func(at time.Time) {
		if !fallback.Stop() {
			select {
			case <-fallback.C:
			default:
			}
		}
		deadline = at
		fallback.Reset(max(0, time.Until(at)))
	}
	if device != nil {
		arm(time.Now().Add(playoutDeviceTimeout))
	} else {
		arm(time.Now().Add(frameDuration))
	}
	// debt counts fallback ticks that device frames have not repaid yet.
	debt := 0
	tick := func(scheduled, selected time.Time) error {
		now := clock.advance(time.Now())
		buffers.Prune(state)
		buffers.RemoveInactive(now, DefaultStreamIdleTimeout)
		timing := VoicePlayoutTiming{ScheduledAt: scheduled, SelectedAt: selected, TickAt: now}
		if err := sendOrderedFrames(ctx, orderedCh, buffers.TickAt(now, timing, observeTiming)); err != nil {
			return err
		}
		return sendOrderedFrames(ctx, orderedCh, []audio.MediaFrame{{PlayoutTick: true}})
	}

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-changes:
			buffers.Prune(state)
		case <-deviceReady:
			frames, id := device.TakePlayoutTicks()
			if frames == 0 {
				continue
			}
			arm(time.Now().Add(playoutDeviceTimeout))
			if !sourceKnown {
				source, sourceKnown = id, true
			} else if id != source {
				source, debt = id, 0
			}
			repaid := min(debt, frames)
			debt -= repaid
			frames -= repaid
			if behind := frames - playoutCatchUpMax; behind > 0 {
				clock.skip(behind, time.Now())
				frames = playoutCatchUpMax
			}
			for range frames {
				if err := tick(time.Time{}, time.Time{}); err != nil {
					return err
				}
			}
		case <-fallback.C:
			// The next deadline follows the last one, not the wake-up; a
			// loop more than the watchdog behind starts over from now.
			scheduled := deadline
			next := scheduled.Add(frameDuration)
			selected := time.Now()
			if selected.Sub(next) > playoutDeviceTimeout {
				next = selected.Add(frameDuration)
			}
			arm(next)
			if device != nil {
				debt = min(debt+1, playoutFallbackDebtMax)
			}
			if err := tick(scheduled, selected); err != nil {
				return err
			}
		case frame, ok := <-mediaCh:
			if !ok {
				buffers.Prune(state)
				return sendOrderedFrames(ctx, orderedCh, buffers.Flush())
			}
			buffers.Prune(state)
			wall := time.Now()
			if frame.Batch != nil {
				for i := range frame.Batch {
					frame.Batch[i].ArrivedAt = clock.at(arrivalOr(frame.Batch[i].ArrivedAt, wall))
				}
			} else {
				frame.ArrivedAt = clock.at(arrivalOr(frame.ArrivedAt, wall))
			}
			now := clock.at(wall)
			var ready []audio.MediaFrame
			if state != nil {
				state.mu.RLock()
				valid := true
				frames := frame.Batch
				if len(frames) == 0 {
					frames = []audio.MediaFrame{frame}
				}
				for _, f := range frames {
					if !state.voiceMediaAllowedLocked(f.SenderID, f.Voice) {
						valid = false
						break
					}
				}
				if valid {
					ready = buffers.PushAt(frame, now)
				}
				state.mu.RUnlock()
			} else {
				ready = buffers.PushAt(frame, now)
			}

			if err := sendOrderedFrames(ctx, orderedCh, ready); err != nil {
				return err
			}
		}
	}
}

func arrivalOr(arrival, wall time.Time) time.Time {
	if arrival.IsZero() {
		return wall
	}
	return arrival
}

func sendOrderedFrames(
	ctx context.Context,
	orderedCh chan<- audio.MediaFrame,
	frames []audio.MediaFrame,
) error {
	for _, frame := range frames {
		select {
		case orderedCh <- frame:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}
