#!/usr/bin/env bash

set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
landing="${repo_root}/landing/index.html"
copy_script="${repo_root}/landing/line/copy.js"
styles="${repo_root}/landing/line/base.css"
cli_docs="${repo_root}/docs/cli.md"
getting_started="${repo_root}/docs/getting-started.md"

python3 - "${landing}" "${copy_script}" "${styles}" <<'PY'
import re
import sys
from html.parser import HTMLParser

landing_path, script_path, styles_path = sys.argv[1:]
html = open(landing_path, encoding="utf-8").read()

class Node:
    def __init__(self, tag="root", attrs=None, parent=None):
        self.tag = tag
        self.attrs = dict(attrs or [])
        self.parent = parent
        self.children = []
        self.data = []

    @property
    def classes(self):
        return set(self.attrs.get("class", "").split())

    def text(self):
        parts = list(self.data)
        for child in self.children:
            if child.tag not in {"script", "style", "template", "noscript"}:
                parts.append(child.text())
        return " ".join(" ".join(parts).split())

    def descendants(self):
        for child in self.children:
            yield child
            yield from child.descendants()

class Parser(HTMLParser):
    void = {"area", "base", "br", "col", "embed", "hr", "img", "input", "link", "meta", "param", "source", "track", "wbr"}

    def __init__(self):
        super().__init__(convert_charrefs=True)
        self.root = Node()
        self.stack = [self.root]

    def handle_starttag(self, tag, attrs):
        node = Node(tag, attrs, self.stack[-1])
        self.stack[-1].children.append(node)
        if tag not in self.void:
            self.stack.append(node)

    def handle_startendtag(self, tag, attrs):
        self.handle_starttag(tag, attrs)
        if tag not in self.void:
            self.stack.pop()

    def handle_endtag(self, tag):
        for index in range(len(self.stack) - 1, 0, -1):
            if self.stack[index].tag == tag:
                del self.stack[index:]
                return

    def handle_data(self, data):
        self.stack[-1].data.append(data)

def fail(message):
    raise SystemExit(f"landing install contract: {message}")

def visible(node):
    while node:
        style = node.attrs.get("style", "").replace(" ", "").lower()
        if "hidden" in node.attrs or node.attrs.get("aria-hidden") == "true" or "display:none" in style or "visibility:hidden" in style:
            return False
        node = node.parent
    return True

parser = Parser()
parser.feed(html)
nodes = list(parser.root.descendants())

ids = {}
for node in nodes:
    node_id = node.attrs.get("id")
    if node_id:
        if node_id in ids:
            fail(f"duplicate id {node_id!r}")
        ids[node_id] = node

install = "curl -fsSL https://raw.githubusercontent.com/paprikacd/paprika/master/install.sh | sh"
check = "kubectl get pods -n paprika-system paprika login --server https://paprika.example.com paprika status"
helm = (
    "helm install paprika oci://ghcr.io/paprikacd/charts/paprika \\ --version VERSION --namespace paprika-system --create-namespace \\ "
    "--set manager.image.repository=ghcr.io/paprikacd/paprika \\ --set manager.image.tag=VERSION"
)
expected_targets = {
    "install-operator-command": helm,
    "install-latest-command": install,
    "install-check-command": check,
    "mcp-codex-command": "codex mcp add paprika --url https://paprika.example.com/mcp codex mcp login paprika",
    "mcp-claude-command": "claude mcp add --scope user --transport http paprika https://paprika.example.com/mcp claude mcp login paprika",
    "observe-codex-command": "codex mcp add paprika_observe --url https://paprika.example.com/observe/mcp codex mcp login paprika_observe",
    "observe-claude-command": "claude mcp add --scope user --transport http paprika_observe https://paprika.example.com/observe/mcp claude mcp login paprika_observe",
}
# The commands for one agent show at a time; the switch between them is on the page.
switched = {"mcp-codex-command", "observe-codex-command"}

for target, command in expected_targets.items():
    if target not in ids or visible(ids[target]) == (target in switched) or ids[target].text() != command:
        fail(f"copy target {target!r} must contain the exact command, visible unless it is behind the agent switch")

buttons = [node for node in nodes if node.tag == "button" and "data-copy-target" in node.attrs]
if len(buttons) != len(expected_targets):
    fail("expected exactly one copy button for every command target")
button_targets = set()
for button in buttons:
    target = button.attrs["data-copy-target"]
    if button.attrs.get("type") != "button" or not button.attrs.get("aria-label", "").strip():
        fail(f"copy control for {target!r} must be a labeled type=button")
    if target not in expected_targets or target in button_targets:
        fail(f"copy target {target!r} must be expected and unique")
    button_targets.add(target)
    family = "install" if target.startswith("install-") else "mcp"
    if button.attrs.get("data-copy-feedback") != f"{family}-copy-feedback":
        fail(f"copy control for {target!r} must report to its section's status line")
if not any(node.attrs.get("data-set-scene") == "codex" for node in nodes):
    fail("the Codex commands need the switch that shows them")

for region_id in ("install-copy-feedback", "mcp-copy-feedback"):
    region = ids.get(region_id)
    if not region or not visible(region) or region.attrs.get("role") != "status" or region.attrs.get("aria-live") != "polite":
        fail(f"{region_id} must be a polite visible status region")

