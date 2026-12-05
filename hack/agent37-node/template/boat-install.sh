#!/bin/sh
# Install Micropod on a dedicated Boat image from staged runner and bootstrap files.
set -eu

staged=${1:?Pass the directory containing runner and bootstrap.sh}
image=${2:-}
data=/opt/paprika-micropod
socket=unix:///var/lib/micropod/docker.sock

install -d -m 0755 "$data"
install -m 0755 "$staged/runner" "$staged/bootstrap.sh" "$data/"
cat >/etc/systemd/system/paprika-micropod.service <<'UNIT'
[Unit]
Description=Paprika Micropod runtime
After=network-online.target
Wants=network-online.target

[Service]
Type=oneshot
RemainAfterExit=yes
Environment=MICROPOD_OCI_RUNTIME=runc
ExecStart=/opt/paprika-micropod/bootstrap.sh /opt/paprika-micropod
TimeoutStartSec=180

[Install]
WantedBy=multi-user.target
UNIT
systemctl daemon-reload
systemctl enable --now paprika-micropod.service
test "$(docker -H "$socket" version --format '{{.Server.Platform.Name}}/{{.Server.Arch}}')" = Micropod/amd64

if [ -n "$image" ]; then
    docker -H "$socket" pull "$image"
    docker -H "$socket" image inspect "$image" >/dev/null
    runner_pid=$(pgrep -f '^/opt/paprika-micropod/runner engine$')
    nsenter -t "$runner_pid" -m -- ctr -n k8s.io images pull --platform linux/amd64 registry.k8s.io/pause:3.10

    # Let Micropod sync the store before systemd stops the private containerd.
    kill -TERM "$runner_pid"
    for _ in $(seq 1 30); do
        if ! kill -0 "$runner_pid" 2>/dev/null; then break; fi
        sleep 1
    done
    if kill -0 "$runner_pid" 2>/dev/null; then
        echo "Micropod did not exit cleanly before snapshot" >&2
        exit 1
    fi
    systemctl stop paprika-micropod.service
    sync
fi
