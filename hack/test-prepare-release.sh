#!/usr/bin/env bash
# Hermetic unit tests for hack/prepare-release.sh and hack/compose-release-body.sh.
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
prepare="${repo_root}/hack/prepare-release.sh"
compose="${repo_root}/hack/compose-release-body.sh"

tmp_dir="$(mktemp -d)"
trap 'rm -rf -- "${tmp_dir}"' EXIT

fail() {
  printf 'test-prepare-release: FAIL: %s\n' "$*" >&2
  exit 1
}

init_repo() {
  local dir="$1"
  mkdir -p "${dir}"
  git -C "${dir}" init -q -b master
  git -C "${dir}" config user.name "Paprika Test"
  git -C "${dir}" config user.email "test@paprika.example"
  printf 'init\n' >"${dir}/README.md"
  git -C "${dir}" add README.md
  git -C "${dir}" commit -q -m "chore: initial commit"
}

# --- Test 1: Pre-1.0 feature commits + off-branch security patch tag ---
repo1="${tmp_dir}/repo1"
init_repo "${repo1}"
git -C "${repo1}" tag -a v0.4.7 -m "v0.4.7"

# Create an off-branch security patch v0.4.8 (mirrors real paprika history)
git -C "${repo1}" checkout -q -b release/v0.4.8-security
printf 'patch\n' >>"${repo1}/README.md"
git -C "${repo1}" commit -q -am "fix(security): patch module CVE"
git -C "${repo1}" tag -a v0.4.8 -m "v0.4.8"

# Return to master and add scoped feature, fix, perf, docs, and filtered commits
git -C "${repo1}" checkout -q master
printf 'feat\n' >>"${repo1}/README.md"
git -C "${repo1}" commit -q -am "feat(insights): add differential profiling workbench"
printf 'fix\n' >>"${repo1}/README.md"
git -C "${repo1}" commit -q -am "fix(gateway): bound OpenCost window duration"
printf 'deps\n' >>"${repo1}/README.md"
git -C "${repo1}" commit -q -am "chore(deps): bump golang.org/x/text"
printf 'ci\n' >>"${repo1}/README.md"
git -C "${repo1}" commit -q -am "ci: cache go modules"

out1="$(bash "${prepare}" --repo "${repo1}" --json)"
python3 - "${out1}" <<'PY'
import json, sys
d = json.loads(sys.argv[1])
assert d["highest_tag"] == "v0.4.8", d
assert d["reachable_tag"] == "v0.4.7", d
assert d["off_branch_latest_tag"] is True, d
assert d["recommended_tag"] == "v0.5.0", d
assert d["excluded_commits"] == 2, d
assert len(d["groups"]["features"]) == 1, d
assert len(d["groups"]["fixes"]) == 1, d
PY

# Verify --write scaffolds docs/releases/v0.5.0.md and CHANGELOG.md cleanly
cat >"${repo1}/CHANGELOG.md" <<'EOF'
# Changelog

## [Unreleased]

## [0.4.8] - 2026-12-11

### Security

- Patched modules

[Unreleased]: https://github.com/paprikacd/paprika/compare/v0.4.8...HEAD
[0.4.8]: https://github.com/paprikacd/paprika/compare/v0.4.7...v0.4.8
EOF
bash "${prepare}" --repo "${repo1}" --write >/dev/null
[[ -f "${repo1}/docs/releases/v0.5.0.md" ]] || fail "missing scaffolded docs/releases/v0.5.0.md"
grep -Fq "feat(insights): add differential profiling workbench" "${repo1}/docs/releases/v0.5.0.md" || fail "missing feature in release highlights"
grep -Fq "## [0.5.0] -" "${repo1}/CHANGELOG.md" || fail "missing 0.5.0 section in CHANGELOG.md"
grep -Fq "[0.5.0]: https://github.com/paprikacd/paprika/compare/v0.4.8...v0.5.0" "${repo1}/CHANGELOG.md" || fail "missing 0.5.0 compare link"
if bash "${prepare}" --repo "${repo1}" --write >/dev/null 2>&1; then
  fail "second --write without --force should fail"
fi

# --- Test 2: Pre-1.0 fix-only recommends patch bump ---
repo2="${tmp_dir}/repo2"
init_repo "${repo2}"
git -C "${repo2}" tag v0.4.8
printf 'fix\n' >>"${repo2}/README.md"
git -C "${repo2}" commit -q -am "fix(security): harden TLS verification"
out2="$(bash "${prepare}" --repo "${repo2}" --json)"
python3 - "${out2}" <<'PY'
import json, sys
d = json.loads(sys.argv[1])
assert d["recommended_tag"] == "v0.4.9", d
assert len(d["groups"]["security"]) == 1, d
PY

