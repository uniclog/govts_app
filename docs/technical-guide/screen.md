# Screen sharing

- Obtain session credentials via protected UDP. Pin the media certificate separately. Use HTTPS for signaling and WebRTC for media. [Signaling](../../internal/clientcore/internal/screensignal/client.go)
- Check channel membership and viewing rights. Recheck subscription limits when committing a subscription. [SFU](../../apps/server/internal/media/manager.go)
- Negotiate codecs against both server and device capabilities. Check H.264 profile and level for the selected resolution and frame rate. [Codecs](../../apps/server/internal/media/codecs.go) · [H.264](../../apps/desktop/frontend/src/features/screen/screenH264.ts)
- Keep screen audio optional. `noscreenaudio` keeps video. `noscreen` disables the feature across Go and Vite. [Build](../../Taskfile.yml) · [Desktop](../../apps/desktop/internal/desktopwindow/screen_disabled.go)
- Web sharing requires a gateway media fingerprint and a browser ICE route to the media server. [Gateway setup](../../apps/webgateway/README.md)
