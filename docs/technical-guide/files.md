# File transfers

- Obtain session credentials over protected UDP. Transfer bytes over separate HTTPS. Recheck access for the current channel or direct conversation. [Access](../../apps/server/internal/voice/files.go) · [Server](../../apps/server/internal/filetransfer/server.go)
- Keep one writer per upload. Verify offset and checksum, sync bytes, then commit the checkpoint. Reconcile offsets before retries. [Checkpoints](../../apps/server/internal/persist/files.go)
- Resume with one range and a matching ETag. Validate the range, size and digest before completing a download. [Client](../../internal/fileclient/client.go) · [Queue](../../internal/filequeue/queue.go)
- Keep Friends transfers encrypted and separate from server chat attachments. The web gateway must match the declared byte count to successful sequential writes before sealing the file. Discard incomplete uploads. [Friends files](../../sdk/network/friends/files.go) · [Sealing](../../internal/fileseal/fileseal.go)
- Recheck file rights and quotas for the account. Preserve policy revision checks on admin edits. [Policy](../../apps/server/internal/filetransfer/admin.go) · [Network access](../../apps/server/internal/server/network_files.go)
