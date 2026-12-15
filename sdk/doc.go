// Package sdk is the public Go API of the Sonoryx client.
//
// It wraps the client core (secure handshake, reconnect, state sync, voice
// pipeline, chat and moderation) behind types that do not leak internal
// packages, so other clients — Android and iOS through [sdk/mobile], or a Go
// program on Linux, macOS or Windows — share one implementation of the
// protocol.
//
// Besides voice and chat a [Client] offers file transfers (Files,
// UploadFile, DownloadFile), saved preferences and the server history
// (Preferences, Servers), screen sharing signaling for an app-side WebRTC
// peer (MediaIdentity, ShareScreen, WatchScreen), server administration
// (Admin*), a microphone test and sound previews; [QueryServer] reads a
// server's public status without connecting.
//
// The platform supplies three things:
//
//   - [AudioDevice]: PCM capture and playback at [AudioFormat].
//   - [IdentityStore]: where the client's Ed25519 seed lives.
//   - Config.DataDir: a private directory for server key pins, settings.json
//     and the file queue.
//
// The voice pipeline (RNNoise, VAD, Opus, jitter buffer, mixer) runs in Go.
// RNNoise needs cgo; builds without it pass audio through unchanged, which
// [NoiseSuppressionAvailable] reports.
package sdk
