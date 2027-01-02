# Web gateway

- Check sudo permission for the specific gateway restart before switching releases. Allow passwordless deployment with a rule limited to restart, reset-failed and stop for the gateway unit. Use the same absolute systemctl path for deployment and rollback. [Deployment](../../scripts/redeploy-webgateway.sh)

- Serve UI and API from one HTTPS origin. Check exact Origin on writes and WebSocket upgrades. Keep session cookies Secure, HttpOnly and SameSite=Lax. [HTTP](../../apps/webgateway/internal/webapi/http.go) · [WebSocket](../../apps/webgateway/internal/webapi/websocket.go)
- Require the server owner and the current voice session ID for both module operations. Accept a missing Origin on GET `/api/admin/modules` and check it when present. Require an exact Origin on POST. [Modules](../../apps/webgateway/internal/webapi/modules.go)
- Keep nickname identities tied to the browser and invite identities tied to the account. Isolate settings and transfers. Enforce server permissions. [Sessions](../../apps/webgateway/internal/session/manager.go) · [Admin](../../apps/webgateway/internal/webapi/admin.go)
- Nickname login uses the participant's server password. Invite mode uses gateway configuration. Preserve password throttling. [Login](../../apps/webgateway/internal/webapi/http.go) · [Guard](../../apps/webgateway/internal/webapi/passwordguard.go)
- Bridge browser WebRTC audio through the gateway SDK session. Keep browser device choices local. [Browser](../../apps/web/src/api/webrtc.ts) · [Audio](../../apps/webgateway/internal/session/audio.go)
- Keep shared chat behavior aligned with Desktop. Use a call label for call notifications with empty message text. Update affected HTTP or event contracts with their implementations. [Adapter](../../apps/web/src/api/chat.ts) · [HTTP contract](../../apps/contracts/web/http.yaml) · [Events](../../apps/contracts/web/events.schema.json)
