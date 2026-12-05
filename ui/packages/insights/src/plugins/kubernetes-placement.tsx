"use client";

import { useEffect, useRef, useState, type CSSProperties } from "react";
import { hierarchy, treemap, type HierarchyRectangularNode } from "d3-hierarchy";
import { EmptyState } from "../chart-renderers";
import { formatMetricDetails } from "../chart-data";
import { useInsightsTheme } from "../insights-theme";
import { readableTextColor } from "../appearance";
import { seriesHex, seriesSlot } from "../series-palette";
import { statusToken } from "../status";
import { truncationNote } from "../truncation";
import type { WidgetRendererProps } from "../widget-registry";
import {
  placementConfigSchema,
  placementModel,
  type PlacementColorBy,
  type PlacementGroupBy,
  type PlacementNode,
  type PlacementPod,
} from "./kubernetes-data";
import type { TriggerEvent } from "../observation-owner";
import "../lazy-style-boundary.css?kubernetes";
import styles from "./kubernetes.module.css";
import { RESOURCE_UNIT, sampleTime, text, useObservations, useRoving, type Observation, type Observed } from "./kubernetes-observations";

/**
 * Workload placement treemap. Supports sizing by CPU or Memory requests, grouping by Zone → Node, Node,
 * Namespace, or Deployment, and coloring by Namespace, Node, Pod, or Node Pressure.
 */

const DEFAULT_HEIGHT = 276;

interface Tile {
  name: string;
  zone?: string;
  node?: string;
  groupKind?: "zone" | "namespace" | "deployment" | "pending" | "outside";
  groupMeta?: string;
  pod?: PlacementPod;
  free?: boolean;
  value?: number;
  children?: Tile[];
}

const leafKey = (tile: Tile) => `${tile.node ?? "pending"}|${tile.pod?.key ?? tile.name}`;

const podLabels = (pod: PlacementPod, node: string | undefined): Record<string, string> => ({
  ...(node ? { node } : {}),
  ...(pod.zone ? { zone: pod.zone } : {}),
  ...(pod.namespace ? { namespace: pod.namespace } : {}),
  ...(pod.deployment ? { deployment: pod.deployment } : {}),
  pod: pod.pod,
});

const GROUP_BY_LABEL: Record<PlacementGroupBy, string> = {
  zone: "Zone → Node",
  node: "Node",
  namespace: "Namespace",
  deployment: "Deployment",
};

const COLOR_BY_LABEL: Record<PlacementColorBy, string> = {
  namespace: "Namespace",
  node: "Node",
  pod: "Pod",
  pressure: "Node pressure",
};

