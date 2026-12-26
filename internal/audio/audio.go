package audio

import (
	"encoding/binary"
	"time"

	"uniclog.io/sonoryx/internal/domain"
)

type Frame struct {
	Voice        VoiceIdentity
	Sequence     uint32
	CreatedAt    time.Time
	ControlEpoch uint64
	Data         []byte
	Duration     time.Duration
}

// MediaFrame is an encoded frame received from a remote audio stream.
// SenderID and Sequence identify the stream and the frame order within it.
// Missing marks a placeholder for a frame lost in transit; it has no Data.
type MediaFrame struct {
	DatagramSequence uint32
	ArrivedAt        time.Time
	Redundant        bool
	Voice            VoiceIdentity
	Batch            []MediaFrame
	SenderID         uint64
	Sequence         uint32
	Data             []byte
	Duration         time.Duration
	Missing          bool
	// PlayoutTick marks the end of one playout tick. It carries no audio;
	// the jitter loop sends it after the frames that tick released.
	PlayoutTick bool
}

type PCMFrame struct {
	Voices        []VoiceReference
	PlaybackEpoch uint64
	ControlEpoch  uint64
	Samples       []int16
	Duration      time.Duration
	// Cue marks the first frame of an app sound cue for diagnostics; 0 otherwise.
	Cue uint8
}

// MediaPCMFrame is decoded PCM that still belongs to a remote audio stream.
type MediaPCMFrame struct {
	Voice         VoiceIdentity
	PlaybackEpoch uint64
	SenderID      uint64
	Sequence      uint32
	Samples       []int16
	Duration      time.Duration
	Cue           uint8
	// Gain is the participant volume the mixer applies while summing, so a
	// boosted voice is limited together with the mix instead of clipping on
	// its own. Zero means unity.
	Gain float32
	// PlayoutTick is the decoded form of MediaFrame.PlayoutTick: every frame
	// of the tick has reached the mixer, which now mixes one output frame.
	PlayoutTick bool
}

// A zero identity denotes local audio/effects. Network ingress always assigns
// a nonzero session generation and server-owned source/receiver epochs.
type VoiceIdentity struct {
	Generation    uint64
	SourceEpoch   uint32
	ReceiverEpoch uint32
}

type VoiceReference struct {
	SenderID uint64
	Identity VoiceIdentity
}

// PlaybackStats reports how much audio waits for the output device and how
// long ago the device last pulled data, so a cue handoff can be logged.
type PlaybackStats interface {
	PlaybackStats() (buffered time.Duration, sinceCallback time.Duration)
}

// PlayoutClock is implemented by players whose output device pulls audio on
// its own clock, so the receive pipeline can produce exactly one mixed frame
// per frame played instead of following a separate timer that drifts against
// the sound card. PlayoutReady receives a value (never blocking the device)
// when frames were consumed; TakePlayoutTicks returns how many whole codec
// frames the device consumed since the last call, silence included, and the
// id of the device that consumed them. Frames are counted, never dropped, and
// the id changes whenever another device takes over.
type PlayoutClock interface {
	PlayoutReady() <-chan struct{}
	TakePlayoutTicks() (frames int, device uint64)
}

type Encoder interface {
	Encode(samples []int16) ([]byte, error)
}

type Decoder interface {
	Decode(data []byte) ([]int16, error)
}

// LossConcealer is implemented by decoders that can synthesize one frame in
// place of a lost packet from their current state.
type LossConcealer interface {
	ConcealLoss() ([]int16, error)
}

type CodecConfig struct {
	SampleRate      int
	Channels        int
	SamplesPerFrame int
	Bitrate         int
	Application     domain.OpusApplication
}

type Player interface {
	Write(samples []int16) error
	Close() error
}

// SetDeafened serializes with Write and discards application playback buffers.
type DeafenPlayer interface {
	Player
	SetDeafened(bool) error
}

type Recorder interface {
	Read(samples []int16) (int, error)
	Close() error
}

func PCMBytes(samples []int16) []byte {
	data := make([]byte, len(samples)*2)

	for i, sample := range samples {
		binary.LittleEndian.PutUint16(
			data[i*2:i*2+2],
			uint16(sample),
		)
	}

	return data
}

type DeviceInfo struct {
	ID        string
	Name      string
	IsDefault bool
}

type DeviceList struct {
	Capture  []DeviceInfo
	Playback []DeviceInfo
}

// PCMFilter transforms microphone PCM before it is passed to analysis and the
// encoder. Implementations may keep state between calls.
type PCMFilter interface {
	Process(samples []int16) error
	Reset() error
	Close() error
}

// MicrophoneProcessor is an optional recorder stage with access to playback.
// The capture loop calls it before applying software microphone gain.
type MicrophoneProcessor interface {
	// The first result reports that the selected processor is still loading.
	ProcessMicrophone(samples []int16, denoise, echo bool, epoch uint64) (loading bool, err error)
	// ObserveMutedMicrophone follows the current echo setting without changing samples.
	ObserveMutedMicrophone(samples []int16, echo bool)
}

const (
	NoiseOff     = "off"
	NoiseRNNoise = "rnnoise"
	NoiseGTCRN   = "gtcrn"
)

// Session opens PCM streams for one voice session.
type Session interface {
	OpenRecorder(CodecConfig) (Recorder, error)
	OpenPlayer(CodecConfig) (DeafenPlayer, error)
}

func DefaultCodecConfig() CodecConfig {
	profile := domain.DefaultAudioProfile()

	return CodecConfig{
		SampleRate:      int(profile.SampleRate),
		Channels:        int(profile.Channels),
		SamplesPerFrame: int(profile.SampleRate) * int(profile.FrameDurationMS) / 1000,
		Bitrate:         int(profile.Bitrate),
		Application:     profile.Application,
	}
}
