export type InsightsDashboardId =
  | 'service-investigation'
  | 'edge-watch'
  | 'reliability-slo'
  | 'capacity-gallery';

export type InsightsTimeRange = '30m' | '1h' | '6h' | '24h';

export interface SignalSample {
  timestamp: string; // HH:MM UTC
  p50: number | null;
  p95: number | null;
  p99: number | null;
  throughput: number | null; // req/s
  errorRatio: number | null; // %
  ingressMbps: number | null;
  egressMbps: number | null;
  ok2xx: number;
  warn4xx: number;
  err5xx: number;
  burn1h: number;
  burn6h: number;
}

export interface TraceRow {
  startUtc: string;
  traceId: string;
  service: string;
  operation: string;
  durationMs: number;
  status: 'OK' | 'Error';
  coverage: 'Complete' | 'Partial';
}

export interface GeoPopPoint {
  id: string;
  city: string;
  region: string;
  lon: number; // -180..180
  lat: number; // -90..90
  rps: number;
  p95Ms: number;
  blockedPct: number;
  status: 'ok' | 'warning' | 'critical';
}

export interface HeatmapRow {
  bucketLabel: string;
  cells: Array<number | null>; // density 0..100 or null for missing sample
}

export interface CalendarDay {
  date: string; // YYYY-MM-DD
  dayNum: number;
  status: 'ok' | 'warning' | 'critical' | 'missing';
  incidents: number;
  downtimeMin: number;
}

export interface HoneycombService {
  id: string;
  name: string;
  namespace: string;
  p95Ms: number;
  errorPct: number;
  status: 'ok' | 'warning' | 'critical' | 'missing';
}

export interface CapacityBarItem {
  name: string;
  namespace: string;
  used: number;
  requested: number;
  limit: number;
  unit: string;
}

export interface SloCardData {
  id: string;
  title: string;
  objectivePct: number;
  achievedPct: number;
  budgetRemainingPct: number;
  burnRate: number;
  windowLabel: string;
  status: 'ok' | 'warning' | 'critical';
}

export interface InsightsDataset {
  service: string;
  environment: string;
  range: InsightsTimeRange;
  releaseAnnotationIndex: number;
  releaseLabel: string;
  missingRange: [number, number];
  samples: SignalSample[];
  traces: TraceRow[];
  geoPops: GeoPopPoint[];
  heatmapBuckets: HeatmapRow[];
  calendarDays: CalendarDay[];
  honeycomb: HoneycombService[];
  capacityBars: CapacityBarItem[];
  slos: SloCardData[];
  allocations: Array<{ label: string; value: number; colorVar: string }>;
}

/**
 * Formats a metric value cleanly without floating-point noise (per DESIGN.md Number display).
 */
export function formatMetricNumber(value: number | null, decimals = 0, unit = ''): string {
  if (value === null || Number.isNaN(value)) return '—';
  const rounded =
    decimals === 0 ? Math.round(value).toLocaleString('en-US') : value.toFixed(decimals);
  return unit ? `${rounded} ${unit}` : rounded;
}

export function clampCursorIndex(index: number, length: number): number {
  if (length <= 0) return 0;
  return Math.max(0, Math.min(length - 1, index));
}

function seededWave(seed: number, i: number): number {
  const x = Math.sin(seed * 13.7 + i * 0.73) * 43758.5453;
  return x - Math.floor(x);
}