export function KubernetesPlacement({ widget, result, embedded, onActivate, onContextChange }: WidgetRendererProps) {
  const { resolvedTheme } = useInsightsTheme();
  const config = placementConfigSchema.parse(widget.config ?? {});
  const { model } = placementModel(result, config);
  const interactive = !embedded;
  const decimals = widget.options?.decimals;
  const resource = model.resource;
  const groupBy = model.groupBy;
  const colorBy = model.colorBy;
  const unit = RESOURCE_UNIT[resource];
  const requestOf = (pod: PlacementPod) => (resource === "cpu" ? pod.cpuRequest : pod.memoryRequest);
  const allocatableOf = (node: PlacementNode) => (resource === "cpu" ? node.cpuAllocatable : node.memoryAllocatable);
  const at = sampleTime(result.series);
  const podTile = (pod: PlacementPod, node: string | undefined, value: number): Tile => ({ name: pod.pod, node, pod, value });

  const pendingTiles = model.pending.flatMap((pod) => {
    const request = requestOf(pod);
    return request !== null && request > 0 ? [podTile(pod, undefined, request)] : [];
  });
  const outsideTiles = model.outside.flatMap((pod) => {
    const request = requestOf(pod);
    return request !== null && request > 0 ? [podTile(pod, undefined, request)] : [];
  });

  const totalAllocatable = model.nodes.reduce((sum, node) => sum + (allocatableOf(node) ?? 0), 0);
  const groups: Tile[] = [];

  if (groupBy === "zone" || groupBy === "node") {
    const nodeTiles = model.nodes.flatMap((node): Tile[] => {
      const allocatable = allocatableOf(node);
      const pods = node.pods.flatMap((pod) => {
        const request = requestOf(pod);
        return request !== null && request > 0 ? [podTile(pod, node.node, request)] : [];
      });
      const requested = pods.reduce((sum, tile) => sum + (tile.value ?? 0), 0);
      const free = allocatable !== null && allocatable > requested ? allocatable - requested : 0;
      const children = [...pods, ...(free > 0 ? [{ name: "Unrequested", node: node.node, free: true, value: free }] : [])];
      if (!children.length) return [];
      return [{ name: node.node, node: node.node, zone: node.zone ?? undefined, children }];
    });

    if (groupBy === "zone" && nodeTiles.some(node => node.zone)) {
      const zones = new Map<string, Tile[]>();
      for (const node of nodeTiles) {
        const zone = node.zone ?? "No zone";
        zones.set(zone, [...(zones.get(zone) ?? []), node]);
      }
      for (const [zone, children] of zones) groups.push({ name: zone, zone, groupKind: "zone", children });
    } else {
      groups.push(...nodeTiles);
    }
  } else {
    // Group scheduled pods by namespace or deployment across the cluster.
    const grouped = new Map<string, { tiles: Tile[]; meta: Set<string>; total: number }>();
    let totalScheduledReq = 0;
    for (const node of model.nodes) {
      for (const pod of node.pods) {
        const request = requestOf(pod);
        if (request === null || request <= 0) continue;
        totalScheduledReq += request;
        const key = groupBy === "namespace"
          ? (pod.namespace || "default")
          : (pod.deployment || pod.namespace || "standalone");
        const entry = grouped.get(key) ?? { tiles: [], meta: new Set<string>(), total: 0 };
        entry.tiles.push(podTile(pod, node.node, request));
        entry.total += request;
        if (groupBy === "deployment" && pod.namespace) entry.meta.add(pod.namespace);
        if (groupBy === "namespace" && pod.node) entry.meta.add(pod.node);
        grouped.set(key, entry);
      }
    }
    const sortedGroups = [...grouped.entries()].sort((a, b) => b[1].total - a[1].total);
    for (const [name, entry] of sortedGroups) {
      const share = totalAllocatable > 0 ? ` · ${formatMetricDetails((entry.total / totalAllocatable) * 100, "%", 0)}` : "";
      const nsTag = groupBy === "deployment" && entry.meta.size === 1 ? ` (${[...entry.meta][0]})` : "";
      groups.push({
        name,
        groupKind: groupBy,
        groupMeta: `${name}${nsTag} · ${text(entry.total, unit, decimals)}${share}`,
        children: entry.tiles,
      });
    }
    const clusterFree = totalAllocatable > totalScheduledReq ? totalAllocatable - totalScheduledReq : 0;
    if (clusterFree > 0) {
      groups.push({ name: "Unrequested capacity", node: "cluster", free: true, value: clusterFree });
    }
  }

  if (pendingTiles.length) groups.push({ name: "Pending", groupKind: "pending", children: pendingTiles });
  if (outsideTiles.length) groups.push({ name: "Outside returned nodes", groupKind: "outside", children: outsideTiles });

  const root = hierarchy<Tile>({ name: "root", children: groups }).sum(tile => (tile.free || tile.pod ? tile.value ?? 0 : 0));
  const leaves = root.leaves().filter(leaf => leaf.data.pod || leaf.data.free);
  const podLeaves = leaves.filter(leaf => leaf.data.pod);

  const observations: Observation[] = podLeaves.map((leaf) => {
    const tile = leaf.data, pod = tile.pod!, request = tile.value ?? 0;
    const node = model.nodes.find(candidate => candidate.node === tile.node);
    const allocatable = node ? allocatableOf(node) : null;
    const labels = podLabels(pod, tile.node);
    const readiness = node?.ready === false ? " The node is not ready." : "";
    const otherResource = resource === "cpu"
      ? `Memory ${text(pod.memoryRequest, "B", decimals)}`
      : `CPU ${text(pod.cpuRequest, "cores", decimals)}`;
    const metaBits = [
      pod.namespace ? `ns: ${pod.namespace}` : "",
      pod.deployment ? `deploy: ${pod.deployment}` : "",
      tile.node ? `node: ${tile.node}` : "pending",
      pod.zone ? `zone: ${pod.zone}` : "",
    ].filter(Boolean).join(" · ");
    return {
      key: leafKey(tile),
      subject: pod.pod,
      unit,
      description: `${resource === "cpu" ? "CPU" : "Memory"} request on ${tile.node ?? "no node"}`,
      series: { name: pod.pod, labels, points: [{ timestamp: at, value: request }] },
      point: { timestamp: at, value: request },
      detail: (
        <span className={styles.detailList}>
          <span>
            {allocatable
              ? `${text((request / allocatable) * 100, "%", decimals)} of ${text(allocatable, unit, decimals)} allocatable on ${tile.node}.${readiness}`
              : `${tile.node ? "Node capacity unavailable." : "Not scheduled to a node."}${readiness}`}
          </span>
          <span>{otherResource}{metaBits ? ` · ${metaBits}` : ""}</span>
        </span>
      ),
      context: { series: pod.pod, labels },
    };
  });

  const { root: rootRef, observe, popover } = useObservations(observations, widget, interactive && widget.options?.showTooltip !== false);
  const roving = useRoving(rootRef, observations.length);
  const svgRef = useRef<HTMLDivElement>(null);
  const [size, setSize] = useState({ width: 600, height: DEFAULT_HEIGHT });
  useEffect(() => {
    const element = rootRef.current;
    if (!element) return;
    const measure = () => {
      const rect = element.getBoundingClientRect();
      const w = Math.round(rect.width);
      const h = Math.round(rect.height);
      if (w > 0) {
        const nextH = h >= 180 ? h : DEFAULT_HEIGHT;
        setSize(prev => (prev.width === w && prev.height === nextH ? prev : { width: w, height: nextH }));
      }
    };
    measure();
    const observer = typeof ResizeObserver === "undefined" ? undefined : new ResizeObserver(measure);
    observer?.observe(element);
    return () => observer?.disconnect();
  }, [result, rootRef]);
  const width = size.width;
  const height = size.height;

  if (!model.nodes.length && !model.pending.length && !model.outside.length) return <EmptyState />;
  const total = root.value ?? 0;
  if (!total) return <div className={`${styles.widget} ${styles.muted}`}>No requests or allocatable capacity to size the placement treemap.</div>;

  const layout = treemap<Tile>()
    .size([width, height])
    .paddingOuter(3)
    .paddingInner(2)
    .paddingTop(node => (node.children && node.depth >= 1 ? 18 : 0))(root);

  const nodeFrames = layout.descendants().filter(
    (node): node is HierarchyRectangularNode<Tile> & { children: NonNullable<Tile["children"]> } =>
      node.depth >= 1 && !!node.children && node.data.node !== undefined,
  );
  const groupFrames = layout.descendants().filter(
    node => node.depth >= 1 && !!node.children && node.data.node === undefined,
  );

  const pressureOf = (name: string | undefined) => model.nodes.find(node => node.node === name)?.pressure ?? null;
  const toneOf = (pressure: number | null) =>
    pressure === null
      ? "var(--gamma-chart-grid)"
      : pressure > 1
        ? statusToken("critical")
        : pressure >= model.pressureThreshold
          ? statusToken("warning")
          : "var(--gamma-chart-grid)";

  const showPods = config.showPods !== false;
  const notReadyNodes = model.nodes.filter(node => node.ready === false).length;
  const podIndex = new Map(podLeaves.map((leaf, index) => [leafKey(leaf.data), index]));

  // Stable category color indices for namespace and node coloring.
  const namespaceList = [...new Set(podLeaves.map(leaf => leaf.data.pod?.namespace || "default"))].sort();
  const nodeList = [...new Set(model.nodes.map(n => n.node))].sort();

  const resolveTileColor = (data: Tile, index: number): { fill: string; ink: string } => {
    const palette = widget.options?.palette;
    if (colorBy === "pressure") {
      const p = pressureOf(data.node);
      if (p === null) {
        const hex = resolvedTheme === "dark" ? "#475569" : "#94a3b8";
        return { fill: hex, ink: readableTextColor(hex) };
      }
      const hex = p > 1
        ? (resolvedTheme === "dark" ? "#ef4444" : "#dc2626")
        : p >= model.pressureThreshold
          ? (resolvedTheme === "dark" ? "#f59e0b" : "#d97706")
          : p >= 0.65
            ? (resolvedTheme === "dark" ? "#3b82f6" : "#2563eb")
            : (resolvedTheme === "dark" ? "#10b981" : "#059669");
      return { fill: hex, ink: readableTextColor(hex) };
    }
    let slot = index;
    if (colorBy === "namespace") {
      const ns = data.pod?.namespace || "default";
      const found = namespaceList.indexOf(ns);
      if (found >= 0) slot = found;
    } else if (colorBy === "node" && data.node) {
      const found = nodeList.indexOf(data.node);
      if (found >= 0) slot = found;
    }
    const hex = seriesHex(slot, resolvedTheme, palette);
    return { fill: seriesSlot(slot, palette), ink: readableTextColor(hex) };
  };

  const maxChars = (size: number) => Math.max(0, Math.floor((size - 10) / 6.7));
  const clip = (value: string, size: number) => {
    const max = maxChars(size);
    return value.length > max && max > 1 ? `${value.slice(0, max - 1)}…` : value;
  };
  const nodeLabel = (name: string, suffix: string, size: number) => {
    const full = `${name}${suffix}`, room = maxChars(size) - suffix.length;
    return full.length <= maxChars(size) ? full : room >= 3 ? `${name.slice(0, room - 1)}…${suffix}` : clip(full, size);
  };

  const tile = (leaf: HierarchyRectangularNode<Tile>) => {
    const data = leaf.data, x = leaf.x0, y = leaf.y0, w = leaf.x1 - leaf.x0, h = leaf.y1 - leaf.y0;
    if (data.free) {
      return (
        <g key={`free-${data.node ?? "cluster"}`} role="img" aria-label={`${data.node ?? "Cluster"}: ${text(data.value ?? null, unit, decimals)} unrequested`}>
          <rect x={x} y={y} width={w} height={h} rx={3} fill="var(--gamma-chart-empty)" fillOpacity={0.38} stroke="var(--gamma-chart-grid)" strokeDasharray="3 3" />
          {w >= 64 && h >= 20 && (
            <text x={x + 6} y={y + 14} fontSize="11" fill="var(--gamma-muted)" pointerEvents="none">
              {clip(`Unrequested · ${text(data.value ?? null, unit, decimals)}`, w)}
            </text>
          )}
        </g>
      );
    }
    const index = podIndex.get(leafKey(data)) ?? 0;
    const observed: Observed | undefined = observe(leafKey(data));
    const label = `${data.pod!.pod}: ${text(data.value ?? null, unit, decimals)}${data.node ? ` on ${data.node}` : " (pending)"}`;
    const { fill, ink } = resolveTileColor(data, index);
    const valueLine = `${text(data.value ?? null, unit, decimals)}${
      groupBy === "namespace" || groupBy === "deployment"
        ? (data.node ? ` · ${data.node}` : " · pending")
        : (data.pod?.namespace ? ` · ${data.pod.namespace}` : "")
    }`;
    const shape = (
      <>
        <rect x={x} y={y} width={w} height={h} rx={3} style={{ fill }} stroke="var(--gamma-chart-empty)" strokeWidth={1} />
        {showPods && w >= 48 && h >= 18 && (
          <text x={x + 6} y={y + 13} fontSize="11" fontWeight={600} fill={ink} pointerEvents="none">
            {clip(data.pod!.pod, w)}
          </text>
        )}
        {showPods && w >= 66 && h >= 33 && (
          <text x={x + 6} y={y + 26} fontSize="10" fill={ink} fillOpacity={0.84} pointerEvents="none">
            {clip(valueLine, w)}
          </text>
        )}
      </>
    );
    if (!interactive) return <g key={leafKey(data)} role="img" aria-label={label}>{shape}</g>;
    const trigger = observed?.trigger;
    const context = { series: data.pod!.pod, labels: podLabels(data.pod!, data.node) };
    const activate = (event: TriggerEvent) => { (onActivate ?? onContextChange)?.(context); trigger?.onClick(event); };
    const keys = roving(index, activate);
    return (
      <g
        key={leafKey(data)}
        role="button"
        aria-label={label}
        className={styles.svgMark}
        data-observation={observed?.index}
        tabIndex={keys.tabIndex}
        data-roving={keys["data-roving"]}
        onKeyDown={keys.onKeyDown}
        onPointerEnter={trigger?.onPointerEnter}
        onPointerLeave={trigger?.onPointerLeave}
        onFocus={event => { keys.onFocus(); onContextChange?.(context); trigger?.onFocus(event); }}
        onBlur={trigger?.onBlur}
        onClick={activate}
      >
        {shape}
      </g>
    );
  };

  const frameStyle: CSSProperties = { fill: "none" };
  return (
    <div ref={svgRef} className={styles.widget} data-kubernetes="placement" data-group-by={groupBy} data-resource={resource}>
      <div ref={rootRef} className={styles.plot}>
        <svg width={width} height={height} viewBox={`0 0 ${width} ${height}`} role="group" aria-label={`${widget.title} placement`}>
          {groupFrames.map(group => {
            const w = group.x1 - group.x0;
            const h = group.y1 - group.y0;
            const framed = group.data.groupKind === "namespace" || group.data.groupKind === "deployment" || group.data.groupKind === "pending";
            const heading = group.data.groupMeta ?? group.data.zone ?? group.data.name;
            return (
              <g key={`group-${group.data.name}`}>
                {framed && (
                  <rect
                    x={group.x0}
                    y={group.y0}
                    width={w}
                    height={h}
                    rx={3}
                    style={frameStyle}
                    stroke="var(--gamma-chart-grid)"
                    strokeWidth={1}
                    strokeDasharray={group.data.groupKind === "pending" ? "4 2" : undefined}
                    pointerEvents="none"
                  />
                )}
                {w >= 54 && (
                  <text x={group.x0 + 5} y={group.y0 + 13} fontSize="11" fontWeight={600} fill="var(--gamma-ink)" pointerEvents="none">
                    {clip(heading, w)}
                  </text>
                )}
              </g>
            );
          })}
          {nodeFrames.map(node => {
            const pressure = pressureOf(node.data.node);
            const notReady = model.nodes.find(candidate => candidate.node === node.data.node)?.ready === false;
            const w = node.x1 - node.x0;
            return (
              <g key={`node-${node.data.node}`}>
                <rect
                  x={node.x0}
                  y={node.y0}
                  width={w}
                  height={node.y1 - node.y0}
                  style={frameStyle}
                  stroke={toneOf(pressure)}
                  strokeWidth={pressure !== null && pressure >= model.pressureThreshold ? 1.5 : 1}
                  strokeDasharray={notReady ? "4 2" : undefined}
                  rx={3}
                  pointerEvents="none"
                />
                {w >= 54 && (
                  <text x={node.x0 + 5} y={node.y0 + 13} fontSize="11" fill="var(--gamma-ink)" pointerEvents="none">
                    {nodeLabel(
                      node.data.node ?? "",
                      `${pressure === null ? "" : ` · ${formatMetricDetails(pressure * 100, "%", decimals)}`}${notReady ? " · not ready" : ""}`,
                      w,
                    )}
                  </text>
                )}
              </g>
            );
          })}
          {layout.leaves().map(leaf => tile(leaf))}
        </svg>
      </div>
      <div className={styles.footer}>
        <span>Sized by {resource === "cpu" ? "CPU" : "Memory"}</span>
        <span>Grouped by {GROUP_BY_LABEL[groupBy]}</span>
        <span>Colored by {COLOR_BY_LABEL[colorBy]}</span>
        {model.hiddenNodes > 0 && <span>Showing {model.nodes.length} of {model.totalNodes} nodes</span>}
        <span>{model.pending.length} pending {model.pending.length === 1 ? "pod" : "pods"}</span>
        {notReadyNodes > 0 && <span>{notReadyNodes} {notReadyNodes === 1 ? "node" : "nodes"} not ready</span>}
        {model.outside.length > 0 && <span>{model.outside.length} outside returned nodes</span>}
        {truncationNote(result) && <span>{truncationNote(result)}</span>}
      </div>
      {popover}
    </div>
  );
}
