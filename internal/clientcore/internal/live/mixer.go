package client

import (
	"context"
	"math"
	"time"

	"uniclog.io/sonoryx/internal/audio"
)

// At the fixed 20 ms audio profile, keep at most 100 ms per sender.
const maxMixerFramesPerSender = 5

// maxEffectFrames is 1.8 s, enough for the longest wake cue.
const maxEffectFrames = 90

// Some sound cards and their effect processing mute an output that carried
// only digital silence and swallow the first part of a short cue that ends
// it. After cueWakeIdle of silence a cue starts with CueWakePreroll of a
// cueWakeHz tone at cueWakeAmplitude (about -54 dBFS): below hearing at that
// frequency on headphones, yet enough signal to wake the output.
const (
	cueWakeIdle      = 400 * time.Millisecond
	CueWakePreroll   = 360 * time.Millisecond
	cueWakeHz        = 40
	cueWakeAmplitude = 64
)

// cueWakeFrames is the pre-roll before a cue that ends a silent output. It
// fades in and out so the tone itself does not click.
func cueWakeFrames(epoch uint64) []audio.MediaPCMFrame {
	const (
		sampleRate   = 48000
		frameSamples = sampleRate * 20 / 1000
	)
	total := int(CueWakePreroll / (20 * time.Millisecond))
	count := total * frameSamples
	fade := sampleRate * 20 / 1000
	frames := make([]audio.MediaPCMFrame, 0, total)
	for f := 0; f < total; f++ {
		samples := make([]int16, frameSamples)
		for i := range samples {
			s := f*frameSamples + i
			gain := 1.0
			if s < fade {
				gain = float64(s) / float64(fade)
			} else if count-s < fade {
				gain = float64(count-s) / float64(fade)
			}
			samples[i] = int16(cueWakeAmplitude * gain * math.Sin(2*math.Pi*cueWakeHz*float64(s)/sampleRate))
		}
		frames = append(frames, audio.MediaPCMFrame{PlaybackEpoch: epoch, Samples: samples, Duration: 20 * time.Millisecond})
	}
	return frames
}

// The mix limiter keeps the summed voices under mixLimitThreshold (about
// -0.9 dBFS). Several loud speakers, or one boosted by participant volume,
// used to be clamped to int16 sample by sample: flat-topped waves that sound
// like rasping and grow worse with every voice that joins. The limiter lowers
// the gain at once on a peak, holds it for mixLimitHold and lets it recover
// with mixLimitRelease, so waveforms keep their shape; audio below the
// threshold passes unchanged and it adds no latency. Holding across pitch
// periods matters more than lookahead: a short release re-attacks on every
// period and modulates the voices. With 4–8 overlapping loud voices this
// leaves 5–17 dB less energy at frequencies absent from the input than the
// old clamp did.
const (
	mixLimitThreshold  = 29491
	mixLimitHold       = 50 * time.Millisecond
	mixLimitRelease    = 500 * time.Millisecond
	mixLimitSampleRate = 48000
)

var (
	mixLimitHoldSamples = int(mixLimitHold.Seconds() * mixLimitSampleRate)
	mixLimitDecay       = float32(math.Exp(-1 / (mixLimitRelease.Seconds() * mixLimitSampleRate)))
)

// mixSilenceFill is how many empty clocked ticks after audio are sent as
// silent frames: 100 ms, the most the output queue holds, so a pause the queue
// still spans keeps its length.
const mixSilenceFill = 5

type peakLimiter struct {
	envelope float32
	hold     int
}

func (l *peakLimiter) reset() {
	*l = peakLimiter{}
}

func (l *peakLimiter) apply(sums []float32) []int16 {
	samples := make([]int16, len(sums))
	for i, v := range sums {
		peak := v
		if peak < 0 {
			peak = -peak
		}
		switch {
		case peak >= l.envelope:
			l.envelope = peak
			l.hold = mixLimitHoldSamples
		case l.hold > 0:
			l.hold--
		default:
			l.envelope = max(peak, l.envelope*mixLimitDecay)
		}
		if l.envelope > mixLimitThreshold {
			v *= mixLimitThreshold / l.envelope
		}
		samples[i] = clampInt16(int64(math.Round(float64(v))))
	}
	return samples
}

