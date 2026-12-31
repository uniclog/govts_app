# Releases and checks

- All deployed servers stay on the latest release. Plan development and deployment tests for that release.
- Use the central version file. Check minimum server compatibility when changing wire behavior. Android uses its own app version. [Versions](../../version/version.json) · [Validation](../../internal/appversion/version.go)
- Preserve signed update manifests and verification of the downloaded executable. [Updater](../../apps/desktop/internal/clientupdate/provider.go) · [Manifest](../../internal/updatemanifest/manifest.go)
- Run targeted Go tests for changed packages. For SDK changes use `task sdk:check`. [Tasks](../../Taskfile.yml)
- For shared UI run `npm --prefix apps/desktop/frontend run typecheck`, `npm --prefix apps/web run typecheck` and `npm --prefix apps/desktop/frontend test`.
- Follow repository build restrictions. Check [PR tests](../../.github/workflows/pr-tests.yml) and [release packaging](../../.github/workflows/release.yml).
- Publish LocalVQE.dll and its signed manifest with the matching desktop release. Verify the filename, exact client version, size and digest before loading the module, including from cache. After the module loads, delete the cached modules of other client versions. [Packaging](../../.github/workflows/release.yml) · [Download](../../apps/desktop/internal/clientupdate/localvqe.go)
- Pack the Windows production client with UPX NRV before signing. Verify the packed EXE with UPX. Its size is not limited. [Packer](../../scripts/pack-desktop.ps1)
- Publish the signed NRV executable as SRX64.exe for automatic updates. Publish Sonoryx-standalone.exe separately for manual download with the standalone build tag, without UPX. Include both in SHA256SUMS. The standalone client checks for updates and links to the release for manual installation. [Release](../../.github/workflows/release.yml) · [Updater](../../apps/desktop/internal/clientupdate/service.go)
- Use the Wails resource object as the sole source of the Windows desktop manifest. Exclude MinGW's default manifest at link time for local and release builds. [GCC specs](../../build/windows/desktop.specs) · [Local builds](../../Taskfile.yml)
