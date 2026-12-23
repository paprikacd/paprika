/**
 * Pure analytical model and union-locked layout engine for #228
 * (F12 Observed dependency changes across two windows).
 *
 * Guarantees:
 * - Canonical node & edge identity retains service + environment + provider.
 * - Deterministic layout is computed once over the union graph so before/after
 *   node coordinates and camera remain strictly identical across comparison.
 * - Bounds match the existing pipeline-topology renderer (64 nodes, 200 edges)
 *   and disclose any collapsed nodes/edges explicitly.
 * - Missing edges are labelled "no_longer_observed" ("No longer observed"),
 *   never "deleted" or "zero traffic".
 * - Metric deltas are emitted only when metric definition, unit, and population
 *   match across both windows.
 */

export const MAX_DEPENDENCY_NODES = 64;
export const MAX_DEPENDENCY_EDGES = 200;

export interface CanonicalServiceIdentity {
  service: string;
  environment: string;
  provider: string;
}

export interface EdgeMetricMeasurement {
  definition: string;
  unit: string;
  population: string;
  value: number;
}

export interface ObservedDependencyEdgeInput {
  source: CanonicalServiceIdentity;
  target: CanonicalServiceIdentity;
  metric?: EdgeMetricMeasurement;
}

export interface WindowProvenance {
  label: string;
  samplingPolicy?: string;
  pairingFailures?: number;
  partialCoverage?: boolean;
  coverageNote?: string;
}

export interface DependencyComparisonInput {
  beforeWindow: WindowProvenance;
  afterWindow: WindowProvenance;
  beforeEdges: readonly ObservedDependencyEdgeInput[];
  afterEdges: readonly ObservedDependencyEdgeInput[];
  selectedPathServices?: readonly string[];
  maxNodes?: number;
  maxEdges?: number;
}

export type EdgeChangeStatus =
  | "persisting"
  | "changed"
  | "newly_observed"
  | "no_longer_observed";

export interface PositionedDependencyNode {
  canonicalId: string;
  identity: CanonicalServiceIdentity;
  layer: number;
  /** Union-locked SVG coordinates — identical in before and after graphs. */
  x: number;
  y: number;
  presentBefore: boolean;
  presentAfter: boolean;
}

export interface EdgeMetricDelta {
  compatible: boolean;
  beforeValue?: number;
  afterValue?: number;
  delta?: number;
  unit?: string;
  definition?: string;
  incompatibilityReason?: string;
}

export interface ComparedDependencyEdge {
  canonicalKey: string;
  sourceId: string;
  targetId: string;
  source: CanonicalServiceIdentity;
  target: CanonicalServiceIdentity;
  presentBefore: boolean;
  presentAfter: boolean;
  status: EdgeChangeStatus;
  changeSymbol: "+" | "−" | "Δ" | "—";
  metricDelta: EdgeMetricDelta | null;
}

export interface PathEvidenceSummary {
  nodeIds: string[];
  labels: string[];
  edges: ComparedDependencyEdge[];
  relatedNoLongerObserved: ComparedDependencyEdge[];
  observedBefore: boolean;
  observedAfter: boolean;
  summaryStatus: EdgeChangeStatus | "mixed";
}

export interface DependencyComparisonResult {
  beforeWindow: WindowProvenance;
  afterWindow: WindowProvenance;
  windowEligible: boolean;
  eligibilityNotes: string[];
  nodes: PositionedDependencyNode[];
  edges: ComparedDependencyEdge[];
  counts: {
    before: number;
    after: number;
    persisting: number;
    changed: number;
    newlyObserved: number;
    noLongerObserved: number;
  };
  limits: {
    maxNodes: number;
    maxEdges: number;
    collapsedNodes: number;
    collapsedEdges: number;
  };
  canvas: {
    width: number;
    height: number;
  };
  defaultPath: PathEvidenceSummary | null;
}

export function canonicalNodeKey(id: CanonicalServiceIdentity): string {
  return `${id.provider}::${id.environment}::${id.service}`;
}

export function canonicalEdgeKey(
  source: CanonicalServiceIdentity,
  target: CanonicalServiceIdentity,
): string {
  return `${canonicalNodeKey(source)}->${canonicalNodeKey(target)}`;
}

