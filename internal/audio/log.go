package audio

import (
	"log"
	"sync/atomic"
	"time"
)

type playoutDiagnosticKind uint8

const (
	jitterDropDiagnostic playoutDiagnosticKind = iota
	jitterMissingDiagnostic
	outputUnderrunDiagnostic
)

type playoutDiagnostic struct {
	at        time.Time
	kind      playoutDiagnosticKind
	sourceID  uint64
	sequence  uint32
	reason    string
	redundant bool
	conceal   bool
	requested int
	missing   int
}

type playoutTrace struct {
	events  chan playoutDiagnostic
	dropped atomic.Uint64
}

var activePlayoutTrace atomic.Pointer[playoutTrace]

// StartPlayoutLog formats diagnostics off the audio paths. Producers never
// wait for the worker and keep the timestamp captured at the point of detection.
func StartPlayoutLog() func() {
	trace := &playoutTrace{events: make(chan playoutDiagnostic, 256)}
	stop, done := make(chan struct{}), make(chan struct{})
	activePlayoutTrace.Store(trace)
	go func() {
		defer close(done)
		for {
			select {
			case event := <-trace.events:
				trace.write(event)
			case <-stop:
				for {
					select {
					case event := <-trace.events:
						trace.write(event)
					default:
						trace.reportDropped()
						return
					}
				}
			}
		}
	}()
	return func() {
		if activePlayoutTrace.CompareAndSwap(trace, nil) {
			close(stop)
			<-done
		}
	}
}

func PlayoutLogEnabled() bool { return activePlayoutTrace.Load() != nil }

func RecordJitterDrop(senderID uint64, sequence uint32, reason string, redundant bool) {
	if trace := activePlayoutTrace.Load(); trace != nil {
		trace.push(playoutDiagnostic{
			at: time.Now(), kind: jitterDropDiagnostic, sourceID: senderID,
			sequence: sequence, reason: reason, redundant: redundant,
		})
	}
}

func RecordJitterMissing(senderID uint64, sequence uint32, conceal bool) {
	if trace := activePlayoutTrace.Load(); trace != nil {
		trace.push(playoutDiagnostic{
			at: time.Now(), kind: jitterMissingDiagnostic, sourceID: senderID,
			sequence: sequence, conceal: conceal,
		})
	}
}

func RecordOutputUnderrun(at time.Time, deviceID uint64, requested, missing int) {
	if trace := activePlayoutTrace.Load(); trace != nil {
		trace.push(playoutDiagnostic{
			at: at, kind: outputUnderrunDiagnostic, sourceID: deviceID,
			requested: requested, missing: missing,
		})
	}
}

func (t *playoutTrace) push(event playoutDiagnostic) {
	select {
	case t.events <- event:
	default:
		t.dropped.Add(1)
	}
}

func (t *playoutTrace) reportDropped() {
	if dropped := t.dropped.Swap(0); dropped > 0 {
		SoundLogf("audio playout trace dropped: events=%d", dropped)
	}
}

func (t *playoutTrace) write(event playoutDiagnostic) {
	at := event.at.UTC().Format(time.RFC3339Nano)
	switch event.kind {
	case jitterDropDiagnostic:
		SoundLogf("audio jitter drop: event_utc=%s sender_session_id=%d sequence=%d reason=%s redundant=%t",
			at, event.sourceID, event.sequence, event.reason, event.redundant)
	case jitterMissingDiagnostic:
		SoundLogf("audio jitter missing: event_utc=%s sender_session_id=%d sequence=%d plc_requested=%t",
			at, event.sourceID, event.sequence, event.conceal)
	case outputUnderrunDiagnostic:
		SoundLogf("audio output underrun: event_utc=%s device_id=%d requested_bytes=%d available_bytes=%d missing_bytes=%d",
			at, event.sourceID, event.requested, event.requested-event.missing, event.missing)
	}
	t.reportDropped()
}

// SoundLogFlag turns on sound cue and playout diagnostics in client.log.
const SoundLogFlag = "--sound-log"

var soundLog atomic.Bool

// SetSoundLog enables the sound cue trace: each cue's path from the queue to
// the output device, the state-sync steps that trigger cues and playback
// buffer overflows. It is off by default and costs one atomic load per line.
func SetSoundLog(enabled bool) { soundLog.Store(enabled) }

func SoundLogEnabled() bool { return soundLog.Load() }

func SoundLogf(format string, args ...any) {
	if soundLog.Load() {
		log.Printf(format, args...)
	}
}
