#!/usr/bin/env bash
# Inspect git history since the previous release tag, classify Conventional
# Commits, recommend the next SemVer version, and optionally scaffold curated
# release highlights (docs/releases/<tag>.md) and prepend CHANGELOG.md.
#
# Defaults to dry-run (read-only). Pass --write to write files locally.
set -euo pipefail

usage() {
  cat >&2 <<'EOF'
usage: prepare-release.sh [options]

Options:
  --from TAG         Override the base git ref used to enumerate commits
  --version vX.Y.Z   Override the target release tag instead of auto-recommending
  --write            Scaffold docs/releases/<tag>.md and prepend CHANGELOG.md
  --force            Overwrite docs/releases/<tag>.md if it already exists (with --write)
  --json             Emit structured JSON summary (for CI and AI agents)
  --repo DIR         Operate on git repository DIR (default: repo root)
  -h, --help         Show this help
EOF
  exit 2
}

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
from_ref=""
override_version=""
do_write=0
do_force=0
json_output=0

while [[ $# -gt 0 ]]; do
  case "$1" in
    --from) from_ref="${2:-}"; shift 2 ;;
    --version) override_version="${2:-}"; shift 2 ;;
    --write) do_write=1; shift ;;
    --force) do_force=1; shift ;;
    --json) json_output=1; shift ;;
    --repo) repo_root="${2:-}"; shift 2 ;;
    -h|--help) usage ;;
    *) printf 'prepare-release: unknown option: %s\n' "$1" >&2; usage ;;
  esac
done

python3 - "${repo_root}" "${from_ref}" "${override_version}" "${do_write}" "${do_force}" "${json_output}" <<'PY'
import datetime
import json
import os
import re
import subprocess
import sys

repo_root, from_ref, override_version, do_write_s, do_force_s, json_out_s = sys.argv[1:7]
do_write = do_write_s == "1"
do_force = do_force_s == "1"
json_out = json_out_s == "1"

SEMVER_RE = re.compile(r"^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$")

def git(*args, check=True):
    proc = subprocess.run(
        ["git", "-C", repo_root, *args],
        text=True,
        capture_output=True,
    )
    if check and proc.returncode != 0:
        sys.stderr.write(f"prepare-release: git {' '.join(args)} failed: {proc.stderr.strip()}\n")
        sys.exit(1)
    return proc.stdout.rstrip("\r\n"), proc.returncode

def parse_semver(tag):
    m = SEMVER_RE.match(tag)
    if not m:
        return None
    return tuple(int(part) for part in m.groups())

tags_raw, _ = git("tag", "--list", "v[0-9]*.[0-9]*.[0-9]*")
all_semver_tags = sorted(
    [t for t in tags_raw.splitlines() if SEMVER_RE.match(t)],
    key=parse_semver,
    reverse=True,
)
highest_tag = all_semver_tags[0] if all_semver_tags else None

merged_tags_raw, _ = git("tag", "--merged", "HEAD", "--list", "v[0-9]*.[0-9]*.[0-9]*")
merged_semver_tags = sorted(
    [t for t in merged_tags_raw.splitlines() if SEMVER_RE.match(t)],
    key=parse_semver,
    reverse=True,
)
reachable_tag = merged_semver_tags[0] if merged_semver_tags else None

base_ref = from_ref or reachable_tag or highest_tag
if from_ref:
    _, rc = git("rev-parse", "--verify", f"{from_ref}^{{commit}}", check=False)
    if rc != 0:
        sys.stderr.write(f"prepare-release: base ref {from_ref!r} not found\n")
        sys.exit(2)

head_sha, _ = git("rev-parse", "HEAD")
head_short, _ = git("rev-parse", "--short", "HEAD")
branch, _ = git("rev-parse", "--abbrev-ref", "HEAD")
status_porcelain, _ = git("status", "--porcelain")
clean_tree = status_porcelain == ""

# Enumerate non-merge commits since base_ref (or all commits if no tag exists).
# Use STX (\x02) / ETX (\x03) delimiters because Python str.strip() treats \x1e/\x1f as whitespace.
rev_range = f"{base_ref}..HEAD" if base_ref else "HEAD"
fmt = "%H%x03%h%x03%s%x03%b%x02"
log_raw, _ = git("log", "--no-merges", f"--format={fmt}", rev_range)

EXCLUDE_PATTERNS = [
    re.compile(r"(?i)^merge pull request"),
    re.compile(r"(?i)^merge branch"),
    re.compile(r"(?i)^merge remote-tracking branch"),
    re.compile(r"^chore(\((deps|deps-dev|release|lint|sdk)\))?:"),
    re.compile(r"^ci(\([^)]+\))?:"),
    re.compile(r"^test(\([^)]+\))?:"),
    re.compile(r"^style(\([^)]+\))?:"),
    re.compile(r"(?i)\[skip ci\]"),
]

