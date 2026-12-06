#!/usr/bin/env bash

set -euo pipefail

repo_root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
taskfile=$repo_root/Taskfile.yml
insights_taskfile=$repo_root/ui/packages/insights/Taskfile.yml
real_make=$(command -v make)

fail() {
  printf 'FAIL: %s\n' "$*" >&2
  exit 1
}

assert_file_contains() {
  local file=$1
  local expected=$2
  grep -Fq -- "$expected" "$file" || fail "$file does not contain: $expected"
}

assert_log() {
  local expected=$1
  local actual
  actual=$(cat "$contract_log")
  [[ "$actual" == "$expected" ]] || fail "delegation mismatch
expected:
$expected
actual:
$actual"
}

run_task() {
  : >"$contract_log"
  PATH="$shim_dir:$PATH" CONTRACT_LOG="$contract_log" \
    CONTRACT_IMG_CAPTURE="${CONTRACT_IMG_CAPTURE:-}" \
    task --silent --dir "$repo_root" "$@"
}

[[ -f "$taskfile" ]] || fail "Taskfile.yml does not exist"

task_list=$(NO_COLOR=1 task --color=false --dir "$repo_root" --list)
task_list_json=$(NO_COLOR=1 task --color=false --dir "$repo_root" --list --json)
default_list=$(NO_COLOR=1 task --color=false --silent --dir "$repo_root")
[[ "$default_list" == "$task_list" ]] || fail 'the default task must list available tasks'

assert_listed_task() {
  local task_name=$1
  local description=$2
  grep -Fq -- "\"name\": \"$task_name\"" <<<"$task_list_json" ||
    fail "task --list does not expose $task_name"
  grep -Fq -- "\"desc\": \"$description\"" <<<"$task_list_json" ||
    fail "task $task_name does not show its documented description"
}

assert_listed_task build 'Build the Paprika CLI to bin/paprika.'
assert_listed_task build:all 'Build the CLI, embedded UI, and server.'
assert_listed_task install 'Install the Paprika CLI from source.'
assert_listed_task test 'Run Go tests.'
assert_listed_task test:race 'Run Go tests with the race detector.'
assert_listed_task test:e2e 'Run the Kind end-to-end test suite.'
assert_listed_task lint 'Run Go and UI linters.'
assert_listed_task check 'Run generation, tests, and linters.'
assert_listed_task generate 'Run project code generation.'
assert_listed_task ui:dev 'Run the UI development server.'
assert_listed_task ui:test 'Run UI tests.'
assert_listed_task ui:build 'Build the UI.'
assert_listed_task docker:build 'Build the container image.'
assert_listed_task clean 'Remove local build and test output.'

# CI=true makes task print colour codes, so the listing is read without colour.
all_tasks=$(NO_COLOR=1 task --color=false --dir "$repo_root" --list-all)
# `deploy` is the one deliberate exception: it is the local VKE deploy (hack/deploy/vke.sh) and
# is gated by a passing local CI stamp inside that script. Nothing else may use these names.
if grep -Eq '^[[:space:]]*\*[[:space:]]+([^:[:space:]]+:)?push:' <<<"$all_tasks"; then
  fail 'Taskfile must not expose push tasks'
fi
if grep -Eq '^[[:space:]]*\*[[:space:]]+[^[:space:]]+:deploy:' <<<"$all_tasks"; then
  fail 'only the top-level deploy task may be exposed'
fi
grep -Eq '^[[:space:]]*\*[[:space:]]+deploy:' <<<"$all_tasks" ||
  fail 'task deploy must be listed (local VKE deploy)'
[[ $(grep -c -- 'bash hack/deploy/vke.sh' "$taskfile") -eq 1 ]] ||
  fail 'task deploy must delegate to hack/deploy/vke.sh exactly once'
grep -Fq 'bash hack/ci/quick.sh' "$taskfile" || fail 'task ci:quick must delegate to hack/ci/quick.sh'

