# Server chat

- Channel and direct messages belong to the voice server. Keep their history separate from [Friends](friends.md). Use account IDs for direct messages, including offline recipients. [Chat protocol](../../internal/protocol/chat.go)
- Reuse the client message ID on retry. Deduplicate by sender and client ID. Validate the target and attach ready files in the same transaction. [Storage](../../apps/server/internal/persist/chat.go)
- Track new messages by ID and edits by revision. Treat change events as hints. Keep older pages and pinned previews out of the forward cursor. [Shared store](../../apps/desktop/frontend/src/features/chat/chatStore.ts)
- Treat pin replies as revisions. Update loaded messages and the pin cache without inserting old pins into history. Refresh stale pin lists instead of repeating a missing page. [Pins](../../apps/server/internal/persist/chat_pin.go)
- Open history with a change watermark followed immediately by the first page. Keep each pair together and pace new server openings separately from background reads. [Scheduler tests](../../apps/desktop/frontend/src/features/chat/chatStore.test.ts)
- Skip closed chats before sending the watermark. Count only sent openings toward the delay. Discard replies from past channel visits and retry missing history immediately on return. Reuse in-flight direct replies. [Switching tests](../../apps/desktop/frontend/src/features/chat/chatStore.test.ts)
- Preserve scroll position when earlier content grows. Only follow new messages when the reader is at the bottom. [Chat panel](../../apps/desktop/frontend/src/features/chat/ChatPanel.tsx)
- Enforce membership and permissions on the server. Keep storage errors out of user-facing messages. [Handler](../../apps/server/internal/voice/chat.go)
