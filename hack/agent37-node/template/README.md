# Agent37 Micropod worker template

Prepare the build context from the Linux AMD64 Micropod runner and its Agent37 bootstrap script. The context contains only those files, the template, and the pinned BusyBox image reference.

```sh
hack/agent37-node/template/prepare.sh ./runner ./agent37-bootstrap.sh ./agent37-worker-context
npx agent37@0.4.1 templates build ./agent37-worker-context --name paprika-micropod
```

The image includes the runner, its runtime dependencies, and OCI archives for the pinned workload and CRI pause images. On boot it imports the archives into containerd on the VM's persistent disk. The readiness marker appears after Micropod identifies itself through the Docker-compatible socket and can inspect the pinned workload image.

Run the normal Paprika node lifecycle against the private template with a funded Agent37 workspace and the checkout's full commit SHA.

```sh
PAPRIKA_AGENT37_TEMPLATE=paprika-micropod PAPRIKA_NODE_RUNTIME=micropod \
  python3 hack/agent37-e2e.py --suite node --commit "$(git rev-parse HEAD)" \
  --output ./agent37-worker-evidence
```

The lifecycle scales one Deployment to three replicas, checks each replica's HTTP response, then verifies rollout, rollback, and cleanup.