CONV_RE = re.compile(r"^(?P<type>[a-z]+)(?:\((?P<scope>[^)]+)\))?(?P<bang>!)?:\s*(?P<desc>.+)$")

groups = {
    "breaking": [],
    "security": [],
    "features": [],
    "fixes": [],
    "performance": [],
    "refactoring": [],
    "documentation": [],
    "other": [],
}
excluded_count = 0
total_commits = 0

for record in log_raw.split("\x02"):
    record = record.strip("\r\n")
    if not record:
        continue
    parts = record.split("\x03")
    if len(parts) < 4:
        continue
    full_sha, short_sha, subject, body = parts[0], parts[1], parts[2].strip(), parts[3].strip()
    total_commits += 1

    if any(pat.search(subject) for pat in EXCLUDE_PATTERNS):
        excluded_count += 1
        continue

    entry = {"sha": short_sha, "full_sha": full_sha, "subject": subject}
    m = CONV_RE.match(subject)
    has_breaking_footer = bool(re.search(r"^BREAKING[ -]CHANGE:", body, re.M))

    if (m and m.group("bang")) or has_breaking_footer:
        groups["breaking"].append(entry)
    elif m and (m.group("type") == "security" or (m.group("type") == "fix" and m.group("scope") == "security")):
        groups["security"].append(entry)
    elif m and m.group("type") == "feat":
        groups["features"].append(entry)
    elif m and m.group("type") == "fix":
        groups["fixes"].append(entry)
    elif m and m.group("type") == "perf":
        groups["performance"].append(entry)
    elif m and m.group("type") == "refactor":
        groups["refactoring"].append(entry)
    elif m and m.group("type") == "docs":
        groups["documentation"].append(entry)
    else:
        groups["other"].append(entry)

# Compute recommended SemVer bump starting from the highest existing repo tag
# (so a release branch tag like v0.4.8 is never reused or regressed).
if highest_tag:
    major, minor, patch = parse_semver(highest_tag)
else:
    major, minor, patch = (0, 0, 0)

if groups["breaking"]:
    if major == 0:
        rec_tuple = (0, minor + 1, 0)
        bump_reason = "breaking change in 0.x (minor bump)"
    else:
        rec_tuple = (major + 1, 0, 0)
        bump_reason = "breaking change (major bump)"
elif groups["features"]:
    rec_tuple = (major, minor + 1, 0)
    bump_reason = f"{len(groups['features'])} feature commit(s) (minor bump)"
elif groups["security"] or groups["fixes"] or groups["performance"] or groups["refactoring"] or groups["other"]:
    rec_tuple = (major, minor, patch + 1)
    bump_reason = "fixes/security/improvements only (patch bump)"
else:
    rec_tuple = (major, minor, patch + 1)
    bump_reason = "documentation/maintenance only (patch bump)"

recommended_tag = f"v{rec_tuple[0]}.{rec_tuple[1]}.{rec_tuple[2]}"

target_tag = override_version or recommended_tag
if not SEMVER_RE.match(target_tag):
    sys.stderr.write(f"prepare-release: --version must match vMAJOR.MINOR.PATCH, got {target_tag!r}\n")
    sys.exit(2)

if target_tag in all_semver_tags:
    sys.stderr.write(f"prepare-release: tag {target_tag} already exists in repository\n")
    sys.exit(1)

if highest_tag and parse_semver(target_tag) <= parse_semver(highest_tag):
    sys.stderr.write(
        f"prepare-release: target tag {target_tag} must be strictly greater than latest tag {highest_tag}\n"
    )
    sys.exit(1)

target_version = target_tag[1:]
today = datetime.date.today().isoformat()

GROUP_LABELS = [
    ("breaking", "💥 Breaking Changes"),
    ("security", "🔒 Security"),
    ("features", "✨ Features"),
    ("fixes", "🐛 Bug Fixes"),
    ("performance", "⚡ Performance"),
    ("refactoring", "♻️ Refactoring"),
    ("documentation", "📚 Documentation"),
    ("other", "📦 Other Changes"),
]

def render_highlights_md():
    lines = [
        f"# 🌶️ Paprika {target_tag}",
        "",
        "### ✨ Highlights",
        "",
        "<!-- Summarize the highest-impact user-facing changes grouped by theme with concise icons. -->",
        "",
    ]
    for key, title in GROUP_LABELS:
        items = groups[key]
        if not items:
            continue
        lines.append(f"#### {title}")
        lines.append("")
        for item in items:
            lines.append(f"- {item['subject']} (`{item['sha']}`)")
        lines.append("")
    lines.extend(
        [
            "### 🧭 Upgrade Notes",
            "",
            "- Review CRD and Helm values compatibility before upgrading production clusters.",
            "- Verify CLI binaries against `checksums.txt` and `*.sbom.spdx.json`.",
            "",
        ]
    )
    return "\n".join(lines).rstrip() + "\n"

