# Diagnostics

- Preserve unknown values separately from zero. Keep loss as a fraction in the SDK and encode 64-bit IDs as strings. [SDK](../../sdk/diag/diag.go)
- Keep the 30-second measurement window and reset stale data on session changes. Distinguish raw loss, recovery, concealment and late frames. [Measurements](../../internal/clientcore/internal/live/connection_stats.go)
- Keep microphone meters separate from the event log. Publish levels without storing PCM. [Meters](../../internal/clientcore/internal/live/audio_controls.go) · [Events](../../internal/clientcore/event_log.go)
- Gateway statistics describe the gateway-to-server leg. Check browser WebRTC separately. [Gateway](../../apps/webgateway/internal/webapi/stats.go) · [Browser](../../apps/web/src/api/webrtc.ts)
