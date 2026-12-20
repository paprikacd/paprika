# CI on Cuttlefish

This branch pins the eleven portable checks, the PostgreSQL and Kind integration checks, deep QA, the sandbox trace and manual end-to-end tests to Cuttlefish Linux workers. There is no hosted fallback for these checks. The former `CUTTLEFISH_RUNS_ON` variable no longer selects their runner. Image publication, deployment and other release workflows still need separate qualification. Keep this branch unmerged until those jobs and the required pools are ready.

## Worker requirements

- Provide disposable Linux workers with the `self-hosted`, `cuttlefish`, `linux` and `isolated` labels. The Kind jobs additionally require `X64` for the verified amd64 binary. A label alone gives no isolation. Confirm that the worker and Docker daemon are destroyed after each job.
- Keep PR workers separate from registry, signing and cluster credentials. Restrict access to approved workflows and require outside-contributor approval in repository settings. The checks accept same-repository PRs by owners, members and collaborators. Review changes to the workflow itself before allowing execution.
- Provide Go, Node, a browser-capable image, kubectl and Docker for the relevant jobs. The workflow installs Kind under `RUNNER_TEMP` and checks its checksum first. Do not give jobs the host's shared Docker socket.
- If Cuttlefish mirrors the workflow, validate its label and service-container support first. Maintain a single live executor per event. Never enable a duplicate hosted copy.

## Qualification

Check the project and effective worker permissions before dispatch. Run a non-publishing check on a reviewed branch and verify the worker identity, commit, cleanup, PostgreSQL connectivity and the Kind cluster lifecycle. If a pool is unavailable, keep the affected job blocked. Replacing the label with a hosted image breaks the spending boundary.

## Status

```sh
cuttle agent status
cuttle agent logs
gh api repos/paprikacd/paprika/actions/runners --jq '.runners[].name'
```