temp_dir=$(mktemp -d "${TMPDIR:-/tmp}/paprika-taskfile-contract.XXXXXX")
trap 'rm -rf "$temp_dir"' EXIT
shim_dir=$temp_dir/bin
contract_log=$temp_dir/delegation.log
mkdir -p "$shim_dir"

for command_name in make npm go; do
  cat >"$shim_dir/$command_name" <<'SHIM'
#!/bin/sh
printf '%s|%s|%s\n' "$(basename "$0")" "$PWD" "$*" >>"$CONTRACT_LOG"
if [ "$(basename "$0")" = make ] && [ -n "${CONTRACT_IMG_CAPTURE:-}" ]; then
  printf '%s' "${IMG-}" >"$CONTRACT_IMG_CAPTURE"
fi
SHIM
  chmod +x "$shim_dir/$command_name"
done

run_task build
assert_log "make|$repo_root|build-cli"

run_task build:all
assert_log "make|$repo_root|build-cli build-with-ui"

run_task install
assert_log "go|$repo_root|install ./cmd/paprika"
if grep -Eq 'install (\./cmd$|\./cmd/main\.go)' "$contract_log"; then
  fail 'task install targets the server instead of ./cmd/paprika'
fi

run_task test
assert_log "make|$repo_root|test"

run_task test:race
assert_log "make|$repo_root|test-race"

run_task test:e2e
assert_log "make|$repo_root|test-e2e"

run_task generate
assert_log "make|$repo_root|generate"

run_task ui:dev
assert_log "npm|$repo_root/ui|run dev"

# The UI test and lint tasks also run the Insights package's checks (insights:check), in the package directory and in
# this exact order.
insights_check="npm|$repo_root/ui/packages/insights|run typecheck
npm|$repo_root/ui/packages/insights|run lint
npm|$repo_root/ui/packages/insights|run boundary
npm|$repo_root/ui/packages/insights|run test:scripts
npm|$repo_root/ui/packages/insights|run test"

run_task ui:test
assert_log "npm|$repo_root/ui|run test
$insights_check"

run_task ui:build
assert_log "npm|$repo_root/ui|run build"

run_task lint
assert_log "make|$repo_root|lint
npm|$repo_root/ui|run lint
$insights_check"

run_task check
assert_log "make|$repo_root|generate
make|$repo_root|test
make|$repo_root|lint
npm|$repo_root/ui|run lint
$insights_check"

run_task docker:build IMG=example.invalid/paprika:contract
assert_log "make|$repo_root|docker-build"

img_capture=$temp_dir/img.capture
injection_one=$temp_dir/injected-one
injection_two=$temp_dir/injected-two
adversarial_img=$(printf '%s\n %s' \
  "repo.invalid/paprika:tag'\"\$(touch $injection_one)\`touch $injection_two\`" \
  'value with whitespace')
CONTRACT_IMG_CAPTURE=$img_capture run_task docker:build IMG="$adversarial_img"
assert_log "make|$repo_root|docker-build"
[[ ! -e "$injection_one" && ! -e "$injection_two" ]] || fail 'IMG executed shell content'
[[ $(cat "$img_capture") == "$adversarial_img" ]] || fail 'docker:build did not preserve IMG exactly'

CONTRACT_IMG_CAPTURE=$img_capture run_task docker:build
assert_log "make|$repo_root|docker-build"
[[ $(cat "$img_capture") == 'ghcr.io/paprikacd/paprika:latest' ]] ||
  fail 'docker:build did not provide the default IMG environment value'

container_tool=$temp_dir/container-tool
container_log=$temp_dir/container.log
cat >"$container_tool" <<'SHIM'
#!/bin/sh
printf '<%s>\n' "$@" >>"$CONTRACT_CONTAINER_LOG"
SHIM
chmod +x "$container_tool"

