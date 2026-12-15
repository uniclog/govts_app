// Package sdk is the public Go API of the Sonoryx client.
//
// It wraps the client core (secure handshake, reconnect, state sync, voice
// pipeline, chat and moderation) behind types that do not leak internal
// packages, so other clients — Android and iOS through [sdk/mobile], or a Go
// program on Linux, macOS or Windows — share one implementation of the
// protocol.
//
// A [Client] connects, reports [State] and events, applies audio settings
// and keeps the preferences and the server history (Preferences, Servers).
// The feature areas live in their own packages and hang off the client:
//
//   - Client.Chat ([sdk/chat]): messages, history, reactions, pins.
//   - Client.Files ([sdk/files]): the upload and download queue, previews.
//   - Client.Screen ([sdk/screen]): screen sharing signaling for an
//     app-side WebRTC peer, with the media server's key pinned.
//   - Client.Admin ([sdk/admin]): accounts, channels, the audit log.
//
// [QueryServer] reads a server's public status without connecting.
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
