# Administration and moderation

- Enforce policy on the server. UI rules only disable unavailable actions. Keep console privileges local. [Policy](../../apps/server/internal/voice/admin.go) · [UI](../../apps/desktop/frontend/src/features/admin/adminRules.ts)
- Protect owners. Remote admins cannot edit themselves. Owners may edit their own permissions and file rights. Only owners or the console may grant admin. Other admins can grant only rights they hold. [Accounts](../../apps/server/internal/voice/admin.go)
- Restrict remote server password control to owners. Keep the password out of status replies. [Handler](../../apps/server/internal/voice/admin_packet.go)
- Restrict module installation, updates, configuration, testing and removal to the server owner. Transfer executable WASI packages over pinned file HTTPS; keep saved secrets out of replies and audit. [Modules](modules.md)
- Require separate kick, ban and drag rights. Reject moderation of private call sessions before any audit or session changes. Check the target's join level and channel capacity on moves. [Moderation](../../apps/server/internal/voice/moderation.go)
- Keep the default channel unrestricted. Enforce admin level limits on channel edits. Persist changes and audit before applying live effects. [Channels](../../apps/server/internal/voice/channel_admin.go) · [Tests](../../apps/server/internal/voice/admin_test.go)
