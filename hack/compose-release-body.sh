#!/usr/bin/env bash
# Compose the final published GitHub Release body by injecting optional curated
# release highlights (docs/releases/<tag>.md) and verified immutable supply-chain
# artifact digests (server image + OCI Helm chart) without duplicating sections.
set -euo pipefail

usage() {
  cat >&2 <<'EOF'
usage: compose-release-body.sh \
  --current-body-file PATH \
  --tag vX.Y.Z \
  --image-digest ghcr.io/paprikacd/paprika@sha256:... \
  --chart-digest ghcr.io/paprikacd/charts/paprika@sha256:... \
  [--highlights-file PATH]
EOF
  exit 2
}

current_body_file=""
tag=""
image_digest=""
chart_digest=""
highlights_file=""

while [[ $# -gt 0 ]]; do
  case "$1" in
    --current-body-file) current_body_file="${2:-}"; shift 2 ;;
    --tag) tag="${2:-}"; shift 2 ;;
    --image-digest) image_digest="${2:-}"; shift 2 ;;
    --chart-digest) chart_digest="${2:-}"; shift 2 ;;
    --highlights-file) highlights_file="${2:-}"; shift 2 ;;
    -h|--help) usage ;;
    *) printf 'compose-release-body: unknown option: %s\n' "$1" >&2; usage ;;
  esac
done

[[ -n "${current_body_file}" && -f "${current_body_file}" ]] || { printf 'compose-release-body: --current-body-file missing\n' >&2; exit 2; }
[[ "${tag}" =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]] || { printf 'compose-release-body: invalid --tag %q\n' "${tag}" >&2; exit 2; }
[[ "${image_digest}" =~ ^ghcr\.io/paprikacd/paprika@sha256:[0-9a-f]{64}$ ]] || { printf 'compose-release-body: invalid --image-digest %q\n' "${image_digest}" >&2; exit 2; }
[[ "${chart_digest}" =~ ^ghcr\.io/paprikacd/charts/paprika@sha256:[0-9a-f]{64}$ ]] || { printf 'compose-release-body: invalid --chart-digest %q\n' "${chart_digest}" >&2; exit 2; }
if [[ -n "${highlights_file}" && ! -f "${highlights_file}" ]]; then
  printf 'compose-release-body: --highlights-file not found: %s\n' "${highlights_file}" >&2
  exit 2
fi

python3 - "${current_body_file}" "${tag}" "${image_digest}" "${chart_digest}" "${highlights_file}" <<'PY'
import re
import sys

body_path, tag, image_digest, chart_digest, highlights_path = sys.argv[1:6]
version = tag[1:]

body = open(body_path, encoding="utf-8").read().replace("\r\n", "\n").strip()

# Strip any previously injected blocks so reruns remain idempotent.
body = re.sub(
    r"\n*<!-- paprika-release-highlights:start -->.*?<!-- paprika-release-highlights:end -->\n*",
    "\n\n",
    body,
    flags=re.S,
).strip()
body = re.sub(
    r"\n*<!-- paprika-supply-chain:start -->.*?<!-- paprika-supply-chain:end -->\n*",
    "\n\n",
    body,
    flags=re.S,
).strip()

highlights_block = ""
if highlights_path:
    raw_highlights = open(highlights_path, encoding="utf-8").read().replace("\r\n", "\n").strip()
    # Drop a leading H1/H2 title if it duplicates "## [icon] Paprika <version>".
    lines = raw_highlights.splitlines()
    if lines and re.match(r"^#{1,2}\s+(?:[^\w\s]+\s+)?(?:Paprika\s+)?v?" + re.escape(version) + r"\b", lines[0], re.I):
        lines = lines[1:]
        while lines and not lines[0].strip():
            lines = lines[1:]
    cleaned = "\n".join(lines).strip()
    if cleaned:
        highlights_block = (
            "<!-- paprika-release-highlights:start -->\n"
            + cleaned
            + "\n<!-- paprika-release-highlights:end -->"
        )

artifacts_block = "\n".join(
    [
        "<!-- paprika-supply-chain:start -->",
        "### 🛡️ Verified Supply-Chain Artifacts",
        "",
        "| Artifact | Verified Reference |",
        "| --- | --- |",
        f"| Server container (`linux/amd64`) | `{image_digest}` |",
        f"| Helm OCI chart | `oci://{chart_digest}` |",
        f"| CLI checksums | [`checksums.txt`](https://github.com/paprikacd/paprika/releases/download/{tag}/checksums.txt) |",
        f"| CLI SBOMs (SPDX 2.3) | `paprika_{version}_<os>_<arch>.tar.gz.sbom.spdx.json` |",
        "",
        "```bash",
        "# Verify CLI archive checksums after download",
        f"curl -fsSLO https://github.com/paprikacd/paprika/releases/download/{tag}/checksums.txt",
        "sha256sum --ignore-missing --check checksums.txt",
        "```",
        "<!-- paprika-supply-chain:end -->",
    ]
)

# Insert highlights immediately after the top "## [icon] Paprika <version>" heading (or at the top).
if highlights_block:
    heading_re = re.compile(r"^(##\s+(?:[^\w\s]+\s+)?Paprika\s+[^\n]+)\n*", re.M)
    if heading_re.search(body):
        body = heading_re.sub(lambda m: f"{m.group(1)}\n\n{highlights_block}\n\n", body, count=1)
    else:
        body = f"## 🌶️ Paprika {version}\n\n{highlights_block}\n\n{body}".strip()

# Insert verified artifacts immediately before "## Changelog" (or before Full Changelog / end).
changelog_re = re.compile(r"\n+(##\s+Changelog\b)", re.M)
full_changelog_re = re.compile(r"\n+(\*\*Full Changelog\*\*:)", re.M)
if changelog_re.search(body):
    body = changelog_re.sub(lambda m: f"\n\n{artifacts_block}\n\n{m.group(1)}", body, count=1)
elif full_changelog_re.search(body):
    body = full_changelog_re.sub(lambda m: f"\n\n{artifacts_block}\n\n{m.group(1)}", body, count=1)
else:
    body = f"{body}\n\n{artifacts_block}".strip()

# Collapse excessive blank lines while keeping tidy Markdown spacing.
body = re.sub(r"\n{3,}", "\n\n", body).strip() + "\n"
sys.stdout.write(body)
PY