type pcmMixer struct {
	pruned        voiceMediaStamp
	bySender      map[uint64][]audio.MediaPCMFrame
	droppedFrames uint64
	limiter       peakLimiter
}

func newPCMMixer() *pcmMixer {
	return &pcmMixer{
		bySender: make(map[uint64][]audio.MediaPCMFrame),
	}
}

func (m *pcmMixer) Push(frame audio.MediaPCMFrame) {
	queue := m.bySender[frame.SenderID]
	if len(queue) == maxMixerFramesPerSender {
		copy(queue, queue[1:])
		queue[len(queue)-1] = frame
		m.droppedFrames++
	} else {
		queue = append(queue, frame)
	}
	m.bySender[frame.SenderID] = queue
}

func (m *pcmMixer) Mix() (audio.PCMFrame, bool) {
	frames := make([]audio.MediaPCMFrame, 0, len(m.bySender))
	for senderID, queue := range m.bySender {
		if len(queue) == 0 {
			delete(m.bySender, senderID)
			continue
		}

		frames = append(frames, queue[0])
		queue[0] = audio.MediaPCMFrame{} // Release consumed sample storage.
		if len(queue) == 1 {
			delete(m.bySender, senderID)
		} else {
			m.bySender[senderID] = queue[1:]
		}
	}

	if len(frames) == 0 {
		// The output drains between talkspurts; the next one starts at full gain.
		m.limiter.reset()
		return audio.PCMFrame{}, false
	}
	sums, mixed := sumPCMFrames(frames)
	mixed.Samples = m.limiter.apply(sums)
	return mixed, true
}

// mixPCMFrames sums frames with plain int16 saturation and no limiter state.
func mixPCMFrames(frames []audio.MediaPCMFrame) audio.PCMFrame {
	sums, mixed := sumPCMFrames(frames)
	mixed.Samples = make([]int16, len(sums))
	for i, sum := range sums {
		mixed.Samples[i] = clampInt16(int64(math.Round(float64(sum))))
	}
	return mixed
}

// sumPCMFrames adds the frames of the newest playback epoch, each scaled by
// its participant volume, and returns the float sum with the frame metadata.
func sumPCMFrames(frames []audio.MediaPCMFrame) ([]float32, audio.PCMFrame) {
	var epoch uint64
	for _, frame := range frames {
		if frame.PlaybackEpoch > epoch {
			epoch = frame.PlaybackEpoch
		}
	}
	sampleCount := 0
	duration := time.Duration(0)
	var cue uint8
	var voices []audio.VoiceReference
	for _, frame := range frames {
		if frame.PlaybackEpoch != epoch {
			if frame.Cue != 0 {
				audio.SoundLogf("sound cue dropped: kind=%s reason=stale_epoch epoch=%d current=%d", NotificationSoundKind(frame.Cue), frame.PlaybackEpoch, epoch)
			}
			continue
		}
		if frame.Voice.Generation != 0 {
			voices = append(voices, audio.VoiceReference{SenderID: frame.SenderID, Identity: frame.Voice})
		}
		if frame.Cue != 0 {
			cue = frame.Cue
		}
		if len(frame.Samples) > sampleCount {
			sampleCount = len(frame.Samples)
		}
		if frame.Duration > duration {
			duration = frame.Duration
		}
	}

	sums := make([]float32, sampleCount)
	for _, frame := range frames {
		if frame.PlaybackEpoch != epoch {
			continue
		}
		gain := frame.Gain
		if gain == 0 {
			gain = 1
		}
		for i, sample := range frame.Samples {
			sums[i] += float32(sample) * gain
		}
	}
	return sums, audio.PCMFrame{Voices: voices, Duration: duration, PlaybackEpoch: epoch, Cue: cue}
}