function evaluateMetricDelta(
  before?: EdgeMetricMeasurement,
  after?: EdgeMetricMeasurement,
): EdgeMetricDelta | null {
  if (!before && !after) return null;
  if (!before || !after) {
    return {
      compatible: false,
      beforeValue: before?.value,
      afterValue: after?.value,
      unit: (after ?? before)!.unit,
      definition: (after ?? before)!.definition,
      incompatibilityReason: "Metric present in only one comparison window.",
    };
  }
  if (before.definition !== after.definition) {
    return {
      compatible: false,
      incompatibilityReason: `Metric definition differs (${before.definition} vs ${after.definition}).`,
    };
  }
  if (before.unit !== after.unit) {
    return {
      compatible: false,
      incompatibilityReason: `Unit differs (${before.unit} vs ${after.unit}).`,
    };
  }
  if (before.population !== after.population) {
    return {
      compatible: false,
      incompatibilityReason: `Population differs (${before.population} vs ${after.population}).`,
    };
  }
  const delta = Math.round((after.value - before.value) * 1000) / 1000;
  return {
    compatible: true,
    beforeValue: before.value,
    afterValue: after.value,
    delta,
    unit: after.unit,
    definition: after.definition,
  };
}

/**
 * Computes deterministic, union-locked node coordinates so Before and After graphs
 * share identical geometry and camera. Cycles are broken deterministically via topological
 * depth capping.
 */
function layoutUnionNodes(
  nodeEntries: readonly {
    canonicalId: string;
    identity: CanonicalServiceIdentity;
    presentBefore: boolean;
    presentAfter: boolean;
  }[],
  edges: readonly ComparedDependencyEdge[],
): { nodes: PositionedDependencyNode[]; width: number; height: number } {
  const incoming = new Map<string, Set<string>>();
  const outgoing = new Map<string, Set<string>>();
  for (const node of nodeEntries) {
    incoming.set(node.canonicalId, new Set());
    outgoing.set(node.canonicalId, new Set());
  }
  for (const edge of edges) {
    if (incoming.has(edge.targetId) && outgoing.has(edge.sourceId) && edge.sourceId !== edge.targetId) {
      incoming.get(edge.targetId)!.add(edge.sourceId);
      outgoing.get(edge.sourceId)!.add(edge.targetId);
    }
  }

  // Deterministic longest-path layering from roots (capped to handle cycles safely).
  const layer = new Map<string, number>();
  const sortedIds = nodeEntries.map((n) => n.canonicalId);
  for (const id of sortedIds) layer.set(id, 0);

  const maxPasses = Math.max(1, sortedIds.length);
  for (let pass = 0; pass < maxPasses; pass += 1) {
    let changed = false;
    for (const edge of edges) {
      if (edge.sourceId === edge.targetId) continue;
      const srcL = layer.get(edge.sourceId);
      const tgtL = layer.get(edge.targetId);
      if (srcL === undefined || tgtL === undefined) continue;
      const candidate = Math.min(sortedIds.length - 1, srcL + 1);
      if (candidate > tgtL) {
        layer.set(edge.targetId, candidate);
        changed = true;
      }
    }
    if (!changed) break;
  }

  const byLayer = new Map<number, typeof nodeEntries[number][]>();
  for (const node of nodeEntries) {
    const l = layer.get(node.canonicalId) ?? 0;
    const bucket = byLayer.get(l) ?? [];
    bucket.push(node);
    byLayer.set(l, bucket);
  }

  const layers = [...byLayer.keys()].sort((a, b) => a - b);
  const maxCols = Math.max(1, ...layers.map((l) => byLayer.get(l)!.length));
  const colSpacing = 124;
  const rowSpacing = 66;
  const padX = 72;
  const padY = 34;
  const width = Math.max(360, padX * 2 + (maxCols - 1) * colSpacing);
  const height = Math.max(210, padY * 2 + Math.max(1, layers.length - 1) * rowSpacing);

  const positioned: PositionedDependencyNode[] = [];
  for (const l of layers) {
    const bucket = byLayer.get(l)!;
    const rowWidth = (bucket.length - 1) * colSpacing;
    const startX = (width - rowWidth) / 2;
    const y = padY + l * rowSpacing;
    bucket.forEach((node, idx) => {
      positioned.push({
        canonicalId: node.canonicalId,
        identity: node.identity,
        layer: l,
        x: Math.round(startX + idx * colSpacing),
        y: Math.round(y),
        presentBefore: node.presentBefore,
        presentAfter: node.presentAfter,
      });
    });
  }

  return { nodes: positioned, width, height };
}

