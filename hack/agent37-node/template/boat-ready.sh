#!/bin/sh
# Wait for a Boat snapshot worker to finish restoring before registering it.
set -eu

id=${1:?Pass the restored Boat sandbox ID}
if ! printf '%s\n' "$id" | grep -Eq '^bx_[23456789abcdefghjkmnpqrstuvwxyz]{8}$'; then
    echo "Expected a Boat sandbox ID" >&2
    exit 2
fi

for _ in $(seq 1 60); do
    if boat info "$id" --json --no-update | jq -e --arg id "$id" '.sandbox.id == $id and .sandbox.hydrated == true' >/dev/null; then
        # A runner started on the temporary restore layer may have lost its socket.
        # shellcheck disable=SC2016
        boat exec "$id" --no-update --timeout 90 'set -eu
            platform() {
                sudo -n docker -H unix:///var/lib/micropod/docker.sock version --format "{{.Server.Platform.Name}}/{{.Server.Arch}}"
            }
            if [ "$(platform 2>/dev/null)" != Micropod/amd64 ]; then
                sudo -n systemctl restart paprika-micropod.service
            fi
            [ "$(platform)" = Micropod/amd64 ]'
        exit
    fi
    sleep 1
done
echo "Boat snapshot hydration did not finish" >&2
exit 1
