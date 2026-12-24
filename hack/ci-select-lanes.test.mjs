import test from "node:test";
import assert from "node:assert/strict";
import { ALL_LANES, classifyChanges, formatGitHubOutputs } from "./ci-select-lanes.mjs";

test("master push and rollback flag always select all lanes (#312 A7)", () => {
  const masterRes = classifyChanges({ eventName: "push", ref: "refs/heads/master", files: ["README.md"] });
  assert.equal(masterRes.allSelected, true);
  assert.deepEqual(masterRes.selectedLanes, ALL_LANES);

  const rollbackRes = classifyChanges({ eventName: "pull_request", files: ["README.md"], forceAll: true });
  assert.equal(rollbackRes.allSelected, true);
  assert.deepEqual(rollbackRes.selectedLanes, ALL_LANES);
});

test("shared/toolchain/proto/unknown files trigger conservative full selection", () => {
  for (const file of ["go.mod", "Makefile", "Dockerfile", "proto/paprika/v1/paprika.proto", ".github/workflows/ci.yml", "unmapped-root-file.xyz"]) {
    const res = classifyChanges({ eventName: "pull_request", files: [file] });
    assert.equal(res.allSelected, true, `expected all lanes for ${file}`);
    assert.equal(res.conservativeFallback, true, `expected conservative fallback for ${file}`);
  }
});

test("docs-only PR omits unaffected lanes with explicit justification", () => {
  const res = classifyChanges({ eventName: "pull_request", files: ["docs/guides/sandboxes.md", "README.md"] });
  assert.equal(res.allSelected, false);
  assert.deepEqual(res.selectedLanes, ["contracts"]);
  assert.ok(res.omittedLanes["cluster-integration"].includes("unaffected:"));
  assert.ok(res.omittedLanes["go-test"].includes("unaffected:"));
});

test("insights UI package edit selects UI, shards, generated schemas, and smoke lanes", () => {
  const res = classifyChanges({ eventName: "pull_request", files: ["ui/packages/insights/src/index.ts"] });
  for (const lane of ["ui", "ui-insights", "ui-insights-2", "generated", "insights-ui-smoke", "fleet-ui-smoke"]) {
    assert.ok(res.selectedLanes.includes(lane), `expected ${lane} selected`);
  }
  assert.ok(res.omittedLanes["go-test-envtest"].includes("unaffected:"));
});

test("embedded MCP console edit selects UI and Go tests", () => {
  const res = classifyChanges({ eventName: "pull_request", files: ["internal/api/mcp/ui/src/app.ts"] });
  assert.ok(res.selectedLanes.includes("ui"));
  assert.ok(res.selectedLanes.includes("go-test"));
});

test("formatGitHubOutputs emits deterministic per-lane booleans", () => {
  const res = classifyChanges({ eventName: "pull_request", files: ["docs/guides/auth.md"] });
  const out = formatGitHubOutputs(res);
  assert.match(out, /^all_selected=false$/m);
  assert.match(out, /^contracts=true$/m);
  assert.match(out, /^go-test=false$/m);
  assert.match(out, /^cluster-integration=false$/m);
});
