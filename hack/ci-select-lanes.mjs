#!/usr/bin/env node
// Conservative CI selective-execution dependency classifier (#312 A7).
//
// Operates in shadow mode by default: prints exact lane selection, trigger paths,
// and unaffected-input proofs for any omitted lanes without dropping required gates.
// Rules:
//  - Push to master (or non-PR events) ALWAYS selects every lane.
//  - Explicit rollback (--all or CI_SELECT_ALL=1) ALWAYS selects every lane.
//  - Unknown or shared/toolchain/workflow/proto/embed paths ALWAYS select conservatively.
//  - Every omitted lane receives an explicit unaffected-input justification.

import { execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";

export const ALL_LANES = [
  "go-test",
  "go-test-insights",
  "go-test-envtest",
  "go-lint",
  "ui",
  "ui-insights",
  "ui-insights-2",
  "generated",
  "contracts",
  "fleet-ui-smoke",
  "insights-ui-smoke",
  "application-records",
  "cluster-integration",
];

// Paths that impact shared toolchains, embedded assets, or global build contracts:
// any change here conservatively selects ALL lanes.
const GLOBAL_PATTERNS = [
  /^\.github\/workflows\/ci\.yml$/,
  /^\.github\/actions\//,
  /^Makefile$/,
  /^Taskfile\.yml$/,
  /^go\.(mod|sum)$/,
  /^\.nvmrc$/,
  /^\.golangci\.yml$/,
  /^Dockerfile(?:\..+)?$/,
  /^\.dockerignore$/,
  /^buf(?:\.[^/]+)?\.yaml$/,
  /^proto\//,
  /^hack\/list-go-test-packages\.sh$/,
];

// Path-to-lane dependency rules for known repository subtrees.
const LANE_RULES = [
  {
    name: "pure-docs-and-landing",
    pattern: /^(?:docs\/(?!design\/insights\/)|landing\/|README\.md$|CHANGELOG\.md$|CONTRIBUTING\.md$|SECURITY\.md$|CODE_OF_CONDUCT\.md$|\.agents\/)/,
    lanes: ["contracts"],
  },
  {
    name: "insights-design-and-schemas",
    pattern: /^docs\/design\/insights\//,
    lanes: ["go-test-insights", "go-lint", "generated", "insights-ui-smoke", "ui-insights", "ui-insights-2"],
  },
  {
    name: "api-crds",
    pattern: /^api\//,
    lanes: ["go-test", "go-test-envtest", "go-lint", "generated", "contracts", "cluster-integration"],
  },
  {
    name: "charts-and-deploy",
    pattern: /^(?:charts\/|deploy\/|terraform\/|\.goreleaser\.yaml$|install\.sh$)/,
    lanes: ["go-test", "go-lint", "contracts", "cluster-integration"],
  },
  {
    name: "insights-go-and-gateway",
    pattern: /^(?:internal\/insights\/|internal\/observabilitygateway\/|cmd\/paprika-insights\/)/,
    lanes: ["go-test-insights", "go-lint", "generated", "insights-ui-smoke", "application-records"],
  },
  {
    name: "core-go-and-controllers",
    pattern: /^(?:cmd\/(?!paprika-insights\/)|internal\/(?!insights\/|observabilitygateway\/|api\/mcp\/ui\/)|test\/)/,
    lanes: ["go-test", "go-test-envtest", "go-lint", "fleet-ui-smoke", "insights-ui-smoke", "application-records", "cluster-integration"],
  },
  {
    name: "mcp-console-ui",
    pattern: /^internal\/api\/mcp\/ui\//,
    lanes: ["ui", "go-test", "fleet-ui-smoke", "insights-ui-smoke"],
  },
  {
    name: "insights-ui-package",
    pattern: /^ui\/packages\/insights\//,
    lanes: ["ui", "ui-insights", "ui-insights-2", "generated", "insights-ui-smoke", "fleet-ui-smoke", "application-records"],
  },
  {
    name: "console-ui",
    pattern: /^(?:ui\/|sdk\/typescript\/)/,
    lanes: ["ui", "fleet-ui-smoke", "insights-ui-smoke", "application-records"],
  },
  {
    name: "hack-scripts",
    pattern: /^hack\//,
    lanes: ["go-test", "go-lint", "contracts", "application-records", "cluster-integration"],
  },
  {
    name: "demo-fixtures",
    pattern: /^demo\//,
    lanes: ["generated", "insights-ui-smoke", "ui-insights"],
  },
  {
    name: "plugins",
    pattern: /^plugins\//,
    lanes: ["contracts", "ui", "insights-ui-smoke"],
  },
];

export function classifyChanges({ eventName = "pull_request", ref = "", files = [], forceAll = false } = {}) {
  const mode = "shadow";
  if (forceAll) {
    return buildAllResult(mode, "rollback/override flag (--all or CI_SELECT_ALL=1) active", files);
  }
  if (eventName !== "pull_request" || ref === "refs/heads/master") {
    return buildAllResult(mode, `non-PR or master event (${eventName} ${ref || "default"}) requires full validation`, files);
  }
  if (!Array.isArray(files) || files.length === 0) {
    return buildAllResult(mode, "changed file list empty or unavailable; defaulting conservatively to all lanes", files);
  }

  const selected = new Set();
  const reasons = Object.fromEntries(ALL_LANES.map((lane) => [lane, []]));
  const unknownFiles = [];
  const globalFiles = [];

  for (const rawFile of files) {
    const file = String(rawFile).trim().replace(/^\.\//, "");
    if (!file) continue;
    if (GLOBAL_PATTERNS.some((re) => re.test(file))) {
      globalFiles.push(file);
      continue;
    }
    let matched = false;
    for (const rule of LANE_RULES) {
      if (rule.pattern.test(file)) {
        matched = true;
        for (const lane of rule.lanes) {
          selected.add(lane);
          reasons[lane].push(`${file} (${rule.name})`);
        }
      }
    }
    if (!matched) {
      unknownFiles.push(file);
    }
  }

  if (globalFiles.length > 0) {
    return buildAllResult(mode, `global/shared input changed: ${globalFiles.join(", ")}`, files);
  }
  if (unknownFiles.length > 0) {
    return buildAllResult(mode, `unmapped input changed (conservative fallback): ${unknownFiles.join(", ")}`, files);
  }

  const selectedLanes = ALL_LANES.filter((lane) => selected.has(lane));
  const omittedLanes = {};
  for (const lane of ALL_LANES) {
    if (!selected.has(lane)) {
      omittedLanes[lane] = `unaffected: none of [${files.join(", ")}] map to ${lane}`;
    }
  }
  return {
    mode,
    allSelected: selectedLanes.length === ALL_LANES.length,
    conservativeFallback: false,
    changedFiles: files,
    selectedLanes,
    omittedLanes,
    triggers: Object.fromEntries(selectedLanes.map((l) => [l, reasons[l]])),
  };
}

function buildAllResult(mode, reason, files) {
  return {
    mode,
    allSelected: true,
    conservativeFallback: true,
    reason,
    changedFiles: files,
    selectedLanes: [...ALL_LANES],
    omittedLanes: {},
    triggers: Object.fromEntries(ALL_LANES.map((l) => [l, [reason]])),
  };
}

export function formatGitHubOutputs(decision) {
  const selected = new Set(decision.selectedLanes || []);
  const lines = [
    `all_selected=${decision.allSelected ? "true" : "false"}`,
    `conservative_fallback=${decision.conservativeFallback ? "true" : "false"}`,
  ];
  for (const lane of ALL_LANES) {
    lines.push(`${lane}=${selected.has(lane) ? "true" : "false"}`);
  }
  return lines.join("\n") + "\n";
}

function main() {
  const args = process.argv.slice(2);
  let base = "";
  let eventName = process.env.GITHUB_EVENT_NAME || "pull_request";
  let ref = process.env.GITHUB_REF || "";
  let forceAll = process.env.CI_SELECT_ALL === "1";
  let githubOutput = false;
  const files = [];

  for (let i = 0; i < args.length; i++) {
    if (args[i] === "--all") forceAll = true;
    else if (args[i] === "--github-output") githubOutput = true;
    else if (args[i] === "--base") base = args[++i] || "";
    else if (args[i] === "--event") eventName = args[++i] || eventName;
    else if (args[i] === "--ref") ref = args[++i] || ref;
    else if (args[i] === "--files") {
      const csv = args[++i] || "";
      files.push(...csv.split(",").map((s) => s.trim()).filter(Boolean));
    }
  }

  if (files.length === 0 && base) {
    const out = execFileSync("git", ["diff", "--name-only", `${base}...HEAD`], { encoding: "utf8" });
    files.push(...out.split("\n").map((s) => s.trim()).filter(Boolean));
  }

  const decision = classifyChanges({ eventName, ref, files, forceAll });
  if (githubOutput) {
    process.stdout.write(formatGitHubOutputs(decision));
    return;
  }
  console.log(JSON.stringify(decision, null, 2));
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  main();
}
