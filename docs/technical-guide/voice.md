# Voice delivery

- Preserve 20 ms Opus frames and independent frame and datagram sequences. Keep loss measurements separate for each direction. [Bundle](../../internal/protocol/voice_bundle_v2.go) · [Telemetry](../../internal/voiceflow/telemetry.go)
- Send fresh audio immediately. Respect the 40 ms send deadline. Reuse encoded frames for bounded repair. Track raw loss separately from recovery. [Capture](../../internal/clientcore/internal/live/capture.go) · [Controller](../../internal/voiceflow/controller.go)
- Recheck channel, mute, deafen and acknowledged epochs before forwarding. Reject stale audio across transitions. [Relay](../../apps/server/internal/voice/relay_batch.go) · [Voice state](../../internal/clientcore/internal/live/voice_state.go)
- Drive playout from device ticks. Keep jitter within 40–80 ms and conceal at most three consecutive missing frames before known future audio. [Jitter](../../internal/clientcore/internal/live/jitter_deadline.go) · [Ticks](../../apps/desktop/internal/nativeaudio/playout_ticks.go)
- Test loss, duplicates, reordering and transitions together. [Voice tests](../../apps/server/internal/voice/media_v2_test.go)
