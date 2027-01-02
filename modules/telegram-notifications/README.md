# Telegram Notifications

An independent Sonoryx server module. This directory is a standalone Go module:
copy it into its own repository without changing imports or adding the server
source. It uses only Go's standard library and Sonoryx module JSON ABI v2.

The module handles Telegram settings validation, message formatting, request
construction and Telegram response/retry classification. The server supplies
events and executes the module in a WASI sandbox; it brokers permitted HTTPS
requests and persists pending deliveries. The server has no Telegram adapter.

## Build and test

Requires Go 1.27.1 or later and PowerShell. From this repository's directory:

```powershell
go test ./...
powershell -NoProfile -File build.ps1
```

The build produces `dist/module.wasm` and
`dist/telegram-notifications-2.0.0.zip`. The ZIP contains exactly `manifest.json`
and `module.wasm`; no native executable is built. Publish the ZIP as a GitHub
Release asset, not the automatically generated source archive.

## Install and update

In the server owner's **Modules** panel, install the ZIP or its GitHub Release
URL. Create a bot with @BotFather, grant it permission to post in the target
channel, enter its token and channel ID, save settings, test, and enable.

The module requests only `participant.joined` and HTTPS access to
`api.telegram.org`. Messages are plain text. Placeholders are `{user}`, `{server}`
and `{time}` (UTC). Reconnect suppression and delivery queues belong to the host.

For a new release, change the code and manifest version, rebuild this repository
and choose **Update module** on the server. No server rebuild or restart is
needed while the module API remains v2. Compatible updates preserve settings;
new event/network permissions require enabling again. Pending old-version
events are cleared. Rejected updates keep the previous active version. An older
compatible ZIP can also be installed through Update to roll back.

## JSON command ABI

Each WASI invocation reads one JSON value from stdin, writes one JSON result to
stdout, then exits. No server Go imports are required. The server gives the
module no filesystem, environment variables or direct network sockets.

Input: `apiVersion: 2`, `action`, optional `settings` (string map), `event`,
or `response` (`status`, `body`, `networkError`). Supported actions:

- `probe`: verify ABI without credentials or network effects.
- `validate`: check settings without network effects.
- `deliver`: turn an event and settings into an HTTPS request.
- `test`: make a test notification using saved settings.
- `response`: classify the host's HTTP response.

Output: `apiVersion: 2`, `ok`, optional `error` (machine code),
`retryAfterSeconds`, `permanent`, or `request` (`method`, `url`, `headers`, `body`).
Only deliver/test may request HTTP. The host checks the destination against the
manifest and invokes response after the request. Error descriptions must never
contain tokens. Labels, fields and error messages in the manifest update with
the module independently of the server UI.