# --- Test 3: Post-1.0 breaking change recommends major bump ---
repo3="${tmp_dir}/repo3"
init_repo "${repo3}"
git -C "${repo3}" tag v1.2.3
printf 'break\n' >>"${repo3}/README.md"
git -C "${repo3}" commit -q -am "feat(api)!: remove legacy v1alpha1 endpoint"
out3="$(bash "${prepare}" --repo "${repo3}" --json)"
python3 - "${out3}" <<'PY'
import json, sys
d = json.loads(sys.argv[1])
assert d["recommended_tag"] == "v2.0.0", d
assert len(d["groups"]["breaking"]) == 1, d
PY

# Refuses reusing or regressing below latest tag
if bash "${prepare}" --repo "${repo3}" --version v1.2.3 >/dev/null 2>&1; then
  fail "accepted existing tag v1.2.3"
fi
if bash "${prepare}" --repo "${repo3}" --version v1.2.2 >/dev/null 2>&1; then
  fail "accepted regressed tag v1.2.2"
fi

# --- Test 4: compose-release-body.sh injects highlights + digests once and stays idempotent ---
cat >"${tmp_dir}/draft.md" <<'EOF'
## 🌶️ Paprika 0.5.0

### 📦 Installation

```bash
curl -fsSL https://raw.githubusercontent.com/paprikacd/paprika/master/install.sh | PAPRIKA_VERSION=v0.5.0 sh
```

## Changelog
### ✨ Features
* abc1234 feat(insights): add differential profiling workbench

**Full Changelog**: https://github.com/paprikacd/paprika/compare/v0.4.8...v0.5.0
EOF

cat >"${tmp_dir}/highlights.md" <<'EOF'
# 🌶️ Paprika v0.5.0

### ✨ Highlights

- Live Pyroscope profiling and OpenCost interval allocations in Insights.
EOF

img="ghcr.io/paprikacd/paprika@sha256:1111111111111111111111111111111111111111111111111111111111111111"
chart="ghcr.io/paprikacd/charts/paprika@sha256:2222222222222222222222222222222222222222222222222222222222222222"

bash "${compose}" \
  --current-body-file "${tmp_dir}/draft.md" \
  --tag v0.5.0 \
  --image-digest "${img}" \
  --chart-digest "${chart}" \
  --highlights-file "${tmp_dir}/highlights.md" >"${tmp_dir}/final1.md"

grep -Fq "### ✨ Highlights" "${tmp_dir}/final1.md" || fail "missing injected highlights"
grep -Fq "### 🛡️ Verified Supply-Chain Artifacts" "${tmp_dir}/final1.md" || fail "missing supply-chain section"
grep -Fq "${img}" "${tmp_dir}/final1.md" || fail "missing image digest"
grep -Fq "oci://${chart}" "${tmp_dir}/final1.md" || fail "missing chart digest"
if grep -Fq "# 🌶️ Paprika v0.5.0" "${tmp_dir}/final1.md"; then
  fail "duplicate H1 heading was not stripped from highlights"
fi

# Re-running against final1.md must produce byte-for-byte identical output (idempotent)
bash "${compose}" \
  --current-body-file "${tmp_dir}/final1.md" \
  --tag v0.5.0 \
  --image-digest "${img}" \
  --chart-digest "${chart}" \
  --highlights-file "${tmp_dir}/highlights.md" >"${tmp_dir}/final2.md"

diff --unified "${tmp_dir}/final1.md" "${tmp_dir}/final2.md" || fail "compose-release-body is not idempotent"

# Verify ordering: Paprika heading < Highlights < Installation < Verified Supply-Chain Artifacts < Changelog < Full Changelog
python3 - "${tmp_dir}/final1.md" <<'PY'
import sys
body = open(sys.argv[1], encoding="utf-8").read()
markers = [
    "## 🌶️ Paprika 0.5.0",
    "### ✨ Highlights",
    "### 📦 Installation",
    "### 🛡️ Verified Supply-Chain Artifacts",
    "## Changelog",
    "**Full Changelog**:",
]
positions = [body.index(m) for m in markers]
assert positions == sorted(positions), f"unexpected section ordering: {positions}"
assert body.count("## Changelog") == 1, "changelog appeared more than once"
PY

printf 'prepare-release and compose-release-body tests passed.\n'
