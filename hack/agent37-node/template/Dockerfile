FROM ubuntu:26.04 AS cache
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends ca-certificates skopeo \
    && rm -rf /var/lib/apt/lists/*
COPY image-ref /image-ref
RUN skopeo copy --all --preserve-digests "docker://$(cat /image-ref)" oci-archive:/image-cache.tar:cached
# Pack the CRI sandbox image too. The Agent37 worker can then create its first
# sandbox without fetching a pause image.
RUN skopeo --override-arch amd64 copy docker://registry.k8s.io/pause:3.10 oci-archive:/pause-cache.tar:cached

FROM ubuntu:26.04
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
    ca-certificates containerd containernetworking-plugins crun docker-cli iproute2 iptables kmod procps python3 tini util-linux \
    && rm -rf /var/lib/apt/lists/*
WORKDIR /opt/paprika
COPY --chmod=0755 runner bootstrap.sh entrypoint.sh ./
COPY image-ref ./
COPY --from=cache /image-cache.tar /pause-cache.tar ./
ENTRYPOINT ["/usr/bin/tini", "-s", "--", "/opt/paprika/entrypoint.sh"]