export function buildInsightsDataset(
  service: string,
  environment: string,
  range: InsightsTimeRange,
  tickOffset = 0
): InsightsDataset {
  const svcBias =
    service === 'payments-api' ? 1.18 : service === 'deephost-router' ? 0.72 : 1.0;
  const envBias = environment === 'Staging' ? 0.65 : 1.0;
  const stepMinutes = range === '30m' ? 1 : range === '1h' ? 2 : range === '6h' ? 12 : 48;
  const count = 31;
  const baseMinute = 10 * 60 + tickOffset * stepMinutes;

  const releaseIdx = 12;
  const spikeIdx = 18;
  const missingStart = 22;
  const missingEnd = 24;

  const samples: SignalSample[] = [];
  for (let i = 0; i < count; i++) {
    const totalMin = baseMinute + i * stepMinutes;
    const hh = String(Math.floor((totalMin / 60) % 24)).padStart(2, '0');
    const mm = String(totalMin % 60).padStart(2, '0');
    const timestamp = `${hh}:${mm}`;

    const isMissing = i >= missingStart && i <= missingEnd;
    const distFromSpike = Math.abs(i - spikeIdx);
    const spikeFactor = Math.exp(-(distFromSpike * distFromSpike) / 6.5);
    const noiseA = (seededWave(1 + tickOffset, i) - 0.5) * 14;
    const noiseB = (seededWave(2 + tickOffset, i) - 0.5) * 26;
    const noiseC = (seededWave(3 + tickOffset, i) - 0.5) * 44;

    const p50 = isMissing
      ? null
      : Math.round((96 + spikeFactor * 36 + noiseA) * svcBias);
    const p95 = isMissing
      ? null
      : Math.round((188 + spikeFactor * 114 + noiseB) * svcBias);
    const p99 = isMissing
      ? null
      : Math.round((308 + spikeFactor * 218 + noiseC) * svcBias);

    const throughput = isMissing
      ? null
      : Math.round((1180 + Math.sin(i * 0.25) * 65 + spikeFactor * 95 + noiseB) * envBias);

    const errorRatio = isMissing
      ? null
      : Number(
          Math.max(
            0.04,
            (0.14 + spikeFactor * 0.34 + (seededWave(4, i) - 0.5) * 0.06) * svcBias
          ).toFixed(2)
        );

    const ingressMbps = isMissing
      ? null
      : Number(((340 + Math.sin(i * 0.3) * 45 + spikeFactor * 82) * envBias).toFixed(1));
    const egressMbps = isMissing
      ? null
      : Number(((265 + Math.cos(i * 0.28) * 38 + spikeFactor * 54) * envBias).toFixed(1));

    const totalReqs = Math.round((1200 + Math.sin(i * 0.25) * 80) * envBias);
    const err5xx = Math.max(2, Math.round(totalReqs * ((errorRatio ?? 0.15) / 100)));
    const warn4xx = Math.round(totalReqs * 0.024);
    const ok2xx = Math.max(0, totalReqs - err5xx - warn4xx);

    const burn1h = Number((0.9 + spikeFactor * 6.4 + seededWave(5, i) * 0.4).toFixed(2));
    const burn6h = Number((0.75 + spikeFactor * 2.2 + seededWave(6, i) * 0.2).toFixed(2));

    samples.push({
      timestamp,
      p50,
      p95,
      p99,
      throughput,
      errorRatio,
      ingressMbps,
      egressMbps,
      ok2xx,
      warn4xx,
      err5xx,
      burn1h,
      burn6h,
    });
  }

  const traces: TraceRow[] = [
    {
      startUtc: `${samples[spikeIdx].timestamp}:04`,
      traceId: '7f9a2e6d6b0a',
      service,
      operation: service === 'payments-api' ? 'POST /v1/charges' : 'POST /checkouts',
      durationMs: samples[spikeIdx].p99 ?? 511,
      status: 'Error',
      coverage: 'Complete',
    },
    {
      startUtc: `${samples[spikeIdx].timestamp}:11`,
      traceId: '2b3c8d1f9e77',
      service,
      operation: service === 'payments-api' ? 'POST /v1/ledger/commit' : 'POST /payments/authorize',
      durationMs: samples[spikeIdx].p95 ?? 284,
      status: 'OK',
      coverage: 'Partial',
    },
    {
      startUtc: `${samples[spikeIdx].timestamp}:19`,
      traceId: 'a9e0c4b3d118',
      service: 'orders-api',
      operation: 'GET /v1/orders/quote',
      durationMs: Math.round((samples[spikeIdx].p50 ?? 126) * 1.1),
      status: 'OK',
      coverage: 'Complete',
    },
    {
      startUtc: `${samples[releaseIdx].timestamp}:42`,
      traceId: '4d12f8a00c3e',
      service: 'deephost-router',
      operation: 'ROUTE /edge/upstream',
      durationMs: 74,
      status: 'OK',
      coverage: 'Complete',
    },
    {
      startUtc: `${samples[releaseIdx].timestamp}:55`,
      traceId: '8c7b119e5a21',
      service: 'auth-broker',
      operation: 'GET /oauth2/jwks',
      durationMs: 412,
      status: 'Error',
      coverage: 'Partial',
    },
  ];

  const geoPops: GeoPopPoint[] = [
    { id: 'syd', city: 'Sydney', region: 'ap-southeast-2', lon: 151.2, lat: -33.8, rps: Math.round(410 * envBias), p95Ms: 68, blockedPct: 1.2, status: 'ok' },
    { id: 'sin', city: 'Singapore', region: 'ap-southeast-1', lon: 103.8, lat: 1.35, rps: Math.round(325 * envBias), p95Ms: 84, blockedPct: 2.1, status: 'ok' },
    { id: 'tyo', city: 'Tokyo', region: 'ap-northeast-1', lon: 139.7, lat: 35.7, rps: Math.round(290 * envBias), p95Ms: 72, blockedPct: 0.9, status: 'ok' },
    { id: 'fra', city: 'Frankfurt', region: 'eu-central-1', lon: 8.68, lat: 50.1, rps: Math.round(520 * envBias), p95Ms: 146, blockedPct: 4.8, status: 'warning' },
    { id: 'iad', city: 'Virginia', region: 'us-east-1', lon: -77.4, lat: 39.0, rps: Math.round(690 * envBias), p95Ms: 212, blockedPct: 6.4, status: 'critical' },
    { id: 'sjc', city: 'San Jose', region: 'us-west-1', lon: -121.9, lat: 37.3, rps: Math.round(380 * envBias), p95Ms: 91, blockedPct: 1.7, status: 'ok' },
    { id: 'gru', city: 'Sao Paulo', region: 'sa-east-1', lon: -46.6, lat: -23.5, rps: Math.round(165 * envBias), p95Ms: 118, blockedPct: 1.5, status: 'ok' },
  ];

  const bucketLabels = ['> 500 ms', '250–500 ms', '100–250 ms', '50–100 ms', '< 50 ms'];
  const heatmapBuckets: HeatmapRow[] = bucketLabels.map((bucketLabel, rIdx) => ({
    bucketLabel,
    cells: Array.from({ length: 16 }, (_, cIdx) => {
      if (cIdx === 11 || cIdx === 12) return null; // explicit missing samples
      const center = cIdx >= 7 && cIdx <= 10 ? 1.2 : 2.9;
      const dist = Math.abs(rIdx - center);
      const base = Math.max(4, Math.round(92 * Math.exp(-(dist * dist) / 1.45)));
      return Math.min(100, Math.max(0, base + Math.round((seededWave(rIdx + 7, cIdx) - 0.5) * 18)));
    }),
  }));

  // 42-day (6-week) UTC incident calendar
  const calendarDays: CalendarDay[] = Array.from({ length: 42 }, (_, idx) => {
    const dayOffset = 41 - idx;
    const d = new Date(Date.UTC(2026, 11, 9 - dayOffset));
    const date = d.toISOString().slice(0, 10);
    const dayNum = d.getUTCDate();
    if (idx === 4 || idx === 5) {
      return { date, dayNum, status: 'missing', incidents: 0, downtimeMin: 0 };
    }
    if (idx === 19 || idx === 38) {
      return { date, dayNum, status: 'critical', incidents: 2, downtimeMin: 14 };
    }
    if (idx === 11 || idx === 27 || idx === 34) {
      return { date, dayNum, status: 'warning', incidents: 1, downtimeMin: 4 };
    }
    return { date, dayNum, status: 'ok', incidents: 0, downtimeMin: 0 };
  });

  const honeycomb: HoneycombService[] = [
    { id: 'hc-1', name: 'checkout-api', namespace: 'production', p95Ms: 284, errorPct: 0.42, status: 'warning' },
    { id: 'hc-2', name: 'payments-api', namespace: 'production', p95Ms: 192, errorPct: 0.14, status: 'ok' },
    { id: 'hc-3', name: 'auth-broker', namespace: 'staging', p95Ms: 490, errorPct: 2.85, status: 'critical' },
    { id: 'hc-4', name: 'deephost-router', namespace: 'production', p95Ms: 41, errorPct: 0.02, status: 'ok' },
    { id: 'hc-5', name: 'orders-api', namespace: 'production', p95Ms: 179, errorPct: 0.08, status: 'ok' },
    { id: 'hc-6', name: 'inventory-api', namespace: 'production', p95Ms: 0, errorPct: 0, status: 'missing' },
    { id: 'hc-7', name: 'ledger-sync', namespace: 'payments', p95Ms: 88, errorPct: 0.03, status: 'ok' },
    { id: 'hc-8', name: 'insights-gw', namespace: 'paprika-e2e', p95Ms: 64, errorPct: 0.01, status: 'ok' },
    { id: 'hc-9', name: 'repo-server', namespace: 'paprika-e2e', p95Ms: 142, errorPct: 0.05, status: 'ok' },
    { id: 'hc-10', name: 'webhook-rx', namespace: 'paprika-e2e', p95Ms: 37, errorPct: 0.0, status: 'ok' },
    { id: 'hc-11', name: 'shorted-obs', namespace: 'staging', p95Ms: 118, errorPct: 0.11, status: 'ok' },
    { id: 'hc-12', name: 'search-idx', namespace: 'commerce', p95Ms: 244, errorPct: 0.31, status: 'warning' },
  ];

  const capacityBars: CapacityBarItem[] = [
    { name: 'payments-api', namespace: 'production', used: 2.8, requested: 3.0, limit: 4.0, unit: 'cores' },
    { name: 'deephost-router', namespace: 'production', used: 1.9, requested: 2.0, limit: 3.0, unit: 'cores' },
    { name: 'paprika-controller', namespace: 'paprika-e2e', used: 0.86, requested: 1.0, limit: 1.0, unit: 'cores' },
    { name: 'insights-gateway', namespace: 'paprika-e2e', used: 0.52, requested: 0.5, limit: 1.0, unit: 'cores' },
    { name: 'checkout-web', namespace: 'production', used: 1.45, requested: 1.5, limit: 2.0, unit: 'cores' },
    { name: 'auth-broker', namespace: 'staging', used: 0.94, requested: 0.75, limit: 1.0, unit: 'cores' },
  ];

  const slos: SloCardData[] = [
    {
      id: 'slo-avail',
      title: 'Ingress Availability',
      objectivePct: 99.95,
      achievedPct: 99.96,
      budgetRemainingPct: 74.2,
      burnRate: 0.6,
      windowLabel: '30d rolling',
      status: 'ok',
    },
    {
      id: 'slo-lat',
      title: 'Checkout Latency < 300 ms',
      objectivePct: 99.5,
      achievedPct: 99.38,
      budgetRemainingPct: 18.4,
      burnRate: 3.4,
      windowLabel: '30d rolling',
      status: 'warning',
    },
    {
      id: 'slo-sync',
      title: 'Reconcile Freshness < 60 s',
      objectivePct: 99.9,
      achievedPct: 99.84,
      budgetRemainingPct: -12.0,
      burnRate: 6.2,
      windowLabel: '7d rolling',
      status: 'critical',
    },
  ];

  const allocations = [
    { label: 'production', value: 46, colorVar: '--gamma-series-1' },
    { label: 'paprika-e2e', value: 24, colorVar: '--gamma-series-2' },
    { label: 'staging', value: 18, colorVar: '--gamma-series-3' },
    { label: 'observability', value: 12, colorVar: '--gamma-series-5' },
  ];

  return {
    service,
    environment,
    range,
    releaseAnnotationIndex: releaseIdx,
    releaseLabel: 'v2.8.1',
    missingRange: [missingStart, missingEnd],
    samples,
    traces,
    geoPops,
    heatmapBuckets,
    calendarDays,
    honeycomb,
    capacityBars,
    slos,
    allocations,
  };
}
