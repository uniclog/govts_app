# Sono-Net nodes

- Keep networking opt-in. Discovery attaches accounts, mailbox stores ciphertext and bootstrap introduces peers. Keep private network roots consistent across nodes. [Roles](../network.md) · [Runtime](../../apps/server/internal/server/runtime.go)
- Distinguish an observed address from confirmed reachability. Respect node identity and record expiry. [Peers](../../internal/network/node/known.go) · [Limits](../../internal/network/limits.go)
- Search trees first, then use bounded neighbor search. Share concurrent searches and prefer newer records. [Search](../../internal/network/node/search.go) · [Routing](../../internal/network/node/put.go)
- Keep network blocks separate from voice bans. Persist blocks and restrict the panel to local addresses. [Blocks](../../internal/network/node/blocks.go) · [Panel](../../internal/network/panel/panel.go)
- Share one survey schedule across viewers. Use one minute by default, five minutes of faster observation on request, or manual refresh. Opening a stream and filtering use cached data. [Controls](../../internal/network/panel/control.go)
- Request client details only in signed panel surveys from configured roots. Send bounded changes with the encrypted report, replay missing batches and keep the latest 1,000 session transitions in memory. Report an active mailbox only while its ticket is valid and the published record selects this server. Missing reports mean unknown presence. [Wire](../../internal/network/report.go) · [Directory](../../internal/network/node/clients.go)
- Resume a missing directory from that server's last received session sequence. Commit only entries that fit the signed report. Use panel receipt time for history and the node's clock for the event label. [Recovery](../../internal/network/panel/clients.go) · [Panel](../../internal/network/panel/web/panel.js)
- Compute rates from each server's last reply. Suppress link transitions when a shortened report might have omitted the connection. [Metrics](../../internal/network/panel/panel.go)
- For client behavior see [Registration](friends.md) and [Delivery](delivery.md).
