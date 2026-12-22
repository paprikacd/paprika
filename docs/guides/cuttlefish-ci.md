# CI on Cuttlefish

Every GitHub Actions workflow in Paprika targets Cuttlefish self-hosted Linux workers (`runs-on: [self-hosted, cuttlefish, linux]`) running on Micropod rigs. There is no GitHub-hosted runner fallback (`ubuntu-*`).

## Worker requirements & speed design

- **Runner labels**: Use `[self-hosted, cuttlefish, linux]` without unsupported extra labels (`isolated`, `release-publishing`) or nonexistent GitHub runner groups. Cuttlefish's GHA planner (`runson.go`) routes these jobs natively onto online Micropod Linux workers (Apple Silicon `linux/arm64` rigs such as `Gamma-128GB.local`, `FPYW9WWTX7`, and `Gamma-64GB.local`, as well as any `linux/amd64` rigs) and automatically attaches an isolated or delegated Docker environment when jobs use `services:`, `docker`, `buildx`, or `kind`.
- **Native ARM64 + AMD64 execution**: Kind integration jobs (`cluster-integration`, `test-e2e`) select `kind-linux-arm64` or `kind-linux-amd64` dynamically using pinned SHA-256 checksums for both architectures, avoiding emulation overhead on Apple Silicon Micropod rigs while still publishing `linux/amd64` release/VKE images via Buildx.
- **Fast local caching**: Remote GitHub Actions cache uploads (`actions/setup-go` / `actions/setup-node` / `actions/cache`) are disabled on self-hosted runners so Cuttlefish's local NVMe `engine-gocache`, `shared-package-stores`, and `depproxy` serve Go and npm artifacts without post-job upload hangs, and `npm ci` runs with `--no-audit --no-fund --prefer-offline`.
- **PR isolation boundary**: Same-repo pull requests by owners, members, and collaborators run automatically; untrusted forks are blocked from scheduling onto self-hosted rigs, and the 11 portable verification jobs hold zero `secrets.*` references and read-only permissions.

## Connecting `paprikacd/paprika` to Cuttlefish

1. Ensure the Cuttlefish project exists (`cuttle projects create --org skunkworq --id paprika --name "Paprika"`).
2. Connect the Cuttlefish GitHub App to the `paprikacd` organization as an org admin:
   ```sh
   cuttle github install --org skunkworq --project paprika --open
   ```
3. Map the repository to the Cuttlefish project and verify installation token minting:
   ```sh
   cuttle github map --org skunkworq --project paprika --repo paprikacd/paprika --verify
   ```

## Status & Diagnostics

```sh
cuttle rig status
cuttle runners list
cuttle micropod status
cuttle run list --project paprika --limit 10
gh api repos/paprikacd/paprika/actions/runners --jq '.runners[].name'
```
