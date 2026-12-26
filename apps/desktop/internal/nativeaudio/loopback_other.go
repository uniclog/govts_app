//go:build !windows || !(amd64 || arm64) || noscreenaudio || noscreen

package nativeaudio

// Builds without WASAPI process loopback still support screen video.
func StartLoopback(LoopbackTarget) (*LoopbackCapture, error) { return nil, ErrLoopbackUnsupported }

func LoopbackApps() ([]LoopbackApp, error) { return nil, ErrLoopbackUnsupported }