func clampInt16(value int64) int16 {
	const (
		minInt16 = -1 << 15
		maxInt16 = 1<<15 - 1
	)

	if value < minInt16 {
		return minInt16
	}
	if value > maxInt16 {
		return maxInt16
	}
	return int16(value)
}

func (m *pcmMixer) Prune(state *State) {
	stamp := state.mediaStamp()
	if stamp == m.pruned {
		return
	}
	m.pruned = stamp
	for id, queue := range m.bySender {
		kept := queue[:0]
		for _, frame := range queue {
			if state.VoiceMediaAllowed(id, frame.Voice) {
				kept = append(kept, frame)
			}
		}
		clear(queue[len(kept):])
		if len(kept) == 0 {
			delete(m.bySender, id)
		} else {
			m.bySender[id] = kept
		}
	}
}

// MixLoopWithState mixes one frame per PlayoutTick marker from the jitter
// loop. Until the first marker arrives, as for a decoder fed directly, it
// mixes on its own ticker every interval.
func MixLoopWithState(ctx context.Context, decodedCh <-chan audio.MediaPCMFrame, mixedCh chan<- audio.PCMFrame, interval time.Duration, state *State) error {
	changes, unsubscribe := state.Subscribe(ctx)
	defer unsubscribe()

	defer close(mixedCh)
	if interval <= 0 {
		interval = frameDuration
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	mixer := newPCMMixer()
	effects := make([]audio.MediaPCMFrame, 0, maxEffectFrames)
	notificationCh := state.NotificationSounds()
	// lastAudible is when the mixer last sent a non-silent frame.
	var lastAudible time.Time
	// Spoken phrases wait in pendingSpeech until their start time and then
	// play from speech, one frame per tick on their own lane.
	var pendingSpeech []NotificationSound
	var speech []audio.MediaPCMFrame
	var speechDone time.Time
	// effectsDone is when the last tone frame left the effect queue; a phrase
	// starts phraseAfterCue after it, so the tone of its event comes first.
	var effectsDone time.Time
	enqueue := func(sound NotificationSound) {
		if len(sound.Speech) > 0 {
			if len(pendingSpeech) >= cap(state.notificationSounds) {
				audio.SoundLogf("announcement dropped: kind=%s reason=queue_full", sound.Kind)
				return
			}
			pendingSpeech = append(pendingSpeech, sound)
			return
		}
		frames := notificationFrames(sound)
		if len(frames) == 0 || len(frames) > maxEffectFrames {
			audio.SoundLogf("sound cue dropped: kind=%s reason=length frames=%d", sound.Kind, len(frames))
			return
		}
		if idle := time.Since(lastAudible); len(effects) == 0 && idle >= cueWakeIdle {
			if wake := cueWakeFrames(sound.PlaybackEpoch); len(wake)+len(frames) <= maxEffectFrames {
				audio.SoundLogf("sound cue wake preroll: kind=%s idle_ms=%d preroll_ms=%d", sound.Kind, idle.Milliseconds(), CueWakePreroll.Milliseconds())
				frames = append(wake, frames...)
			}
		}
		if len(effects)+len(frames) > maxEffectFrames {
			audio.SoundLogf("sound cue mixer overflow: kind=%s discarded_frames=%d", sound.Kind, len(effects))
			effects = effects[:0]
		}
		audio.SoundLogf("sound cue mixing: kind=%s frames=%d waiting_frames=%d", sound.Kind, len(frames), len(effects))
		effects = append(effects, frames...)
	}
	drainNotifications := func() {
		for {
			select {
			case sound := <-notificationCh:
				enqueue(sound)
			default:
				return
			}
		}
	}
	// clocked is set by the first PlayoutTick marker. From then on the jitter
	// loop's playout ticks drive mixing and the local ticker is ignored: a
	// tick mixes only after all of its frames arrived, so a voice decoded a
	// moment late no longer misses its tick and leaves a 20 ms hole.
	clocked := false
	// previous describes the last frame with audio; gap counts the silent
	// frames sent after it.
	var previous struct {
		epoch    uint64
		samples  int
		duration time.Duration
		gap      int
	}
	// One mixed frame per tick. A cue longer than 20 ms spreads across later
	// ticks and stays on the same clock as voice.
	mixOnce := func() error {
		drainNotifications()
		mixer.Prune(state)
		now := time.Now()
		if len(effects) > 0 {
			mixer.Push(effects[0])
			effects = effects[1:]
			if len(effects) == 0 {
				effectsDone = now
			}
		}
		// The state schedules phrases announceGap apart; a wake pre-roll can
		// delay one, so the gap is also kept after the phrase really ended. A
		// phrase also waits for the tones, wake pre-roll included, to finish.
		toneFinished := len(effects) == 0 && !now.Before(effectsDone.Add(phraseAfterCue))
		if len(speech) == 0 && len(pendingSpeech) > 0 && toneFinished && !now.Before(pendingSpeech[0].NotBefore) && !now.Before(speechDone.Add(announceGap)) {
			next := pendingSpeech[0]
			pendingSpeech = pendingSpeech[1:]
			speech = announcementFrames(next)
			if len(speech) > 0 && time.Since(lastAudible) >= cueWakeIdle {
				speech = append(cueWakeFrames(next.PlaybackEpoch), speech...)
			}
			audio.SoundLogf("announcement mixing: kind=%s frames=%d", next.Kind, len(speech))
		}
		if len(speech) > 0 {
			frame := speech[0]
			if frame.SenderID == 0 {
				frame.SenderID = announcementSenderID
			}
			mixer.Push(frame)
			speech[0] = audio.MediaPCMFrame{}
			speech = speech[1:]
			if len(speech) == 0 {
				speechDone = now
			}
		}
		frame, ok := mixer.Mix()
		if !ok {
			// Empty clocked ticks right after audio still send frames, of
			// silence: the output queue keeps the length of a pause instead of
			// joining the frames around it, also when ticks come in a batch
			// and the queue holds more than one frame, and the device fades
			// into it. After mixSilenceFill frames the output drains.
			if !clocked || previous.samples == 0 || previous.gap >= mixSilenceFill {
				return nil
			}
			silence := audio.PCMFrame{
				PlaybackEpoch: previous.epoch,
				Samples:       make([]int16, previous.samples),
				Duration:      previous.duration,
			}
			previous.gap++
			return sendMixedFrame(ctx, mixedCh, silence)
		}
		previous.epoch, previous.samples, previous.duration, previous.gap = frame.PlaybackEpoch, len(frame.Samples), frame.Duration, 0
		if activePCM(frame.Samples) {
			lastAudible = time.Now()
		}
		return sendMixedFrame(ctx, mixedCh, frame)
	}

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-changes:
			mixer.Prune(state)
		case frame, ok := <-decodedCh:
			if !ok {
				mixer.Prune(state)
				return drainMixer(ctx, mixer, mixedCh)
			}
			if frame.PlayoutTick {
				clocked = true
				if err := mixOnce(); err != nil {
					return err
				}
				continue
			}
			state.mu.RLock()
			allowed := state.voiceMediaAllowedLocked(frame.SenderID, frame.Voice)
			if allowed {
				mixer.Push(frame)
			}
			state.mu.RUnlock()
			if !allowed || clocked {
				continue
			}
			select {
			case <-ticker.C:
				if err := mixOnce(); err != nil {
					return err
				}
			default:
			}
		case sound := <-notificationCh:
			enqueue(sound)
		case <-ticker.C:
			if clocked {
				continue
			}
			if err := mixOnce(); err != nil {
				return err
			}
		}
	}
}

func drainMixer(
	ctx context.Context,
	mixer *pcmMixer,
	mixedCh chan<- audio.PCMFrame,
) error {
	for {
		frame, ok := mixer.Mix()
		if !ok {
			return nil
		}
		if err := sendMixedFrame(ctx, mixedCh, frame); err != nil {
			return err
		}
	}
}

func sendMixedFrame(
	ctx context.Context,
	mixedCh chan<- audio.PCMFrame,
	frame audio.PCMFrame,
) error {
	select {
	case mixedCh <- frame:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