export function buildPathEvidence(
  serviceNames: readonly string[],
  nodes: readonly PositionedDependencyNode[],
  edges: readonly ComparedDependencyEdge[],
): PathEvidenceSummary | null {
  if (serviceNames.length < 2) return null;
  const pathNodes: PositionedDependencyNode[] = [];
  for (const name of serviceNames) {
    const match = nodes.find((n) => n.identity.service === name || n.canonicalId === name);
    if (!match) return null;
    pathNodes.push(match);
  }
  const pathEdges: ComparedDependencyEdge[] = [];
  for (let i = 0; i < pathNodes.length - 1; i += 1) {
    const src = pathNodes[i]!;
    const tgt = pathNodes[i + 1]!;
    const edge = edges.find((e) => e.sourceId === src.canonicalId && e.targetId === tgt.canonicalId);
    if (edge) pathEdges.push(edge);
  }
  if (pathEdges.length === 0) return null;

  const firstId = pathNodes[0]!.canonicalId;
  const lastId = pathNodes[pathNodes.length - 1]!.canonicalId;
  const relatedNoLongerObserved = edges.filter(
    (e) =>
      e.status === "no_longer_observed" &&
      ((e.sourceId === firstId && e.targetId === lastId) ||
        pathNodes.some((n) => n.canonicalId === e.sourceId)),
  );

  const observedBefore = pathEdges.every((e) => e.presentBefore);
  const observedAfter = pathEdges.every((e) => e.presentAfter);
  const statuses = new Set(pathEdges.map((e) => e.status));
  const summaryStatus = statuses.size === 1 ? pathEdges[0]!.status : "mixed";

  return {
    nodeIds: pathNodes.map((n) => n.canonicalId),
    labels: pathNodes.map((n) => n.identity.service),
    edges: pathEdges,
    relatedNoLongerObserved,
    observedBefore,
    observedAfter,
    summaryStatus,
  };
}

export function compareDependencyWindows(
  input: DependencyComparisonInput,
): DependencyComparisonResult {
  const maxNodes = Math.min(MAX_DEPENDENCY_NODES, Math.max(2, input.maxNodes ?? MAX_DEPENDENCY_NODES));
  const maxEdges = Math.min(MAX_DEPENDENCY_EDGES, Math.max(1, input.maxEdges ?? MAX_DEPENDENCY_EDGES));

  const beforeMap = new Map<string, ObservedDependencyEdgeInput>();
  const afterMap = new Map<string, ObservedDependencyEdgeInput>();
  const unionOrder: string[] = [];

  for (const edge of input.beforeEdges) {
    const key = canonicalEdgeKey(edge.source, edge.target);
    if (!beforeMap.has(key)) {
      beforeMap.set(key, edge);
      unionOrder.push(key);
    }
  }
  for (const edge of input.afterEdges) {
    const key = canonicalEdgeKey(edge.source, edge.target);
    if (!afterMap.has(key)) {
      afterMap.set(key, edge);
      if (!beforeMap.has(key)) unionOrder.push(key);
    }
  }

  const allCompared: ComparedDependencyEdge[] = unionOrder.map((key) => {
    const b = beforeMap.get(key);
    const a = afterMap.get(key);
    const sample = a ?? b!;
    const presentBefore = b !== undefined;
    const presentAfter = a !== undefined;
    // Seen in one window only, a connection still keeps the one value it had, with nothing to compare it with.
    const metricDelta = evaluateMetricDelta(b?.metric, a?.metric);

    let status: EdgeChangeStatus;
    let changeSymbol: "+" | "−" | "Δ" | "—";
    if (!presentBefore && presentAfter) {
      status = "newly_observed";
      changeSymbol = "+";
    } else if (presentBefore && !presentAfter) {
      status = "no_longer_observed";
      changeSymbol = "−";
    } else if (metricDelta?.compatible && metricDelta.delta !== 0) {
      status = "changed";
      changeSymbol = "Δ";
    } else {
      status = "persisting";
      changeSymbol = "—";
    }

    return {
      canonicalKey: key,
      sourceId: canonicalNodeKey(sample.source),
      targetId: canonicalNodeKey(sample.target),
      source: sample.source,
      target: sample.target,
      presentBefore,
      presentAfter,
      status,
      changeSymbol,
      metricDelta,
    };
  });

  // Collect union nodes in stable encounter order, then enforce renderer caps cleanly.
  const nodeMap = new Map<
    string,
    {
      canonicalId: string;
      identity: CanonicalServiceIdentity;
      presentBefore: boolean;
      presentAfter: boolean;
    }
  >();
  const touchNode = (
    identity: CanonicalServiceIdentity,
    inBefore: boolean,
    inAfter: boolean,
  ) => {
    const id = canonicalNodeKey(identity);
    const existing = nodeMap.get(id);
    if (existing) {
      existing.presentBefore = existing.presentBefore || inBefore;
      existing.presentAfter = existing.presentAfter || inAfter;
    } else {
      nodeMap.set(id, {
        canonicalId: id,
        identity,
        presentBefore: inBefore,
        presentAfter: inAfter,
      });
    }
  };
  for (const edge of allCompared) {
    touchNode(edge.source, edge.presentBefore, edge.presentAfter);
    touchNode(edge.target, edge.presentBefore, edge.presentAfter);
  }

  const allNodes = [...nodeMap.values()];
  const retainedNodes = allNodes.slice(0, maxNodes);
  const retainedNodeIds = new Set(retainedNodes.map((n) => n.canonicalId));
  const nodeFilteredEdges = allCompared.filter(
    (e) => retainedNodeIds.has(e.sourceId) && retainedNodeIds.has(e.targetId),
  );
  const retainedEdges = nodeFilteredEdges.slice(0, maxEdges);

  const collapsedNodes = Math.max(0, allNodes.length - retainedNodes.length);
  const collapsedEdges = Math.max(0, allCompared.length - retainedEdges.length);

  const layout = layoutUnionNodes(retainedNodes, retainedEdges);

  const eligibilityNotes: string[] = [];
  if (input.beforeWindow.samplingPolicy !== input.afterWindow.samplingPolicy) {
    eligibilityNotes.push(
      `Sampling policy differs: before (${input.beforeWindow.samplingPolicy ?? "unspecified"}) vs after (${input.afterWindow.samplingPolicy ?? "unspecified"}).`,
    );
  }
  if ((input.beforeWindow.pairingFailures ?? 0) > 0 || (input.afterWindow.pairingFailures ?? 0) > 0) {
    eligibilityNotes.push(
      `Trace span pairing failures recorded (before: ${input.beforeWindow.pairingFailures ?? 0}, after: ${input.afterWindow.pairingFailures ?? 0}).`,
    );
  }
  if (input.beforeWindow.partialCoverage || input.afterWindow.partialCoverage) {
    eligibilityNotes.push(
      "At least one window has partial telemetry coverage; absence of an edge does not prove zero traffic.",
    );
  }

  const counts = {
    before: beforeMap.size,
    after: afterMap.size,
    persisting: allCompared.filter((e) => e.status === "persisting").length,
    changed: allCompared.filter((e) => e.status === "changed").length,
    newlyObserved: allCompared.filter((e) => e.status === "newly_observed").length,
    noLongerObserved: allCompared.filter((e) => e.status === "no_longer_observed").length,
  };

  const defaultPath = input.selectedPathServices
    ? buildPathEvidence(input.selectedPathServices, layout.nodes, retainedEdges)
    : null;

  return {
    beforeWindow: input.beforeWindow,
    afterWindow: input.afterWindow,
    windowEligible: eligibilityNotes.length === 0,
    eligibilityNotes,
    nodes: layout.nodes,
    edges: retainedEdges,
    counts,
    limits: {
      maxNodes,
      maxEdges,
      collapsedNodes,
      collapsedEdges,
    },
    canvas: {
      width: layout.width,
      height: layout.height,
    },
    defaultPath,
  };
}

