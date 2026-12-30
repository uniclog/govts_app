# UDP and authentication

- Voice, control and server chat share UDP. Keep logical packets separate from wire encoding. Preserve the 1,200-byte payload and 1,250-byte protected datagram limits. [Packet](../../internal/protocol/packet.go) · [UDP](../../internal/transport/udp/packet_conn.go)
- Verify the server challenge and endpoint pin before sending credentials. Require explicit confirmation for a changed key. Verify AuthAck before installing traffic keys. [Handshake](../../internal/clientcore/internal/live/secure_handshake.go) · [Trust](../../internal/clientcore/server_trust.go)
- Keep handshake retries idempotent for the same endpoint, request ID and payload. Reject conflicting retries. [Server authentication](../../apps/server/internal/voice/auth.go)
- Keep authentication and public status outside encrypted records. Preserve direction-specific counters and the 64-record replay window. Drop rejected datagrams and keep receiving. [Codec](../../internal/protocol/secure.go)
- Protect each downstream packet with the recipient's key. A single-source voice bundle identifies the speaker. A mixed relay identifies the recipient and lists its speakers. [Relay](../../internal/protocol/voice_relay.go)
- The voice server can read voice and control traffic. For encrypted personal messages see [Friends](friends.md).
