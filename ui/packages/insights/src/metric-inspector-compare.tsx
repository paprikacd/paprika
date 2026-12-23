"use client"

import { useState } from "react"
import { Camera, RefreshCw, Upload } from "lucide-react"
import type { MetricSeriesMetadata } from "./client"
import { GammaButton } from "./gamma/button"
import { GammaTextarea } from "./gamma/input"
import {
  LIVE_BOUNDED_READER_SERIES_CAP,
  type CardinalityCaptureSnapshot,
  type CaptureCompleteness,
} from "./cardinality-comparison"
import { CardinalityComparisonView } from "./cardinality-comparison-view"
import "./lazy-style-boundary.css?metric-inspector-compare"
import styles from "./metric-inspector-compare.module.css"

export interface MetricInspectorCompareProps {
  providerId: string
  metric: string
  stats?: MetricSeriesMetadata
  loading: boolean
  onRefreshLive: () => void
}

const VALID_COMPLETENESS: ReadonlySet<string> = new Set<CaptureCompleteness>([
  "complete_capture",
  "exact_head_stats",
  "bounded_sample_lower_bound",
])

/**
 * Convert live bounded MetricSeriesMetadata into a truthful CardinalityCaptureSnapshot.
 * Truncated live metadata always records "bounded_sample_lower_bound" and never fabricates
 * synthetic series identities from per-label value summaries.
 */
export function snapshotFromSeriesMetadata(
  providerId: string,
  metric: string,
  stats: MetricSeriesMetadata,
  label: string,
  capturedAtUTC = new Date().toISOString(),
): CardinalityCaptureSnapshot {
  const distinctLabelValues: Record<string, number> = {}
  for (const item of stats.labels) {
    distinctLabelValues[item.name] = item.cardinality
  }
  const truncated = Boolean(stats.truncated || stats.labelsTruncated)
  return {
    id: `${providerId}-${metric}-${label.toLowerCase().replace(/[^a-z0-9]+/g, "-")}-${Date.now()}`,
    label,
    capturedAtUTC,
    scope: {
      provider: providerId,
      environment: stats.sample ? "sample" : "live",
      matcher: metric,
    },
    completeness: truncated ? "bounded_sample_lower_bound" : "complete_capture",
    readerCapApplied: stats.limit || LIVE_BOUNDED_READER_SERIES_CAP,
    metrics: [
      {
        metric,
        seriesCount: stats.count,
        distinctLabelValues,
        identities: [],
      },
    ],
  }
}

function isValidSnapshot(value: unknown): value is CardinalityCaptureSnapshot {
  if (!value || typeof value !== "object") return false
  const rec = value as Record<string, unknown>
  if (
    typeof rec.id !== "string" ||
    typeof rec.label !== "string" ||
    typeof rec.capturedAtUTC !== "string" ||
    typeof rec.completeness !== "string" ||
    !VALID_COMPLETENESS.has(rec.completeness) ||
    !rec.scope ||
    typeof rec.scope !== "object" ||
    !Array.isArray(rec.metrics)
  ) {
    return false
  }
  const scope = rec.scope as Record<string, unknown>
  return (
    typeof scope.provider === "string" &&
    typeof scope.environment === "string" &&
    typeof scope.matcher === "string"
  )
}

export function parseCardinalityComparePair(
  raw: string,
): { before: CardinalityCaptureSnapshot; after: CardinalityCaptureSnapshot } | { error: string } {
  let parsed: unknown
  try {
    parsed = JSON.parse(raw)
  } catch {
    return { error: "Could not parse JSON. Provide an object with \"before\" and \"after\" snapshots." }
  }
  if (!parsed || typeof parsed !== "object") {
    return { error: "Expected a JSON object containing \"before\" and \"after\" snapshots." }
  }
  const pair = parsed as Record<string, unknown>
  if (!isValidSnapshot(pair.before) || !isValidSnapshot(pair.after)) {
    return {
      error:
        "Both \"before\" and \"after\" must include id, label, capturedAtUTC, scope (provider/environment/matcher), completeness, and metrics.",
    }
  }
  return { before: pair.before, after: pair.after }
}

export function MetricInspectorCompare({
  providerId,
  metric,
  stats,
  loading,
  onRefreshLive,
}: MetricInspectorCompareProps) {
  const [before, setBefore] = useState<CardinalityCaptureSnapshot | null>(null)
  const [after, setAfter] = useState<CardinalityCaptureSnapshot | null>(null)
  const [importText, setImportText] = useState("")
  const [importError, setImportError] = useState<string | null>(null)

  const captureBefore = () => {
    if (!stats) return
    setBefore(snapshotFromSeriesMetadata(providerId, metric, stats, "Before (live capture)"))
    setImportError(null)
  }

  const captureAfter = () => {
    if (!stats) return
    setAfter(snapshotFromSeriesMetadata(providerId, metric, stats, "After (live capture)"))
    setImportError(null)
  }

  const applyImportedPair = () => {
    const result = parseCardinalityComparePair(importText)
    if ("error" in result) {
      setImportError(result.error)
      return
    }
    setBefore(result.before)
    setAfter(result.after)
    setImportError(null)
  }

  return (
    <div className={styles.comparePane} data-testid="metric-inspector-compare">
      <div className={styles.compareActions}>
        <GammaButton size="sm" variant="secondary" disabled={!stats || loading} onClick={captureBefore}>
          <Camera size={13} aria-hidden="true" />
          <span>{before ? "Recapture baseline" : "Capture baseline"}</span>
        </GammaButton>
        <GammaButton size="sm" variant="secondary" disabled={!stats || loading} onClick={captureAfter}>
          <Camera size={13} aria-hidden="true" />
          <span>{after ? "Recapture comparison" : "Capture comparison"}</span>
        </GammaButton>
        <GammaButton size="sm" variant="quiet" disabled={loading} onClick={onRefreshLive}>
          <RefreshCw size={13} aria-hidden="true" />
          <span>Refresh metadata</span>
        </GammaButton>
      </div>

      <p className={styles.compareMeta}>
        <span>Baseline: {before ? `${before.label} · ${before.metrics.reduce((s, m) => s + m.seriesCount, 0).toLocaleString()} series` : "not captured"}</span>
        <span>Comparison: {after ? `${after.label} · ${after.metrics.reduce((s, m) => s + m.seriesCount, 0).toLocaleString()} series` : "not captured"}</span>
      </p>

      <details className={styles.importBox}>
        <summary>
          <Upload size={13} aria-hidden="true" />
          <span>Import complete JSON capture pair (for full identity collision projection)</span>
        </summary>
        <div className={styles.importBody}>
          <GammaTextarea
            aria-label="Cardinality capture pair JSON"
            rows={4}
            placeholder='{"before": { ... }, "after": { ... }}'
            value={importText}
            onChange={(event) => setImportText(event.target.value)}
          />
          {importError && <p role="alert" className={styles.importError}>{importError}</p>}
          <div>
            <GammaButton size="sm" variant="secondary" disabled={!importText.trim()} onClick={applyImportedPair}>
              Load comparison JSON
            </GammaButton>
          </div>
        </div>
      </details>

      {before && after ? (
        <CardinalityComparisonView embedded before={before} after={after} />
      ) : (
        <p className={styles.status} role="status">
          Capture both a baseline and a comparison snapshot—or import a complete JSON capture pair—to inspect series inventory deltas and label-omission collisions. Live bounded metadata caps at {LIVE_BOUNDED_READER_SERIES_CAP.toLocaleString()} series.
        </p>
      )}
    </div>
  )
}
