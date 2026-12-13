---
name: paprika-release
description: Plan, prepare, validate, and verify Paprika semantic releases (SemVer calculation, Conventional Commits changelog & curated release highlights, release contract checks, tag-driven GoReleaser/OCI Helm verification, and safe failure recovery). Use whenever asked to cut a release, determine the next version, draft release notes or CHANGELOG.md, or troubleshoot the release pipeline.
---

# Paprika Agentic Release Procedure

This skill governs how AI agents prepare, validate, and verify releases of Paprika (`paprikacd/paprika`).

## Non-Negotiable Safety Invariants

1. **Tag-driven publishing only** — NEVER manually `docker push`, `helm push`, or create a public GitHub Release for a version tag. `.github/workflows/release.yml` is the sole publisher of release artifacts.
2. **Strict immutability** — NEVER delete, force-push, or overwrite an existing public Git tag, public GitHub Release, or published OCI Helm chart version. If a published release has a defect, ship `vX.Y.(Z+1)`.
3. **Explicit human approval gate before tagging** — NEVER run `git tag` + `git push origin vX.Y.Z` without explicit confirmation from the user in the current turn specifying the exact target tag and commit SHA.
4. **Factual release notes only** — Every item in `docs/releases/vX.Y.Z.md` and `CHANGELOG.md` MUST trace directly to commits in `git log <base>..HEAD`. Never invent features, benchmarks, CVE numbers, or upgrade steps.
5. **Monotonic SemVer across all branches** — Always respect the highest existing SemVer tag in the repository (even if tagged on an off-branch security patch such as `v0.4.8`), never reusing or regressing below it.

## Semantic Versioning Rules

- **Pre-1.0 (`v0.y.z`)**:
  - Breaking change (`!:` or `BREAKING CHANGE:` footer) → bump `MINOR` (`v0.(y+1).0`) and document migration steps clearly in **Upgrade Notes**.
  - Any `feat:` / `feat(<scope>):` commit → bump `MINOR` (`v0.(y+1).0`).
  - Only `fix:`, `security:`, `perf:`, `refactor:`, `docs:` commits → bump `PATCH` (`v0.y.(z+1)`).
- **Post-1.0 (`v1.0.0+`)**:
  - Breaking change → bump `MAJOR` (`v(x+1).0.0`).
  - Feature → bump `MINOR` (`vx.(y+1).0`).
  - Fix / security / perf → bump `PATCH` (`vx.y.(z+1)`).

## Step-by-Step Agent Workflow

### Phase 1 — Inspect Repository & CI State (Read-Only)

Run these commands before proposing any version:

```sh
git fetch --tags origin
git status --short --branch
bash hack/prepare-release.sh --json
gh run list --branch master --workflow ci.yml --limit 5
```

Check every field in the JSON output from `hack/prepare-release.sh --json`:
- `branch`: must be `master` (unless cutting a deliberate off-branch security patch on `release/vX.Y.Z-security`).
- `clean_tree`: must be `true` before tagging.
- `highest_tag`, `reachable_tag`, and `off_branch_latest_tag`: note if the latest tag came from a security branch so the commit summary covers `reachable_tag..HEAD` while the new tag increments from `highest_tag`.
- `recommended_tag` and `bump_reason`: verify against the commits in `groups`.
- Confirm the latest `ci.yml` run for `head_sha` succeeded (all required jobs green).

### Phase 2 — Audit Upgrade Impact

Before drafting notes, inspect whether commits since `reachable_tag` changed any upgrade-sensitive surfaces:

```sh
git diff --stat <reachable_tag>..HEAD -- api/ charts/chart/ deploy/ cmd/
```

Flag any of the following in **Upgrade Notes**:
- New or modified CRDs (`api/`, `charts/chart/templates/crd/`) — remind operators about CRD upgrade behavior (`crd.enable` / `helm.sh/resource-policy: keep`).
- Renamed or added CLI/server flags (`cmd/`).
- Changed Helm chart values or deployment defaults (`charts/chart/values.yaml`).
- New OAuth scopes or RBAC permissions (`charts/chart/templates/rbac/`).

### Phase 3 — Prepare Curated Release Notes & `CHANGELOG.md`

When asked to prepare the release commit/PR:

1. Create a preparation branch (for example, `chore/prepare-vX.Y.Z`):
   ```sh
   git checkout -b chore/prepare-vX.Y.Z
   bash hack/prepare-release.sh --write
   ```
