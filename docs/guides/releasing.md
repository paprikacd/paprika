# Release and versioning guide

Paprika releases are strictly **tag-driven, immutable, and supply-chain verified**. Pushing a semantic version tag (`vX.Y.Z`) runs the automated release workflow (`.github/workflows/release.yml`), which builds cross-platform CLI binaries, generates SPDX SBOMs and SHA-256 checksums, publishes the `linux/amd64` container image and OCI Helm chart, verifies every artifact and immutable digest, and publishes the GitHub Release atomically.

<Important title="Never hand-push release artifacts">
Do not push container images or Helm charts manually under a release version tag (`vX.Y.Z` / `X.Y.Z`). Let `.github/workflows/release.yml` build, verify, and publish all artifacts from one tagged commit so CLI binaries, server images, Helm charts, checksums, and SBOMs stay cryptographically tied to the same revision.
</Important>

## Semantic Versioning Policy

Paprika adheres to [Semantic Versioning 2.0.0](https://semver.org/) using `vMAJOR.MINOR.PATCH` Git tags (for example, `v0.5.0`):

| Version Phase | Change Type | Version Bump | Examples |
| --- | --- | --- | --- |
| **Pre-1.0 (`0.y.z`)** | Breaking API, CRD, or Helm value change (`!:` / `BREAKING CHANGE:`) | **Minor** (`0.(y+1).0`) | Renaming a CRD field or changing required Helm values |
| **Pre-1.0 (`0.y.z`)** | New user-facing feature (`feat:` / `feat(scope):`) | **Minor** (`0.(y+1).0`) | New Insights workbench, MCP tool, or ObservabilityProvider adapter |
| **Pre-1.0 (`0.y.z`)** | Bug fix, security patch, performance or docs update (`fix:`, `security:`, `perf:`) | **Patch** (`0.y.(z+1)`) | Security module update, controller race fix, chart rendering fix |
| **Stable (`>= 1.0.0`)** | Breaking change (`!:` / `BREAKING CHANGE:`) | **Major** (`(x+1).0.0`) | Removing deprecated CRD version or CLI command |
| **Stable (`>= 1.0.0`)** | Backward-compatible feature (`feat:`) | **Minor** (`x.(y+1).0`) | Adding optional CRD field or new chart plugin |
| **Stable (`>= 1.0.0`)** | Backward-compatible fix or security update (`fix:`, `security:`, `perf:`) | **Patch** (`x.y.(z+1)`) | Bug fix, dependency CVE patch |

### Build Identity Stamping

Every release binary and container image stamps version metadata at link time via `-X github.com/benebsworth/paprika/internal/version.{Version,Commit,Date}`:

- **CLI**: `paprika version` prints both client and connected server version.
- **Server / Operator**: `/manager --version`, `GetSystemStatus.server_*`, `paprika status`, Prometheus metric `paprika_build_info{...}`, and MCP `serverInfo.version`.
- **CI development images**: `master` builds stamp `0.0.0-dev+sha.<commit>` and never collide with tagged releases.

### Helm Chart & CRD Immutability

- Every `vX.Y.Z` release packages `charts/chart` with `--version X.Y.Z --app-version X.Y.Z` and publishes it to `oci://ghcr.io/paprikacd/charts/paprika:X.Y.Z`.
- Both `.github/workflows/release.yml` and `.github/workflows/helm-publish.yml` pull any existing chart at the target version and compare substantive contents via `hack/compare-helm-chart.sh`. Identical content is reused; differing content aborts the workflow rather than overwriting an immutable version.
- CRD changes require regenerating manifests (`make manifests && task chart:crds`) and verifying `task chart:validate` before tagging.

## Conventional Commits & Release Notes

Both GoReleaser (`.goreleaser.yaml`) and GitHub's native release notes configuration (`.github/release.yml`) classify scoped and unscoped [Conventional Commits](https://www.conventionalcommits.org/):

| Commit Prefix | Release Notes Section | Included in Changelog |
| --- | --- | --- |
| `<type>!:` or `BREAKING CHANGE:` footer | **💥 Breaking Changes** | Yes |
| `security:` or `fix(security):` | **🔒 Security** | Yes |
| `feat:` or `feat(<scope>):` | **✨ Features** | Yes |
| `fix:` or `fix(<scope>):` | **🐛 Bug Fixes** | Yes |
| `perf:` or `perf(<scope>):` | **⚡ Performance** | Yes |
| `refactor:` or `refactor(<scope>):` | **♻️ Refactoring** | Yes |
| `docs:` or `docs(<scope>):` | **📚 Documentation** | Yes |
| `chore(deps):`, `chore(release):`, `ci:`, `test:`, `style:`, merge commits, `[skip ci]` | Filtered out | No |

### Curated Highlights & Immutable Digest Stamping

Auto-generated commit logs alone rarely explain upgrade impact. Paprika combines three layers cleanly into each published GitHub Release without duplicating `## Changelog`:

1. **Curated highlights (`docs/releases/vX.Y.Z.md`)** — Optional Markdown file checked into the repository before tagging. When present, `verify-publish` injects its **✨ Highlights** and **🧭 Upgrade Notes** directly below the release title.
2. **🛡️ Verified Supply-Chain Artifacts** — Immediately before flipping `draft: false`, `verify-publish` runs `hack/compose-release-body.sh` to stamp the exact verified `ghcr.io/paprikacd/paprika@sha256:...` image digest, `oci://ghcr.io/paprikacd/charts/paprika@sha256:...` chart digest, `checksums.txt` audit command, and SPDX 2.3 SBOM filenames.
3. **Categorized Changelog** — Generated once by GoReleaser from the tagged commit range, followed by the GitHub `compare` link.

## Cutting a Release

<Steps>
  <Step title="Verify a clean master branch and green CI">
    Ensure `master` is up to date with `origin/master`, all CI checks pass on `HEAD`, and your local tags are current (`git fetch --tags`).
  </Step>
  <Step title="Inspect commits and compute the recommended SemVer bump">
    Run `task release:prepare` (safe dry-run by default) to inspect commits since the last tag, detect off-branch patch tags, and view the recommended next SemVer tag. Pass `-- --json` when automating from a script or AI agent.
  </Step>
  <Step title="Draft curated highlights and update CHANGELOG.md">
    Run `task release:prepare -- --write` to scaffold `docs/releases/vX.Y.Z.md` and prepend the new version section to `CHANGELOG.md`. Edit the **Highlights** and **Upgrade Notes** for clarity, then open and merge a small preparation PR to `master`.
  </Step>
  <Step title="Run preflight release contract checks">
    Run `task release:check` on the merged `master` commit to verify `.goreleaser.yaml`, GitHub release lookup logic, archive checks, `prepare-release.sh` tests, and `helm lint charts/chart/`.
  </Step>
  <Step title="Create and push the annotated release tag">
    Create an annotated tag on the verified `master` commit and push only that tag:

    ```sh
    git tag -a vX.Y.Z -m "Release vX.Y.Z"
    git push origin vX.Y.Z
    ```
  </Step>
  <Step title="Monitor workflow jobs and verify published artifacts">
    Watch `.github/workflows/release.yml` through all four jobs (`preflight` → `artifacts` → `helm` → `verify-publish`), then verify the published release notes, assets, container digest, and OCI Helm chart.
  </Step>
</Steps>

<Tabs>
  <Tab title="Dry-run preview">
```sh
git fetch --tags
task release:prepare
# Machine-readable JSON output (used by scripts and AI agents):
task release:prepare -- --json
```
  </Tab>
  <Tab title="Scaffold highlights & changelog">
```sh
task release:prepare -- --write
# Edit docs/releases/vX.Y.Z.md and CHANGELOG.md, commit to a branch, and merge via PR
task release:check
```
  </Tab>
  <Tab title="Tag & verify">
```sh
git tag -a vX.Y.Z -m "Release vX.Y.Z"
git push origin vX.Y.Z
gh run list --workflow release.yml --limit 3
gh release view vX.Y.Z
```
  </Tab>
</Tabs>

## Automated Pipeline Stages

`.github/workflows/release.yml` runs four sequential verification stages before any user sees a public release:

| Stage | Job | Guarantees Enforced |
| --- | --- | --- |
| **1. Preflight** | `preflight` | Validates exact `vMAJOR.MINOR.PATCH` tag format, refuses to touch any existing public release or non-empty draft, packages `charts/chart`, and verifies any pre-existing OCI chart at that version matches byte-for-byte. |
| **2. Artifacts** | `artifacts` | Runs GoReleaser (`v2.16.0`) with `syft` to build darwin/linux `amd64`/`arm64` CLI tarballs, SPDX 2.3 SBOMs, `checksums.txt`, and the `linux/amd64` server image (`Dockerfile.goreleaser`) into a **draft** GitHub Release; captures the immutable image `@sha256:` digest and verifies its `org.opencontainers.image.revision` label equals `GITHUB_SHA`. |
| **3. Helm Chart** | `helm` | Publishes (or reuses verified identical) `oci://ghcr.io/paprikacd/charts/paprika:X.Y.Z`, captures its immutable `@sha256:` digest, and verifies the digest-addressed chart matches local `charts/chart`. |
| **4. Verify & Publish** | `verify-publish` | Downloads all 9 draft assets, runs `sha256sum --check checksums.txt`, verifies binary formats/architectures (`hack/verify-release-archives.sh`), smoke-tests `./paprika version` and `/manager --version` inside the digest-addressed container, verifies `/charts` is bundled without `git`, stamps curated highlights and verified `@sha256:` digests via `hack/compose-release-body.sh`, and flips `draft: false` atomically. |

## Off-Branch Security Patch Releases

When shipping an urgent security patch from a previous tag (for example, `release/v0.4.8-security` branched from `v0.4.7`), cherry-pick or commit the minimal fix on the release branch and tag `v0.4.8` there.

<Callout type="note" title="Returning to master after an off-branch patch">
`hack/prepare-release.sh` tracks both the **highest SemVer tag across all branches** and the **most recent tag reachable from `HEAD`**. It automatically recommends a strictly higher tag (for example, `v0.5.0` after off-branch `v0.4.8`) while enumerating commits from the reachable merge base (`v0.4.7..HEAD`), preventing accidental tag collisions.
</Callout>

## Failure Recovery

- **Failed before assets were uploaded (empty draft)**: Fix the root cause (or retry transient runner errors) and re-run the workflow. Both `preflight` and GoReleaser (`use_existing_draft: true`) safely resume an empty draft.
- **Failed after partial asset upload (non-empty draft)**: `preflight` intentionally halts so mismatched binaries are never mixed. Delete the **draft** release in the GitHub UI, verify no conflicting OCI chart exists, and re-run.
- **Already published (`draft: false`)**: Never delete, re-tag, or mutate a public release. Ship a follow-up patch release (`vX.Y.(Z+1)`) with the fix instead.

## AI-Assisted Releases

AI coding agents (Codex, Claude Code, Antigravity) assisting with version analysis, release notes drafting, contract validation, or post-release verification must follow the repository's dedicated release skill at [`.agents/skills/paprika-release/SKILL.md`](https://github.com/paprikacd/paprika/blob/master/.agents/skills/paprika-release/SKILL.md). Agents may prepare notes, run `task release:prepare`, and execute `task release:check`, but **must always obtain explicit human approval before pushing a public release tag**.
