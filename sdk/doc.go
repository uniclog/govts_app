// Package sdk is the public Go API of the Sonoryx client.
//
// It wraps the client core (secure handshake, reconnect, state sync, voice
// pipeline, chat and moderation) behind types that do not leak internal
// packages, so other clients — Android and iOS through [sdk/mobile], or a Go
// program on Linux, macOS or Windows — share one implementation of the
// protocol.
//
// A [Client] connects and reconnects, reports [State], members joining and a
// changed server key, joins channels and keeps the user's name and language
// ([Client.Preferences]). Everything else lives in its own package and hangs
// off the client:
//
//   - Client.Voice ([sdk/voice]): microphone and speaker, away, noise
//     suppression, gain, voice gate, participant volumes, microphone test.
//   - Client.Sound ([sdk/sound]): sound pack, volume, cues, spoken
//     announcements, their previews and the cues of the user's own switches.
//   - Client.Servers ([sdk/servers]): the server history; the package also
//     parses addresses and reads a server's status without connecting.
//   - Client.Chat ([sdk/chat]): messages, history, reactions, pins.
//   - Client.Files ([sdk/files]): the upload and download queue, previews.
//   - Client.Screen ([sdk/screen]): screen sharing signaling for an
//     app-side WebRTC peer, with the media server's key pinned.
//   - Client.Admin ([sdk/admin]): kick, ban and move; accounts, channels,
//     the audit log and owner-only server modules ([sdk/modules]).
//   - Client.Diag ([sdk/diag]): network and voice statistics, microphone
//     levels, the event log.
//
// Personal messages are apart from all this: [sdk/network/friends] needs
// neither a Client nor a connection to a voice space.
//
// The platform supplies three things:
//
//   - an [AudioDevice] ([sdk/device]): PCM capture and playback at
//     [AudioFormat]; [NullAudio] has no hardware.
//   - [IdentityStore]: where the client's Ed25519 seed lives.
//   - Config.DataDir: a private directory for server key pins, settings.json
//     and the file queue.
//
// The voice pipeline (RNNoise, VAD, Opus, jitter buffer, mixer) runs in Go.
// RNNoise needs cgo; builds without it pass audio through unchanged, which
// voice.NoiseSuppressionAvailable reports.
//
// The guide for Go developers is docs/go-sdk.md; sdk/examples/echobot is a
// complete chat bot.
//
// Server modules use the separate sdk/subscribe contract for local server
// events. A trusted server host supplies its Source; client subscriptions do
// not grant access to that source.
package sdk