def render_changelog_section():
    lines = [f"## [{target_version}] - {today}", ""]
    has_any = False
    for key, title in GROUP_LABELS:
        items = groups[key]
        if not items:
            continue
        has_any = True
        lines.append(f"### {title}")
        lines.append("")
        for item in items:
            lines.append(f"- {item['subject']} (`{item['sha']}`)")
        lines.append("")
    if not has_any:
        lines.extend(["### Changed", "", "- Maintenance release.", ""])
    return "\n".join(lines).rstrip()

written_files = []
if do_write:
    releases_dir = os.path.join(repo_root, "docs", "releases")
    os.makedirs(releases_dir, exist_ok=True)
    notes_path = os.path.join(releases_dir, f"{target_tag}.md")
    if os.path.exists(notes_path) and not do_force:
        sys.stderr.write(f"prepare-release: {notes_path} already exists (pass --force to overwrite)\n")
        sys.exit(1)
    with open(notes_path, "w", encoding="utf-8") as fh:
        fh.write(render_highlights_md())
    written_files.append(os.path.relpath(notes_path, repo_root))

    changelog_path = os.path.join(repo_root, "CHANGELOG.md")
    section_text = render_changelog_section()
    if os.path.exists(changelog_path):
        existing = open(changelog_path, encoding="utf-8").read()
        if f"## [{target_version}]" in existing:
            sys.stderr.write(f"prepare-release: CHANGELOG.md already contains [{target_version}]\n")
            sys.exit(1)
        unreleased_re = re.compile(r"(## \[Unreleased\]\n+)")
        if unreleased_re.search(existing):
            updated = unreleased_re.sub(
                lambda m: f"{m.group(1)}{section_text}\n\n",
                existing,
                count=1,
            )
        else:
            updated = f"# Changelog\n\n## [Unreleased]\n\n{section_text}\n\n{existing}"
        # Update compare links if present.
        prev_for_link = highest_tag or base_ref
        unreleased_link_re = re.compile(
            r"^\[Unreleased\]: https://github\.com/paprikacd/paprika/compare/[^\n]+$",
            re.M,
        )
        if prev_for_link and unreleased_link_re.search(updated):
            updated = unreleased_link_re.sub(
                f"[Unreleased]: https://github.com/paprikacd/paprika/compare/{target_tag}...HEAD\n"
                f"[{target_version}]: https://github.com/paprikacd/paprika/compare/{prev_for_link}...{target_tag}",
                updated,
                count=1,
            )
    else:
        prev_for_link = highest_tag or base_ref
        links = ""
        if prev_for_link:
            links = (
                f"\n\n[Unreleased]: https://github.com/paprikacd/paprika/compare/{target_tag}...HEAD\n"
                f"[{target_version}]: https://github.com/paprikacd/paprika/compare/{prev_for_link}...{target_tag}\n"
            )
        updated = f"# Changelog\n\n## [Unreleased]\n\n{section_text}{links}"
    with open(changelog_path, "w", encoding="utf-8") as fh:
        fh.write(updated)
    written_files.append("CHANGELOG.md")

result = {
    "branch": branch,
    "head_sha": head_sha,
    "head_short": head_short,
    "clean_tree": clean_tree,
    "highest_tag": highest_tag,
    "reachable_tag": reachable_tag,
    "base_ref": base_ref,
    "off_branch_latest_tag": bool(highest_tag and reachable_tag and highest_tag != reachable_tag),
    "recommended_tag": recommended_tag,
    "target_tag": target_tag,
    "bump_reason": bump_reason,
    "total_commits": total_commits,
    "excluded_commits": excluded_count,
    "groups": groups,
    "written_files": written_files,
}

if json_out:
    print(json.dumps(result, indent=2))
else:
    print(f"Branch:           {branch} ({head_short}) [{'clean' if clean_tree else 'dirty'}]")
    print(f"Latest repo tag:  {highest_tag or '(none)'}")
    if result["off_branch_latest_tag"]:
        print(f"Reachable tag:    {reachable_tag} (note: {highest_tag} was tagged off-branch)")
    print(f"Commit range:     {rev_range} ({total_commits} non-merge commits, {excluded_count} filtered)")
    print(f"Recommended tag:  {recommended_tag} ({bump_reason})")
    if override_version:
        print(f"Target tag:       {target_tag} (explicit override)")
    print("")
    for key, title in GROUP_LABELS:
        items = groups[key]
        if not items:
            continue
        print(f"### {title} ({len(items)})")
        for item in items:
            print(f"  - {item['subject']} ({item['sha']})")
        print("")
    if written_files:
        print("Wrote:")
        for path in written_files:
            print(f"  - {path}")
    else:
        print(f"Dry run complete. Pass --write to scaffold docs/releases/{target_tag}.md and update CHANGELOG.md.")
PY
