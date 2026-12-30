# Friends message delivery

- Save outgoing messages locally before sending. Reuse the client ID for retries. Resume the persistent outbox after restart. [Queue](../../internal/network/client/store.go) · [Sender](../../internal/network/client/send.go)
- Keep status meanings distinct. Waiting covers local or relay queues. Sent means a mailbox stored the message. Delivered requires a recipient receipt. [Statuses](../../internal/network/client/client.go)
- Save incoming messages before acknowledging them. Deduplicate by peer and message ID even if a retry uses fresh ciphertext. Preserve deletion markers. [Storage](../../internal/network/client/store.go)
- Recheck recipient addresses on unconfirmed retries. Only publish selected mailboxes. A former mailbox may drain queued mail while another registration remains. [Client](../../internal/network/client/servers.go) · [Relay](../../internal/network/node/put.go)
- Test restarts, duplicate delivery, lost receipts and late registration replies. [Integration tests](../../internal/network/tests/friends_test.go)