valid_digest=sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
for valid_img in \
  ghcr.io/paprikacd/paprika:latest \
  ttl.sh/paprika-amd64:4h \
  registry.example:5000/team/paprika:v1.2.3 \
  "ghcr.io/paprikacd/paprika@$valid_digest"; do
  : >"$container_log"
  CONTRACT_CONTAINER_LOG=$container_log "$real_make" --silent -C "$repo_root" docker-build \
    CONTAINER_TOOL="$container_tool" IMG="$valid_img"
  # docker-build stamps version/commit/date via --build-arg; strip those
  # argv entries to compare the IMG-bearing argv exactly, then assert the
  # stamped args are present and well-formed.
  stripped=$(grep -vE '^<(--build-arg|VERSION=|GIT_COMMIT=|BUILD_DATE=)' "$container_log")
  expected_container_log=$(printf '<build>\n<-t>\n<%s>\n<.>' "$valid_img")
  [[ $stripped == "$expected_container_log" ]] ||
    fail "make docker-build did not preserve valid IMG argv: $valid_img"
  for want_arg in '<VERSION=' '<GIT_COMMIT=' '<BUILD_DATE='; do
    grep -qF -- "$want_arg" "$container_log" ||
      fail "make docker-build missing $want_arg build arg"
  done
done

make_injection_one=$temp_dir/make-injected-one
make_injection_two=$temp_dir/make-injected-two
make_injection_three=$temp_dir/make-injected-three
make_injection_four=$temp_dir/make-injected-four
# Exported command-line variables must remain literal even for a target that
# has no image-specific assignment. New GNU Make versions export to $(shell).
make_parse_injection=$temp_dir/make-parse-injected
"$real_make" --silent -C "$repo_root" help \
  IMG="ghcr.io/paprikacd/paprika:bad\$(shell touch $make_parse_injection)" >/dev/null
[[ ! -e "$make_parse_injection" ]] || fail 'Makefile parsing expanded IMG before image validation'
invalid_imgs=(
  "ghcr.io/paprikacd/paprika:bad; touch $make_injection_one"
  "ghcr.io/paprikacd/paprika:bad\$(touch $make_injection_two)"
  "ghcr.io/paprikacd/paprika:bad\`touch $make_injection_three\`"
  "ghcr.io/paprikacd/paprika:bad\$(shell touch $make_injection_four)"
  $'ghcr.io/paprikacd/paprika:bad\'"\nvalue with whitespace'
)
invalid_index=0
for invalid_img in "${invalid_imgs[@]}"; do
  invalid_index=$((invalid_index + 1))
  : >"$container_log"
  if CONTRACT_CONTAINER_LOG=$container_log "$real_make" --silent -C "$repo_root" docker-build \
    CONTAINER_TOOL="$container_tool" IMG="$invalid_img" >/dev/null 2>&1; then
    fail "make docker-build accepted invalid IMG case $invalid_index"
  fi
  [[ ! -s "$container_log" ]] || fail 'invalid IMG reached the container tool'
done
[[ ! -e "$make_injection_one" && ! -e "$make_injection_two" && ! -e "$make_injection_three" &&
  ! -e "$make_injection_four" ]] ||
  fail 'Makefile IMG executed shell content'

task_injection=$temp_dir/task-make-injected
task_invalid_img="ghcr.io/paprikacd/paprika:bad\$(shell touch $task_injection)"
: >"$container_log"
if CONTRACT_CONTAINER_LOG=$container_log CONTAINER_TOOL=$container_tool \
  task --silent --dir "$repo_root" docker:build IMG="$task_invalid_img" >/dev/null 2>&1; then
  fail 'task docker:build accepted a Make-expansion IMG payload'
fi
[[ ! -s "$container_log" && ! -e "$task_injection" ]] ||
  fail 'task docker:build allowed IMG to reach execution'

# A fixture needs the root Taskfile and the Insights Taskfile it includes, or task refuses to load at all.
install_taskfiles() {
  local root=$1
  cp "$taskfile" "$root/Taskfile.yml"
  mkdir -p "$root/ui/packages/insights"
  cp "$insights_taskfile" "$root/ui/packages/insights/Taskfile.yml"
}

clean_root=$temp_dir/clean-fixture
mkdir -p "$clean_root/bin" "$clean_root/.goreleaser-dist" "$clean_root/ui/out" \
  "$clean_root/ui/coverage" "$clean_root/dist"
