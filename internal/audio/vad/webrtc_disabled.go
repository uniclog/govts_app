//go:build nowebrtcvad

package vad

import "uniclog.io/sonoryx/internal/audio"

const WebRTCAvailable = false

// The voice gate uses the input level directly when no speech detector is built.
func NewMicrophoneDetector(audio.CodecConfig) (Detector, error) { return nil, nil }
