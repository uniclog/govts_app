# Server startup and deployment

- Seed server name and channels from JSON or defaults only on first startup. Restore persisted IDs and the default channel on restart. [Bootstrap](../../apps/server/internal/server/persistent.go) · [Tests](../../apps/server/internal/server/persistent_test.go)
- Keep UDP voice, HTTPS media and file listeners distinct. Sono-Net requires the media HTTPS port. File transfers have their own port. [Runtime](../../apps/server/internal/server/runtime.go) · [Files](../../apps/server/internal/server/files.go)
- Preserve the ready/activate handshake. Bind listeners and prepare the database before signaling readiness. [Activation](../../apps/server/internal/server/deploy.go) · [Deployment](../../scripts/deploy-server.ps1)
- Route console commands through the same policy gate as remote administration. [Console](../../apps/server/internal/server/console_accounts.go) · [Admin](admin.md)
