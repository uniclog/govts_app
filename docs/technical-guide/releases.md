# Releases and checks

- Use the central version file. Check minimum server compatibility when changing wire behavior. Android uses its own app version. [Versions](../../version/version.json) · [Validation](../../internal/appversion/version.go)
- Preserve signed update manifests and verification of the final executable, including compressed downloads. [Updater](../../apps/desktop/internal/clientupdate/provider.go) · [Manifest](../../internal/updatemanifest/manifest.go)
- Run targeted Go tests for changed packages. For SDK changes use `task sdk:check`. [Tasks](../../Taskfile.yml)
- For shared UI run `npm --prefix apps/desktop/frontend run typecheck`, `npm --prefix apps/web run typecheck` and `npm --prefix apps/desktop/frontend test`.
- Follow repository build restrictions. Check [PR tests](../../.github/workflows/pr-tests.yml) and [release packaging](../../.github/workflows/release.yml).
