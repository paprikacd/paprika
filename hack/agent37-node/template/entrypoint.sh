#!/bin/sh
set -eu

template=/opt/paprika
data="$HOME/paprika-micropod"
socket=unix:///var/lib/micropod/docker.sock

# Agent37 supplies the VM's matching kernel modules in a separate filesystem.
kernel=$(uname -r)
if [ ! -e "/lib/modules/$kernel" ] && [ -d "/.agent37/modules/$kernel" ]; then
    install -d /lib/modules
    ln -s "/.agent37/modules/$kernel" "/lib/modules/$kernel"
fi
modprobe nf_tables
modprobe nft_compat
install -d -m 0700 "$data"
install -m 0755 "$template/runner" "$template/bootstrap.sh" "$data/"
"$data/bootstrap.sh" "$data"

pid=$(pgrep -xo runner)
seed() {
    reference=$1
    archive=$2
    name=$3
    if ! nsenter -t "$pid" -m -- ctr -n k8s.io images ls -q | grep -Fxq "$reference"; then
        nsenter -t "$pid" -m -- ctr -n k8s.io images import --local --platform linux/amd64 --base-name "$name" "$archive"
        nsenter -t "$pid" -m -- ctr -n k8s.io images tag "$name:cached" "$reference"
    fi
}
seed "$(cat "$template/image-ref")" "$template/image-cache.tar" docker.io/library/busybox
seed registry.k8s.io/pause:3.10 "$template/pause-cache.tar" registry.k8s.io/pause
DOCKER_HOST="$socket" docker image inspect "$(cat "$template/image-ref")" >/dev/null
touch /run/paprika-worker-ready

trap 'kill -TERM "$pid" 2>/dev/null || true; exit 0' TERM INT
while kill -0 "$pid" 2>/dev/null; do sleep 1; done
exit 1
