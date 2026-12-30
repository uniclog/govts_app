# Sono-Net nodes

- Keep networking opt-in. Discovery attaches accounts, mailbox stores ciphertext and bootstrap introduces peers. Keep private network roots consistent across nodes. [Roles](../network.md) · [Runtime](../../apps/server/internal/server/runtime.go)
- Distinguish an observed address from confirmed reachability. Respect node identity and record expiry. [Peers](../../internal/network/node/known.go) · [Limits](../../internal/network/limits.go)
- Search trees first, then use bounded neighbor search. Share concurrent searches and prefer newer records. [Search](../../internal/network/node/search.go) · [Routing](../../internal/network/node/put.go)
- Keep network blocks separate from voice bans. Persist blocks and restrict the panel to local addresses. [Blocks](../../internal/network/node/blocks.go) · [Panel](../../internal/network/panel/panel.go)
- For client behavior see [Registration](friends.md) and [Delivery](delivery.md).