def has_anchor(container, href, text):
    return any(node.tag == "a" and visible(node) and node.attrs.get("href") == href and node.text() == text for node in container.descendants())

nav = next((node for node in nodes if node.tag == "header"), None)
hero = ids.get("top")
if not nav or not has_anchor(nav, "#get-started", "Install"):
    fail("nav must link to the install section")
if not hero or not has_anchor(hero, "#get-started", "Install on your cluster"):
    fail("hero must link to the install section")

skip = next((node for node in nodes if node.tag == "a" and "skip-link" in node.classes), None)
main = ids.get("main-content")
anchors = [node for node in nodes if node.tag == "a"]
if not skip or not anchors or anchors[0] is not skip or skip.attrs.get("href") != "#main-content" or "skip" not in skip.text().lower():
    fail("page must begin with a keyboard-visible skip link to #main-content")
if not main or main.tag != "main" or main.attrs.get("tabindex") != "-1":
    fail("main content must be a programmatically focusable skip target")

install_section = ids.get("get-started")
visible_install = install_section.text() if install_section else ""
for phrase in ("macOS", "Linux", "amd64", "checks the download", "never uses sudo", "VERSION", "without the v"):
    if phrase not in visible_install:
        fail(f"install section missing visible {phrase!r} guidance")
install_links = [node.attrs.get("href") for node in install_section.descendants() if node.tag == "a"]
for link in ("https://github.com/paprikacd/paprika/releases", "./docs/getting-started/", "./docs/cli/"):
    if link not in install_links:
        fail(f"install section must link {link}")

script = open(script_path, encoding="utf-8").read()
script = re.sub(r"/\*.*?\*/|//[^\n]*", "", script, flags=re.S)
for invariant in ("navigator.clipboard", "document.execCommand", "previousFocus", "isConnected", "focus({ preventScroll: true })", "WeakMap", "feedbackStates", "clearTimeout", "requestAnimationFrame"):
    if invariant not in script:
        fail(f"copy behavior missing {invariant!r}")
if "select the command text and copy it manually" not in script.lower():
    fail("a failed copy must say how to copy by hand")
if "initiatingButton" in script:
    fail("async copy handlers must not reclaim focus after the user moves on")
if not re.search(r"previousFeedback\.owner\.textContent\s*=\s*previousFeedback\.defaultLabel", script):
    fail("superseding feedback must synchronously restore the previous button label")
if "innerHTML" in script:
    fail("copy behavior must not use an innerHTML sink")
styles = open(styles_path, encoding="utf-8").read()
if not re.search(r"@media\s*\(prefers-reduced-motion:\s*reduce\)", styles) or ":focus-visible" not in styles or ".skip-link:focus-visible" not in styles:
    fail("missing reduced-motion or focus-visible CSS")
if re.search(r"v0\.1\.0[^<\n]*first release", html, re.I):
    fail("landing must not claim an unreleased v0.1.0 release")

print("landing DOM contract: PASS")
PY

install_command='curl -fsSL https://raw.githubusercontent.com/paprikacd/paprika/master/install.sh | sh'
login_command='paprika login --server https://paprika.example.com'
status_command='paprika status'
latest_checksum='https://github.com/paprikacd/paprika/releases/latest/download/checksums.txt'
pinned_checksum='https://github.com/paprikacd/paprika/releases/download/vX.Y.Z/checksums.txt'

fail() {
  printf 'landing install contract: %s\n' "$1" >&2
  exit 1
}

for file in "${cli_docs}" "${getting_started}"; do
  grep -Fq -- "${install_command}" "${file}" || fail "missing canonical installer command in ${file#"${repo_root}/"}"
  grep -Fq -- "${login_command}" "${file}" || fail "missing canonical login command in ${file#"${repo_root}/"}"
  grep -Fq -- "${status_command}" "${file}" || fail "missing status command in ${file#"${repo_root}/"}"
  grep -Fq -- "${latest_checksum}" "${file}" || fail "missing real checksum audit link in ${file#"${repo_root}/"}"
  grep -Fq -- "${pinned_checksum}" "${file}" || fail "missing pinned checksum URL pattern in ${file#"${repo_root}/"}"
  grep -Fq -- 'PAPRIKA_VERSION' "${file}" || fail "missing version pin guidance in ${file#"${repo_root}/"}"
  grep -Fq -- 'PAPRIKA_INSTALL_DIR' "${file}" || fail "missing install directory guidance in ${file#"${repo_root}/"}"
  grep -Fq -- 'Homebrew is not yet supported' "${file}" || fail "missing Homebrew status in ${file#"${repo_root}/"}"
done

grep -Fq -- 'git clone https://github.com/paprikacd/paprika.git' "${getting_started}" || fail 'getting-started source URL is not canonical'
if grep -Fq -- 'git clone https://github.com/benebsworth/paprika.git' "${getting_started}"; then
  fail 'getting-started retains the noncanonical source URL'
fi

printf 'landing install contract: PASS\n'

node --test "${repo_root}/hack/test-landing-analytics.cjs"
