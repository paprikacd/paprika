#!/usr/bin/env node
// Validates all runnable examples in demo/paprika-examples/ (#250):
// Ensures pinned versions, expected outputs, failure injection, teardown steps,
// and valid manifest metadata are present across all 4 examples. Whether the cluster would accept the
// manifests, and whether the CLI has the commands, is checked by TestPublishedSamplesApply
// (internal/cicontract) and TestDocumentedCommandsExist (cmd/paprika).
import assert from "node:assert/strict";
import { existsSync, readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const root = dirname(fileURLToPath(import.meta.url));
const examples = [
  { dir: "01-kind-gitops-drift", manifest: "application.yaml", kind: "Application" },
  { dir: "02-canary-istio-rollback", manifest: "stage-canary.yaml", kind: "Stage" },
  { dir: "03-github-actions-promote", manifest: "workflow.yaml", kind: "Build Promote Verify" },
  { dir: "04-multi-cluster-recovery", manifest: "stages.yaml", kind: "Application" },
];

for (const ex of examples) {
  const readmePath = join(root, ex.dir, "README.md");
  const manifestPath = join(root, ex.dir, ex.manifest);
  assert.ok(existsSync(readmePath), `Missing README: ${readmePath}`);
  assert.ok(existsSync(manifestPath), `Missing manifest: ${manifestPath}`);

  const readme = readFileSync(readmePath, "utf8");
  for (const section of ["Pinned versions", "Expected Output", "Failure", "Teardown"]) {
    assert.ok(readme.includes(section), `${ex.dir}/README.md missing required section: ${section}`);
  }
  const manifest = readFileSync(manifestPath, "utf8");
  assert.ok(manifest.includes(ex.kind), `${ex.dir}/${ex.manifest} missing expected kind/name ${ex.kind}`);
  assert.ok(!manifest.includes(":latest"), `${ex.dir}/${ex.manifest} must pin versions and avoid :latest`);
}

console.log(`Verified ${examples.length} runnable Kubernetes examples in demo/paprika-examples/.`);
