# Settings and notifications

- Preserve unrelated settings when saving. The SDK owns shared preferences. Desktop adds devices, shortcuts, tray and theme to the same file. [Profile](../../sdk/internal/profile/profile.go) · [Desktop](../../apps/desktop/internal/wails/settings.go)
- Scope participant volume by server endpoint and both account IDs. Apply once per session so resync preserves live changes. [Volume](../../internal/clientcore/internal/live/participant_volumes.go)
- Scope shared chat notification mutes by server key and account. Keep them across address changes. Android currently stores channel IDs locally. [Shared UI](../../apps/desktop/frontend/src/features/chat/channelNotifications.ts) · [Android](../../apps/android/app/src/main/java/io/uniclog/sonoryx/app/data/AppSettings.kt)
- Keep join popups opt-in. Use core membership events. Keep tone and speech switches independent. [Popups](../../apps/desktop/frontend/src/features/chat/memberPopups.ts) · [Events](../../internal/clientcore/internal/live/members.go) · [Speech](../../internal/clientcore/internal/live/announce.go)
- Suspend global shortcuts during capture. Ignore stale capture IDs. [Hotkeys](../../apps/desktop/internal/wails/service_hotkeys.go)
- Keep browser appearance local and gateway audio settings per profile. [Appearance](../../apps/web/src/appearance.ts) · [Gateway](../../apps/webgateway/internal/session/manager.go)
