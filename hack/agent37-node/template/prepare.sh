#!/bin/sh
set -eu

runner=${1:?Usage: prepare.sh LINUX_AMD64_RUNNER MICROPOD_BOOTSTRAP NEW_CONTEXT_DIRECTORY}
bootstrap=${2:?Pass the Micropod Agent37 bootstrap script}
dest=${3:?Pass the path for the new build context}
here=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
mkdir -m 0700 "$dest"
install -m 0755 "$runner" "$dest/runner"
install -m 0755 "$bootstrap" "$dest/bootstrap.sh"
install -m 0644 "$here/Dockerfile" "$dest/Dockerfile"
install -m 0755 "$here/entrypoint.sh" "$dest/entrypoint.sh"
PYTHONPATH="$here/.." python3 -B -c 'from worker import SAMPLE_IMAGE; print(SAMPLE_IMAGE)' >"$dest/image-ref"