2. Polish `docs/releases/vX.Y.Z.md`:
   - Replace the placeholder comment under `### ✨ Highlights` with a crisp, scannable executive summary and thematic subsections (with clean icons/emojis) explaining the highest-impact user changes (referencing real PR numbers or commits).
   - Keep `### 🧭 Upgrade Notes` accurate and concrete (remove boilerplate lines that do not apply; add CRD/flag/Helm notes discovered in Phase 2).
   - Do **not** include an Installation block or Supply-Chain table — `.goreleaser.yaml` and `hack/compose-release-body.sh` inject those automatically with verified digests.
3. Polish the newly prepended `## [X.Y.Z]` section in `CHANGELOG.md` so entries are readable and deduplicated against `[Unreleased]` (clear moved entries from `[Unreleased]`).
4. Run full local preflight checks (Phase 4) and open a PR to `master`. Wait for CI to pass and merge before tagging.

### Phase 4 — Preflight Verification Gates

Run every check locally against the candidate `master` commit:

```sh
task release:check
go build ./...
go vet ./internal/... ./cmd/...
```

If `charts/chart/` changed since the last release, also run:

```sh
task chart:validate
```

Every check must exit 0:
- `hack/test-cli-release-contract.sh` (verifies `.goreleaser.yaml`, `Dockerfile.goreleaser`, anti-duplicate header, scoped Conventional Commit filters, and `dist/install.yaml`)
- `hack/test-find-github-release.sh`
- `hack/test-verify-release-archives.sh`
- `hack/test-prepare-release.sh` (verifies SemVer calculation and `compose-release-body.sh` digest/highlights composition)
- `helm lint charts/chart/`

### Phase 5 — Human Confirmation Gate (Mandatory)

STOP and present a concise release brief to the user before creating or pushing any tag:

- **Target tag**: `vX.Y.Z`
- **Commit SHA**: `<full-sha>` on `master` (CI run URL/status)
- **Previous tag / commit range**: `<highest_tag>` (commits from `<base_ref>..HEAD`)
- **SemVer rationale**: why major/minor/patch was chosen
- **Curated highlights**: summary of `docs/releases/vX.Y.Z.md`
- **Exact tag command**:
  ```sh
  git tag -a vX.Y.Z -m "Release vX.Y.Z" && git push origin vX.Y.Z
  ```

Wait for explicit user approval before running the tag/push command.

### Phase 6 — Monitor & Post-Release Verification

After the tag is pushed:

1. Watch the release workflow until completion:
   ```sh
   gh run list --workflow release.yml --limit 3
   gh run watch <run-id> --exit-status
   ```
2. Verify the published GitHub Release:
   ```sh
   gh release view vX.Y.Z --json isDraft,isLatest,tagName,assets,body
   ```
   Confirm:
   - `isDraft` is `false` and `isLatest` is `true` (unless an older maintenance branch patch).
   - Exactly **9 assets** exist: 4 CLI `.tar.gz` archives (`darwin`/`linux` × `amd64`/`arm64`), 4 matching `.sbom.spdx.json` files, and `checksums.txt`.
   - The release body contains `### 🛡️ Verified Supply-Chain Artifacts` with immutable `ghcr.io/paprikacd/paprika@sha256:...` and `oci://ghcr.io/paprikacd/charts/paprika@sha256:...` references, curated highlights (if `docs/releases/vX.Y.Z.md` existed), and exactly one `## Changelog` section.
3. Verify external pullability of the Helm chart (in a temp directory):
   ```sh
   tmp="$(mktemp -d)" && helm pull oci://ghcr.io/paprikacd/charts/paprika --version X.Y.Z --destination "$tmp" && rm -rf "$tmp"
   ```
4. Report the published release URL, verified image digest, verified OCI chart digest, and workflow run ID back to the user.

## Troubleshooting Release Failures

| Symptom | Root Cause | Safe Resolution |
| --- | --- | --- |
| `preflight` fails: `existing draft is not empty` | A prior run uploaded partial assets before failing | Delete the **draft** release (`draft: true` only) via GitHub UI or `gh release delete vX.Y.Z` (verify `isDraft: true` first!), fix the issue, and re-run the workflow. |
| `preflight` fails: `release vX.Y.Z already exists publicly` | Tag was already published | Never overwrite. Prepare `vX.Y.(Z+1)` instead. |
| `preflight` or `helm` fails: `chart X.Y.Z already exists with different substantive contents` | Another workflow pushed a different chart at the same version | Do not overwrite. Cut the next SemVer version (`vX.Y.(Z+1)`). |
| `artifacts` fails Go toolchain mismatch | `go.mod` toolchain exceeds `setup-go` version in `.github/workflows/release.yml` | Update `go-version` in `.github/workflows/release.yml` via PR to `master` before tagging. |
| `verify-publish` fails entrypoint/binary check | `Dockerfile.goreleaser` or build flags drifted | Run `task release:check` locally, fix via PR to `master`, delete draft if created, and re-tag a new version if already public. |
