# Web gateway

- Serve UI and API from one HTTPS origin. Check exact Origin on writes and WebSocket upgrades. Keep session cookies Secure, HttpOnly and SameSite=Lax. [HTTP](../../apps/webgateway/internal/webapi/http.go) · [WebSocket](../../apps/webgateway/internal/webapi/websocket.go)
- Keep nickname identities tied to the browser and invite identities tied to the account. Isolate settings and transfers. Enforce server permissions. [Sessions](../../apps/webgateway/internal/session/manager.go) · [Admin](../../apps/webgateway/internal/webapi/admin.go)
- Nickname login uses the participant's server password. Invite mode uses gateway configuration. Preserve password throttling. [Login](../../apps/webgateway/internal/webapi/http.go) · [Guard](../../apps/webgateway/internal/webapi/passwordguard.go)
- Bridge browser WebRTC audio through the gateway SDK session. Keep browser device choices local. [Browser](../../apps/web/src/api/webrtc.ts) · [Audio](../../apps/webgateway/internal/session/audio.go)
- Keep shared chat behavior aligned with Desktop. Update affected HTTP or event contracts with their implementations. [Adapter](../../apps/web/src/api/chat.ts) · [HTTP contract](../../contracts/web/http.yaml) · [Events](../../contracts/web/events.schema.json)