install_taskfiles "$clean_root"
touch "$clean_root/bin/paprika" "$clean_root/cover.out" "$clean_root/coverage.out" \
  "$clean_root/.goreleaser-dist/archive" "$clean_root/ui/out/index.html" \
  "$clean_root/ui/coverage/index.html"
printf 'tracked installer bundle\n' >"$clean_root/dist/install.yaml"
printf 'unrelated binary\n' >"$clean_root/bin/manager"
printf 'unrelated output\n' >"$clean_root/unrelated.out"

task --silent --dir "$clean_root" clean

for removed_path in bin/paprika cover.out coverage.out .goreleaser-dist ui/out ui/coverage; do
  [[ ! -e "$clean_root/$removed_path" ]] || fail "clean left generated output: $removed_path"
done
for preserved_path in dist/install.yaml bin/manager unrelated.out; do
  [[ -e "$clean_root/$preserved_path" ]] || fail "clean removed unrelated or tracked file: $preserved_path"
done
assert_file_contains "$clean_root/dist/install.yaml" 'tracked installer bundle'

for symlink_parent in bin .goreleaser-dist ui ui/out ui/coverage; do
  symlink_root=$temp_dir/symlink-${symlink_parent//\//-}
  external_root=$temp_dir/external-${symlink_parent//\//-}
  mkdir -p "$symlink_root/bin" "$symlink_root/.goreleaser-dist" \
    "$symlink_root/ui/out" "$symlink_root/ui/coverage" "$external_root"
  printf 'external canary\n' >"$external_root/canary"
  rm -rf "${symlink_root:?}/$symlink_parent"
  ln -s "$external_root" "$symlink_root/$symlink_parent"
  # Installed after the link, so the fixture loads and a refusal below comes from the symlink guard alone.
  install_taskfiles "$symlink_root"
  task --silent --dir "$symlink_root" --list >/dev/null 2>&1 ||
    fail "the symlink fixture for $symlink_parent does not load"

  if task --silent --dir "$symlink_root" clean >/dev/null 2>&1; then
    fail "clean accepted symlinked scoped parent: $symlink_parent"
  fi
  assert_file_contains "$external_root/canary" 'external canary'
done

readme=$repo_root/README.md
installer_command='curl -fsSL https://raw.githubusercontent.com/paprikacd/paprika/master/install.sh | sh'
login_command='paprika login --server https://paprika.benebsworth.com'
status_command='paprika status'
checksum_url='https://github.com/paprikacd/paprika/releases/download/vX.Y.Z/checksums.txt'
markdown_tick=$(printf '\140')
local_bin='~'/.local/bin
path_guidance="printed ${markdown_tick}PATH${markdown_tick} export"
gobin_guidance="${markdown_tick}GOBIN${markdown_tick}"
go_bin_guidance="Go bin directory is on ${markdown_tick}PATH${markdown_tick}"

assert_file_contains "$readme" "$installer_command"
assert_file_contains "$readme" "$login_command"
assert_file_contains "$readme" "$status_command"
assert_file_contains "$readme" 'go install ./cmd/paprika'
assert_file_contains "$readme" 'task install'
assert_file_contains "$readme" "$checksum_url"
assert_file_contains "$readme" "$local_bin"
assert_file_contains "$readme" "$path_guidance"
assert_file_contains "$readme" "$gobin_guidance"
assert_file_contains "$readme" "$go_bin_guidance"

installer_line=$(grep -Fn "$installer_command" "$readme" | head -1 | cut -d: -f1)
path_line=$(grep -Fn "$path_guidance" "$readme" | head -1 | cut -d: -f1)
login_line=$(grep -Fn "$login_command" "$readme" | head -1 | cut -d: -f1)
status_line=$(grep -Fn "$status_command" "$readme" | head -1 | cut -d: -f1)
((installer_line < path_line && path_line < login_line && login_line < status_line)) ||
  fail 'README must explain PATH before leading into login and status'

if grep -Eqi 'homebrew|brew install' "$readme"; then
  fail 'README must not claim Homebrew support'
fi

printf 'Taskfile and README contract tests passed.\n'