/**
 * Exact canonical F12 fixture from docs/design/feature-catalogue/fixtures/f12.json:
 * Before (09:00–09:15 UTC): 5 edges; After (09:15–09:30 UTC): 6 edges;
 * 4 persisting, 2 newly observed (payment→risk, risk→bank), 1 no longer observed (payment→bank).
 */
export function createF12DependencyComparisonFixture(): DependencyComparisonInput {
  const id = (service: string): CanonicalServiceIdentity => ({
    service,
    environment: "production",
    provider: "tempo:prod-eu-west-1",
  });

  return {
    beforeWindow: {
      label: "09:00–09:15 UTC",
      samplingPolicy: "10% head-sampled traces",
      pairingFailures: 0,
      partialCoverage: false,
    },
    afterWindow: {
      label: "09:15–09:30 UTC",
      samplingPolicy: "10% head-sampled traces",
      pairingFailures: 0,
      partialCoverage: false,
    },
    beforeEdges: [
      { source: id("checkout"), target: id("payment") },
      { source: id("checkout"), target: id("inventory") },
      { source: id("checkout"), target: id("orders") },
      { source: id("payment"), target: id("bank") },
      { source: id("orders"), target: id("fulfilment") },
    ],
    afterEdges: [
      { source: id("checkout"), target: id("payment") },
      { source: id("checkout"), target: id("inventory") },
      { source: id("checkout"), target: id("orders") },
      { source: id("orders"), target: id("fulfilment") },
      { source: id("payment"), target: id("risk") },
      { source: id("risk"), target: id("bank") },
    ],
    selectedPathServices: ["payment", "risk", "bank"],
  };
}
