#!/usr/bin/env bash
# Configure the disposable Boat guest for HTTPS build dependencies over Micropod CNI.
set -euo pipefail
workspace=/opt/paprika-ci
bridge=mpci0
subnet=10.88.0.0/16

read -r device < <(ip -4 route show default | awk 'NR==1 {print $5}')
test -n "$device"
resolvers=()
while IFS= read -r resolver; do
    resolvers+=("$resolver")
done < <(awk '$1=="nameserver" && $2 ~ /^[0-9.]+$/ && $2 !~ /^127[.]/ && !seen[$2]++ {print $2}' /run/systemd/resolve/resolv.conf)
test "${#resolvers[@]}" -gt 0

install -d -m 0755 "$workspace" /etc/systemd/system/paprika-micropod.service.d
dropin=/etc/systemd/system/paprika-micropod.service.d/ci-workspace.conf
if ! printf '%s\n' '[Service]' "Environment=MICROPOD_ENGINE_WORKSPACE=$workspace" | cmp -s - "$dropin"; then
    printf '%s\n' '[Service]' "Environment=MICROPOD_ENGINE_WORKSPACE=$workspace" > "$dropin"
    systemctl daemon-reload
    systemctl restart paprika-micropod.service
else
    systemctl start paprika-micropod.service
fi

# Only permit traffic sourced from the Micropod bridge or replies to it.
# Use Docker's user chain so its default forward drop stays in force elsewhere.
allow() {
    if ! iptables -w -C DOCKER-USER "$@" 2>/dev/null; then
        iptables -w -I DOCKER-USER 1 "$@"
    fi
}
allow -i "$device" -o "$bridge" -d "$subnet" -m conntrack --ctstate ESTABLISHED,RELATED -j ACCEPT
allow -i "$bridge" -o "$device" -s "$subnet" -p tcp --dport 443 -j ACCEPT
for resolver in "${resolvers[@]}"; do
    for protocol in udp tcp; do
        allow -i "$bridge" -o "$device" -s "$subnet" -d "$resolver" -p "$protocol" --dport 53 -j ACCEPT
    done
done
printf '%s\n' "${resolvers[@]}" > "$workspace/resolvers"
