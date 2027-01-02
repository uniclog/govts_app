# Client boundaries

- Applications use `sdk.Client` and its feature packages. Keep internal types out of public APIs. [SDK](../../sdk/client.go) · [Import rule](../../sdk/core_imports_test.go) · [Go API](../go-sdk.md)
- Keep connection lifecycle and shared behavior in the core. Platform adapters own devices and UI. [Core](../../internal/clientcore/app.go) · [Device API](../../sdk/device/device.go)
- Desktop uses Wails. The gateway hosts SDK sessions. Shared chat components use `@client/api` and `@client/locale`. Check both clients after changing either interface. [Desktop](../../apps/desktop/frontend/vite.config.ts) · [Web](../../apps/web/vite.config.ts)
- Keep the desktop and web theme palettes, font definitions and workspace width calculations in [apps/shared-ui](../../apps/shared-ui/).
- Show the centered Sonoryx icon until the first client snapshot succeeds or fails. Let the main interface render beneath it, then hold the logo for 320 ms and fade it out over 180 ms. Respect the motion preference. [Startup](../../apps/desktop/frontend/index.html) · [Client state](../../apps/desktop/frontend/src/App.tsx)
- Keep Russian, English and Kyrgyz catalogs aligned. [Locales](../../apps/desktop/frontend/src/locales/index.ts)
- Keep mobile bindings compatible with gomobile. Preserve JSON models and listener callbacks. [Mobile API](../../sdk/mobile/client.go) · [Android SDK](../android-sdk.md) · [Android app](android.md)
