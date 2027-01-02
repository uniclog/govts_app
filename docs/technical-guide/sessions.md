# Sessions and state

- Accept IP addresses and DNS names with an optional voice port (default 9000); bracket IPv6 when specifying a port. Validate syntax without DNS and bound resolution to two seconds, preferring IPv4. Keep DNS names in history and volume keys so reconnects resolve them again. Desktop history rendering uses only endpoints resolved by an explicit status refresh. [Addresses](../../internal/serveraddr/serveraddr.go) · [SDK](../../sdk/servers/servers.go)

- The Hub owns membership and permissions. Validate actions on the server. Keep chat storage and voice socket writes outside the voice policy lock. [Hub](../../apps/server/internal/voice/hub.go) · [UDP loop](../../apps/server/internal/voice/server.go)
- Expose local server events through `sdk/subscribe` and `Hub.Events()`, independently of the lossy UDP outbox. Give each subscriber a bounded queue and kind filter; close overflowing subscribers with an explicit error. Never invoke consumer callbacks under the Hub lock. Subscriptions have no replay or persistence. [Contract](../../sdk/subscribe/subscribe.go) · [Bus](../../apps/server/internal/eventbus/bus.go)
- Scope control retries to session and request ID. Clear keys and cached replies when a session ends. [Cache](../../apps/server/internal/voice/cache.go) · [Sessions](../../apps/server/internal/voice/hub_sessions.go)
- Reauthenticate after an endpoint change. Ignore replies from older connection generations. [Reconnect](../../internal/clientcore/reconnect.go) · [State](../../internal/clientcore/internal/live/state.go)
- Apply complete snapshots atomically. Accept consecutive event revisions and resync on gaps. Periodic checks catch a missed final event. [Sync](../../internal/clientcore/internal/live/sync.go)
- Treat public status as a hint. Prefer the fresh snapshot for the connected server. [Status](../../internal/serverstatus/client.go) · [Desktop history](../../apps/desktop/internal/wails/service_servers.go)
- Keep away status separate from mute and deafen. Verify shared channel membership and rate limits for attention requests. [Presence](../../apps/server/internal/voice/hub_presence.go)
