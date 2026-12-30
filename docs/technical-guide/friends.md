# Friends and Sono-Net

- Derive the Friends identity from the account seed. Keep local history separate from server chat. [SDK](../../sdk/network/friends/friends.go) · [Delivery](delivery.md)
- Only the user chooses servers. Keep registration and unlinking separate. After unlinking the last server, a failed registration leaves the list empty. [Dialog](../../apps/desktop/frontend/src/features/chat/FriendsDialog.tsx)
- Desktop uses known servers from history. Match by server key. Web registration is limited to the gateway's server. [Desktop](../../apps/desktop/internal/wails/service_friends.go) · [Gateway](../../apps/webgateway/internal/session/friends.go)
- Allow up to three registrations and two mailboxes. Confirm storage when a mailbox slot is free. Withdraw failed registrations, including late replies. [Limits](../../internal/network/limits.go) · [Client](../../internal/network/client/client.go)
- Last unlink pauses sending and receiving. Preserve contacts and history. Disable automatic mailboxes, including those from older databases. Older nodes may retain a mailbox until expiry. [Migration](../../internal/network/client/store.go) · [Node](../../internal/network/node/users.go)
- Backups include the key, contacts and selected servers. History stays on the device. A replaced device stops until explicit takeover. [Backup](../../internal/network/client/backup.go)
- Keep network packages independent of apps and SDK. [Import rule](../../internal/network/imports_test.go) · [Registration tests](../../internal/network/tests/friends_test.go)
