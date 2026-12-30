# Audio devices and processing

- Keep microphone gain upstream of metering, noise suppression, VAD and encoding. A muted or missing microphone must still allow listening. [Controls](../../internal/clientcore/internal/live/audio_controls.go) · [Capture](../../internal/clientcore/internal/live/capture.go)
- Open a replacement device before switching. Keep a single playback clock during handover. [Devices](../../apps/desktop/internal/nativeaudio/switchable.go) · [Ticks](../../apps/desktop/internal/nativeaudio/playout_ticks.go)
- Expose AEC3 echo cancellation separately from LocalVQE and RNNoise noise suppression. Check availability at runtime. Windows x64 production enables AEC3 and LocalVQE. [Backend](../../apps/desktop/internal/nativeaudio/backend.go) · [Build tags](../../Taskfile.yml)
- Preserve saved settings when features are absent. Without WebRTC VAD, fall back to level detection. Check `nornnoise`, `nowebrtcvad`, `nohotkeys`, `noscreenaudio` and `noscreen` when changing capabilities. [VAD fallback](../../internal/clientcore/internal/live/capture.go) · [Screen audio](../../apps/desktop/internal/nativeaudio/loopback_windows.go)
