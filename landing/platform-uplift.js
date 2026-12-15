/**
 * Interactive landing-page instrument boards for Paprika:
 *  1. Orchestration CLI & workflow explorer (#orchestration)
 *  2. Healthchecking & Progressive Rollouts simulator: Canary + Blue-Green (#rollouts)
 *  3. Multi-Runtime Pod Compute & Sandboxes explorer (#runtimes)
 *  4. Instant Interactive Telemetry Playground & live Insights mission launcher (#dashboards)
 *
 * Strictly synthetic, illustrative figures. Zero network calls.
 * Graceful static HTML fallback when JavaScript is disabled.
 */

export const ORCHESTRATION_FLOWS = {
  watch: {
    label: 'Live DAG Stream',
    cmd: 'paprika pipelines watch release-checkout -n prod --fail-on-error',
    title: 'Connect-RPC StreamPipelineEvents',
    output: [
      '$ paprika pipelines watch release-checkout -n prod --fail-on-error',
      'STREAM  prod/release-checkout  phase=Running  exec=run-428  maxParallel=2',
      '  ✓ build-image        Succeeded   18.4s   image=golang:1.26',
      '  ✓ policy-conftest    Succeeded    3.1s   0 violations',
      '  ● integration-tests  Running     11.2s   job=paprika-step-int-428',
      '  ○ publish-oci        Pending             waiting: integration-tests',
      '  ✓ integration-tests  Succeeded   19.6s   artifact=oci://ghcr.io/acme/checkout@sha256:9f2a…',
      'DONE    prod/release-checkout  phase=Succeeded  recorded=journal#run-19',
    ].join('\n'),
  },
  apply: {
    label: 'Validate & Dry-Run YAML',
    cmd: 'paprika pipelines apply -f pipeline.yaml --dry-run',
    title: 'ValidatePipelineYAML + topological wave preview',
    output: [
      '$ paprika pipelines apply -f pipeline.yaml --dry-run',
      'VALID   DAG resolved cleanly (0 cycles, 3 topological waves)',
      '  Wave 1: [build]',
      '  Wave 2: [unit-test, conftest-policy]   (parallel, maxParallel=2)',
      '  Wave 3: [publish-artifact]             (repositoryRef: oci-prod)',
      '--- live/prod/release-checkout',
      '+++ desired/prod/release-checkout',
      '@@ -12,1 +12,2 @@',
      '   maxParallel: 2',
      '+  timeout: 15m',
      'DRY-RUN no cluster mutation performed (re-run with --yes to apply)',
    ].join('\n'),
  },
  runs: {
    label: 'Durable Run History',
    cmd: 'paprika pipelines runs release-checkout -n prod --limit 4',
    title: 'Split-plane execution journal (CategoryPipelineRun)',
    output: [
      '$ paprika pipelines runs release-checkout -n prod --limit 4',
      'RUN#  EXECUTION    OUTCOME     STEPS  DURATION  TRIGGERED BY',
      '#19   run-428      succeeded   4/4    44.2s     git-webhook',
      '#18   run-427      failed      2/4    29.8s     git-webhook',
      '#17   run-426      succeeded   4/4    41.7s     manual-retry',
      '#16   run-425      succeeded   4/4    43.1s     git-webhook',
      'STATE DATA_STATE_OK · retained on single-writer journal PVC',
    ].join('\n'),
  },
  promote: {
    label: 'Blue-Green Switchback',
    cmd: 'paprika rollouts switchback checkout-api -n prod --yes',
    title: 'Warm PreviousActiveRS atomic cutover',
    output: [
      '$ paprika rollouts switchback checkout-api -n prod --yes',
      'CHECK   strategy=BlueGreen  activeRev=42  warmPreviousRS=checkout-api-6f9c8 (rev 41)',
      'PATCH   service/checkout-active  selector rollouts.paprika.io/revision: "42" -> "41"',
      'HEALTH  checkout-api-6f9c8  readyReplicas=4/4  http=/readyz 200 OK',
      'RECEIPT decision=switchback-42-to-41  zero pod restarts · 100% traffic restored',
    ].join('\n'),
  },
};

export function evaluateCanaryScenario({ stepIndex = 1, probeMode = 'healthy', router = 'gateway-api' } = {}) {
  const steps = [0, 10, 25, 50, 100];
  const idx = Math.max(0, Math.min(steps.length - 1, Number(stepIndex) || 0));
  const desiredWeight = steps[idx];
  const intervalSeconds = 60;
  const soakSeconds = idx === 0 ? intervalSeconds : (idx + 1) * intervalSeconds;

  let effectiveCanary = desiredWeight;
  let tone = 'ok';
  let verdictTitle = desiredWeight === 100 ? 'Promoted to 100% Canary' : `Step ${idx + 1} Healthy (${desiredWeight}% Canary)`;
  let verdictDetail = desiredWeight === 0
    ? 'Stage-behind-0% soak: candidate pods converge behind 0% traffic while stable serves 100%.'
    : `All healthchecks pass within threshold. Next step unlocks after ${soakSeconds}s soak (N × intervalSeconds).`;
  let errRate = '0.18%';
  let rps = desiredWeight === 0 ? '0 (soak)' : `${Math.round(desiredWeight * 4.2)} req/s`;
  let probes = [
    { name: 'Workload Convergence', detail: 'ReplicaSet readyReplicas == desired within progressDeadlineSeconds', status: 'Healthy', tone: 'ok' },
    { name: 'HTTP Probe (/readyz)', detail: '10/10 probes returned 200 OK (threshold >= 99%)', status: 'Passed', tone: 'ok' },
    { name: 'Prometheus Error Budget', detail: 'Observed 5xx rate 0.18% <= 1.00% over 5m window', status: 'Passed', tone: 'ok' },
    { name: 'CEL Resource Health', detail: 'status.availableReplicas == spec.replicas && !hasDegradedCondition', status: 'Healthy', tone: 'ok' },
  ];

  if (probeMode === 'error-spike') {
    effectiveCanary = 0;
    tone = 'fail';
    verdictTitle = 'Aborted & Rolled Back (0% Canary)';
    verdictDetail = `Observed 5xx rate 2.40% exceeded 1.00% threshold at ${desiredWeight}% weight. analysis.rollbackOnFail restored the previous manifest snapshot and shifted 100% traffic back to stable.`;
    errRate = '2.40% (> 1.0%)';
    rps = `${Math.max(42, Math.round(desiredWeight * 4.2))} req/s`;
    probes = [
      { name: 'Workload Convergence', detail: 'Pods remain Running — proving Running pods do not guarantee service health', status: 'Running', tone: 'info' },
      { name: 'HTTP Probe (/readyz)', detail: '6/10 probes returned 503 Service Unavailable (60% < 99% threshold)', status: 'Failed', tone: 'fail' },
      { name: 'Prometheus Error Budget', detail: 'Observed 5xx rate 2.40% > 1.00% — fail-closed rollback triggered', status: 'Breached', tone: 'fail' },
      { name: 'Rollback Receipt (#235)', detail: 'Snapshot rel-280 restored · traffic pinned 100% stable / 0% canary', status: 'Rolled Back', tone: 'fail' },
    ];
  } else if (probeMode === 'zero-traffic') {
    effectiveCanary = desiredWeight;
    tone = 'warn';
    verdictTitle = 'Paused Fail-Closed (Zero Canary Traffic)';
    verdictDetail = 'No observed request traffic on canary pods. Paprika refuses to treat missing or zero-traffic telemetry as 0% errors — promotion stays held until traffic is observed or an operator intervenes.';
    errRate = 'undefined (0 req)';
    rps = '0 req/s';
    probes = [
      { name: 'Workload Convergence', detail: 'Canary ReplicaSet Ready (2/2 pods)', status: 'Healthy', tone: 'ok' },
      { name: 'HTTP Probe (/readyz)', detail: 'Internal readiness probe passing (200 OK)', status: 'Passed', tone: 'ok' },
      { name: 'Prometheus Error Budget', detail: 'Zero observed canary requests — ratio intentionally undefined (no silent pass)', status: 'Held', tone: 'warn' },
      { name: 'Gate Decision', detail: 'autoPromotion held · run `paprika rollouts promote` or inspect routing', status: 'Paused', tone: 'warn' },
    ];
  }

  const stableWeight = 100 - effectiveCanary;
  const routerYAML = router === 'istio'
    ? [
      'trafficRouter:',
      '  provider: istio',
      '  istio:',
      '    virtualService: checkout-vs',
      '    stableService: checkout-stable   # weight: ' + stableWeight,
      '    canaryService: checkout-canary   # weight: ' + effectiveCanary,
      'canary:',
      '  steps: [0, 10, 25, 50, 100]',
      '  intervalSeconds: 60',
      '  analysis: { rollbackOnFail: true }',
    ].join('\n')
    : router === 'chart-weight'
      ? [
        '# Rendered directly into chart values (no router CRD required)',
        'features:',
        '  canary:',
        `    enabled: ${effectiveCanary > 0 && effectiveCanary < 100}`,
        `canaryWeight: ${effectiveCanary}`,
        `stableWeight: ${stableWeight}`,
        'analysis:',
        '  rollbackOnFail: true',
        '  checks:',
        '    - { type: http, url: http://checkout-canary/readyz, successThreshold: "99" }',
      ].join('\n')
      : [
        'trafficRouter:',
        '  provider: gateway-api',
        '  gatewayApi:',
        '    httpRoute: checkout-route',
        '    stableService: checkout-stable   # weight: ' + stableWeight,
        '    canaryService: checkout-canary   # weight: ' + effectiveCanary,
        'canary:',
        '  steps: [0, 10, 25, 50, 100]',
        '  intervalSeconds: 60',
        '  analysis: { rollbackOnFail: true }',
      ].join('\n');

  return {
    stepNo: idx + 1,
    desiredWeight,
    effectiveCanary,
    stableWeight,
    soakSeconds,
    errRate,
    rps,
    tone,
    verdictTitle,
    verdictDetail,
    probes,
    routerYAML,
  };
}

export const BLUEGREEN_STATES = {
  preview: {
    label: '01 Preview Ready',
    tone: 'info',
    verdictTitle: 'Preview Serving Test Traffic · Analysis Running',
    verdictDetail: 'Preview Service pins rollouts.paprika.io/revision: "42" while Active Service continues serving 100% production traffic from revision 41.',
    activeRev: '41',
    activeRS: 'checkout-api-6f9c8 (4/4 Ready)',
    activeTraffic: '100% Production Traffic',
    previewRev: '42',
    previewRS: 'checkout-api-9d4e2 (4/4 Ready)',
    previewTraffic: 'Internal Preview URL Only',
    probes: [
      { name: 'Pre-Promotion Analysis', detail: 'Smoke + contract suite running against checkout-preview:8080', status: 'Running', tone: 'info' },
      { name: 'Active Service Selector', detail: 'Pinned to rollouts.paprika.io/revision: "41" (untouched)', status: 'Protected', tone: 'ok' },
      { name: 'autoPromotionSeconds', detail: 'Blocked until every pre-promotion analysis check succeeds', status: 'Gated', tone: 'info' },
    ],
    yaml: [
      'strategy:',
      '  blueGreen:',
      '    activeService: checkout-active     # revision: "41"',
      '    previewService: checkout-preview   # revision: "42"',
      '    autoPromotionSeconds: 300',
      '    scaleDownDelaySeconds: 600',
      '    analysis:',
      '      checks: [{ type: http, url: http://checkout-preview/smoke }]',
    ].join('\n'),
  },
  blocked: {
    label: '02 Gate Blocked',
    tone: 'fail',
    verdictTitle: 'Pre-Promotion Gate Failed · Cutover Blocked',
    verdictDetail: 'Pre-promotion analysis failed on preview revision 42. autoPromotionSeconds stays blocked fail-closed; production users on revision 41 see zero impact.',
    activeRev: '41',
    activeRS: 'checkout-api-6f9c8 (4/4 Ready)',
    activeTraffic: '100% Production Traffic (Unaffected)',
    previewRev: '42',
    previewRS: 'checkout-api-9d4e2 (Failed Gate)',
    previewTraffic: 'Quarantined on Preview Service',
    probes: [
      { name: 'Pre-Promotion Analysis', detail: 'HTTP /smoke returned 500 on schema check — gate failed closed', status: 'Failed', tone: 'fail' },
      { name: 'autoPromotionSeconds', detail: 'Suppressed: failing analysis prevents automatic cutover', status: 'Blocked', tone: 'fail' },
      { name: 'Active Service Selector', detail: 'Still pinned to rollouts.paprika.io/revision: "41"', status: 'Healthy', tone: 'ok' },
    ],
    yaml: [
      '# CLI inspection & safe abort',
      '$ paprika rollouts list -n prod',
      'NAME          STRATEGY   PHASE     ACTIVE  PREVIEW  GATE',
      'checkout-api  BlueGreen  Degraded  rev-41  rev-42   PrePromotionFailed',
      '',
      '$ paprika rollouts abort checkout-api -n prod --yes',
      'ABORTED preview rev-42 · active rev-41 retained without restart',
    ].join('\n'),
  },
  promoted: {
    label: '03 Promoted',
    tone: 'ok',
    verdictTitle: 'Promoted Atomically · Previous RS Kept Warm',
    verdictDetail: 'Active Service selector switched atomically from revision 41 to 42. PreviousActiveRS (rev-41) stays scaled up for scaleDownDelaySeconds (600s) to allow instant switchback.',
    activeRev: '42',
    activeRS: 'checkout-api-9d4e2 (4/4 Ready)',
    activeTraffic: '100% Production Traffic',
    previewRev: '41 (Warm Standby)',
    previewRS: 'checkout-api-6f9c8 (4/4 Warm · 542s left)',
    previewTraffic: 'Ready for Instant Switchback',
    probes: [
      { name: 'Service Cutover', detail: 'checkout-active selector patched: revision "41" -> "42"', status: 'Promoted', tone: 'ok' },
      { name: 'Warm Standby Guard', detail: 'PreviousActiveRS checkout-api-6f9c8 kept warm (4/4 pods Ready)', status: 'Warm', tone: 'info' },
      { name: 'Post-Cutover Health', detail: 'Live error rate 0.14%, p99 41ms, CEL + HTTP probes passing', status: 'Healthy', tone: 'ok' },
    ],
    yaml: [
      '$ paprika rollouts promote checkout-api -n prod --yes',
      'PROMOTED service/checkout-active -> rollouts.paprika.io/revision="42"',
      'STANDBY  PreviousActiveRS=checkout-api-6f9c8 (rev 41) warm for 600s',
      'HINT     Fast switchback available: paprika rollouts switchback checkout-api',
    ].join('\n'),
  },
  switchback: {
    label: '04 Fast Switchback',
    tone: 'warn',
    verdictTitle: 'Instant Switchback Completed (Zero Pod Recreation)',
    verdictDetail: 'Active Service flipped back to warm PreviousActiveRS (rev-41) in a single selector patch — zero cold-start latency, zero image re-pulls.',
    activeRev: '41 (Restored)',
    activeRS: 'checkout-api-6f9c8 (4/4 Ready)',
    activeTraffic: '100% Production Traffic Restored',
    previewRev: '42 (Rolled Off)',
    previewRS: 'checkout-api-9d4e2 (Isolated)',
    previewTraffic: 'Drained from Active Service',
    probes: [
      { name: 'Switchback Precondition', detail: 'Verified strategy=BlueGreen and warm PreviousActiveRS (4/4 Ready)', status: 'Verified', tone: 'ok' },
      { name: 'Atomic Selector Revert', detail: 'checkout-active selector restored: revision "42" -> "41"', status: 'Switched Back', tone: 'warn' },
      { name: 'Execution Journal', detail: 'Durable rollback fact & #235 receipt appended to journal', status: 'Recorded', tone: 'ok' },
    ],
    yaml: [
      '$ paprika rollouts switchback checkout-api -n prod --yes',
      'GUARD   strategy=BlueGreen · PreviousActiveRS checkout-api-6f9c8 ready (4/4)',
      'PATCH   service/checkout-active selector revision: "42" -> "41"',
      'DONE    Live traffic restored to revision 41 with 0 pod restarts',
    ].join('\n'),
  },
};

export const COMPUTE_RUNTIMES = {
  sandbox: {
    name: 'Isolated Sandboxes',
    eyeline: 'sandboxes.paprika.io/v1alpha1 · Sandbox & SandboxRun',
    badge: 'VM / MicroVM Isolated',
    tone: 'info',
    summary: 'Schedule untrusted agent code, ephemeral CI builds, and tenant workloads onto provider-backed isolated VMs managed through Kubernetes CRDs, AppProject resource & egress-deny quotas, warm pools, and replay-safe execution fencing.',
    isolation: 'Guest VM / microVM boundary (Micropod, Agent37, Sail, Boat)',
    placement: 'Immutable status.providerRef binding per Sandbox UID + warm pools',
    telemetry: 'OTLP provisioning waterfall, guest CPU/RAM/disk, 15s heartbeat, accruedCharge',
    governance: 'AppProject CPU/RAM/egress-deny quotas, TTL reaping, HTTP 409 run fencing',
    providers: ['Agent37', 'Sail', 'Boat', 'Micropod (Local)'],
    manifest: [
      'apiVersion: sandboxes.paprika.io/v1alpha1',
      'kind: Sandbox',
      'metadata:',
      '  name: agent-build-01',
      '  namespace: research-team',
      'spec:',
      '  image: ghcr.io/acme/runner:1.26',
      '  resources: { cpu: "2", memory: "2Gi" }',
      '  network: { egress: Deny }',
      '  ttlSecondsAfterFinished: 600',
      '  providerSelector: { provider: boat, runtime: micropod }',
    ].join('\n'),
    note: 'Fleet → Compute discovers adapter names and capabilities dynamically from Sandbox.status observations and pairs guest VM health with worker heartbeats.',
  },
  kubernetes: {
    name: 'Native Kubernetes Pods',
    eyeline: 'apps/v1 · batch/v1 · Multi-Cluster Stage Targets',
    badge: 'kubelet · CRI',
    tone: 'ok',
    summary: 'Run standard Deployments, StatefulSets, DaemonSets, and Pipeline Jobs across in-cluster, direct kubeconfig, or outbound Satellite clusters with cloud inventory enrichment and startup latency breakdown.',
    isolation: 'Linux namespaces, cgroups, seccomp RuntimeDefault, non-root containers',
    placement: 'Stage cluster refs & outbound Satellites (EKS, GKE, AKS, VKE, Kind)',
    telemetry: 'Metrics Server CPU/RAM + Created → PodScheduled → Ready stage p50/p95',
    governance: 'RBAC, Admission/Conftest Policies, Sync Waves, Prune Preview',
    providers: ['EKS', 'GKE', 'AKS', 'VKE', 'Kind / Bare-Metal'],
    manifest: [
      'apiVersion: pipelines.paprika.io/v1alpha1',
      'kind: Stage',
      'metadata:',
      '  name: prod-eu-west',
      'spec:',
      '  name: prod',
      '  ring: 3',
      '  cluster: { name: satellite-eu-west }',
      '  templates: [checkout-helm]',
      '  gates: [{ type: smoke-test }, { type: duration }]',
    ].join('\n'),
    note: 'Satellite clusters dial outbound to Paprika over authenticated HTTP/2 — no inbound kube-apiserver firewall port required.',
  },
  instance: {
    name: 'Dedicated Instances',
    eyeline: 'compute.paprika.io/runtime=instance',
    badge: 'Dedicated Worker Node',
    tone: 'warn',
    summary: 'Register dedicated VM or bare-metal workers directly in Fleet → Compute with explicit operator-supplied hourly rates, whole-worker utilization bars, and independent provider health verdicts.',
    isolation: 'Single-tenant host kernel and dedicated local NVMe / scratch disk',
    placement: 'Node label compute.paprika.io/runtime=instance + namespace UID binding',
    telemetry: 'Whole-worker CPU/RSS, hourly rate per currency, pod density & logs',
    governance: 'Explicit price annotations (hourly-rate-micros), no silent FX extrapolation',
    providers: ['Dedicated VM', 'Bare-Metal Pool', 'GPU Rack Node'],
    manifest: [
      '# Worker Node annotations for explicit cost & runtime attribution',
      'metadata:',
      '  labels:',
      '    compute.paprika.io/runtime: instance',
      '    compute.paprika.io/provider: vultr-metal',
      '  annotations:',
      '    compute.paprika.io/hourly-rate-currency: "USD"',
      '    compute.paprika.io/hourly-rate-micros: "125000"  # $0.125/hr',
    ].join('\n'),
    note: 'Paprika separates worker health observations from schedulable capacity and leaves unreported prices explicitly unknown rather than guessing.',
  },
  knative: {
    name: 'Knative Serverless',
    eyeline: 'serving.knative.dev/v1 · Scale-to-Zero Services',
    badge: 'Request-Driven Revisions',
    tone: 'info',
    summary: 'Deliver Knative Services alongside core Kubernetes workloads with API-group-qualified diff keys so serving.knative.dev/v1/Service never collides with core v1/Service during drift detection or pruning.',
    isolation: 'Immutable Knative revisions with Envoy/Kourier ingress routing',
    placement: 'Scale-to-zero revisions with percent-based traffic splitting',
    telemetry: 'Revision readiness, cold-start duration, HTTP concurrency & status class',
    governance: 'API-group-aware ScalableDiffEngine + ExternalName Route exclusion',
    providers: ['Knative Serving', 'Envoy Gateway', 'Istio Ingress'],
    manifest: [
      'apiVersion: serving.knative.dev/v1',
      'kind: Service',
      'metadata:',
      '  name: image-resizer',
      '  annotations:',
      '    paprika.io/sync-wave: "2"',
      'spec:',
      '  template:',
      '    metadata:',
      '      annotations: { autoscaling.knative.dev/min-scale: "0" }',
      '    spec:',
      '      containers: [{ image: ghcr.io/acme/resizer@sha256:4a8e… }]',
    ].join('\n'),
    note: 'Generated Knative Route ExternalName Services are automatically excluded from prune candidates so scale-to-zero apps stay drift-free.',
  },
};

export const TELEMETRY_SERIES = {
  checkout: {
    label: 'checkout-api',
    releaseIdx: 7,
    releaseTag: 'rel-284 · Canary 25% → 100%',
    windows: {
      '15m': {
        labels: ['-15m', '-12m', '-9m', '-6m', '-4m', '-3m', '-2m', 'rel-284', '-1m', '-45s', '-30s', 'now'],
        rps: [412, 428, 435, 449, 461, 472, 488, 534, 518, 496, 482, 478],
        p99: [38, 39, 41, 40, 42, 44, 46, 79, 54, 43, 40, 39],
        err: [0.14, 0.15, 0.16, 0.15, 0.17, 0.19, 0.21, 0.62, 0.28, 0.18, 0.16, 0.15],
        slo: '99.94%',
      },
      '1h': {
        labels: ['-60m', '-55m', '-50m', '-45m', '-40m', '-35m', '-30m', 'rel-284', '-20m', '-15m', '-10m', 'now'],
        rps: [365, 380, 398, 415, 422, 440, 468, 545, 512, 495, 484, 478],
        p99: [34, 35, 36, 39, 40, 41, 45, 84, 52, 44, 41, 39],
        err: [0.11, 0.12, 0.13, 0.14, 0.15, 0.16, 0.20, 0.71, 0.29, 0.19, 0.17, 0.15],
        slo: '99.92%',
      },
      '6h': {
        labels: ['-6h', '-5.5h', '-5h', '-4.5h', '-4h', '-3.5h', '-3h', 'rel-284', '-2h', '-1.5h', '-1h', 'now'],
        rps: [240, 265, 298, 342, 395, 438, 475, 560, 528, 504, 490, 478],
        p99: [29, 31, 33, 36, 39, 42, 46, 88, 56, 46, 42, 39],
        err: [0.09, 0.10, 0.11, 0.12, 0.14, 0.16, 0.19, 0.74, 0.31, 0.21, 0.17, 0.15],
        slo: '99.91%',
      },
      '24h': {
        labels: ['-24h', '-22h', '-20h', '-18h', '-16h', '-14h', '-12h', 'rel-284', '-8h', '-6h', '-3h', 'now'],
        rps: [185, 160, 145, 190, 275, 360, 445, 568, 510, 465, 482, 478],
        p99: [26, 25, 24, 28, 33, 39, 44, 91, 51, 44, 41, 39],
        err: [0.08, 0.08, 0.07, 0.09, 0.12, 0.15, 0.18, 0.78, 0.26, 0.19, 0.17, 0.15],
        slo: '99.90%',
      },
    },
  },
  payments: {
    label: 'payments-ledger',
    releaseIdx: 5,
    releaseTag: 'rel-112 · Blue-Green Cutover',
    windows: {
      '15m': {
        labels: ['-15m', '-12m', '-9m', '-6m', '-4m', 'rel-112', '-2m', '-90s', '-60s', '-45s', '-30s', 'now'],
        rps: [182, 188, 191, 195, 202, 214, 209, 204, 198, 196, 194, 192],
        p99: [52, 53, 51, 54, 55, 61, 49, 47, 46, 46, 45, 45],
        err: [0.04, 0.05, 0.04, 0.05, 0.05, 0.09, 0.04, 0.03, 0.03, 0.03, 0.03, 0.03],
        slo: '99.98%',
      },
      '1h': {
        labels: ['-60m', '-55m', '-50m', '-45m', '-40m', 'rel-112', '-30m', '-25m', '-20m', '-15m', '-10m', 'now'],
        rps: [164, 170, 176, 184, 192, 218, 210, 204, 201, 198, 195, 192],
        p99: [48, 49, 50, 52, 54, 63, 50, 48, 47, 46, 46, 45],
        err: [0.03, 0.04, 0.04, 0.05, 0.05, 0.11, 0.05, 0.04, 0.03, 0.03, 0.03, 0.03],
        slo: '99.97%',
      },
      '6h': {
        labels: ['-6h', '-5.5h', '-5h', '-4.5h', '-4h', 'rel-112', '-3h', '-2.5h', '-2h', '-1.5h', '-1h', 'now'],
        rps: [120, 134, 152, 171, 188, 224, 212, 206, 200, 196, 194, 192],
        p99: [44, 46, 48, 51, 53, 65, 51, 49, 48, 46, 46, 45],
        err: [0.03, 0.03, 0.04, 0.04, 0.05, 0.12, 0.05, 0.04, 0.04, 0.03, 0.03, 0.03],
        slo: '99.97%',
      },
      '24h': {
        labels: ['-24h', '-22h', '-20h', '-18h', '-16h', 'rel-112', '-12h', '-10h', '-8h', '-6h', '-3h', 'now'],
        rps: [94, 82, 78, 108, 148, 228, 214, 202, 198, 195, 193, 192],
        p99: [40, 39, 38, 42, 47, 66, 52, 49, 47, 46, 46, 45],
        err: [0.02, 0.02, 0.02, 0.03, 0.04, 0.13, 0.05, 0.04, 0.04, 0.03, 0.03, 0.03],
        slo: '99.96%',
      },
    },
  },
  edge: {
    label: 'edge-gateway',
    releaseIdx: 8,
    releaseTag: 'rel-091 · HTTPRoute Sync Wave 1',
    windows: {
      '15m': {
        labels: ['-15m', '-12m', '-9m', '-6m', '-4m', '-3m', '-2m', '-90s', 'rel-091', '-45s', '-30s', 'now'],
        rps: [1180, 1210, 1245, 1290, 1310, 1355, 1390, 1420, 1490, 1445, 1410, 1395],
        p99: [14, 15, 15, 16, 16, 17, 18, 19, 24, 17, 16, 15],
        err: [0.06, 0.06, 0.07, 0.07, 0.08, 0.08, 0.09, 0.09, 0.14, 0.08, 0.07, 0.06],
        slo: '99.96%',
      },
      '1h': {
        labels: ['-60m', '-55m', '-50m', '-45m', '-40m', '-35m', '-30m', '-25m', 'rel-091', '-15m', '-10m', 'now'],
        rps: [1040, 1085, 1120, 1170, 1215, 1270, 1320, 1380, 1510, 1450, 1420, 1395],
        p99: [13, 14, 14, 15, 15, 16, 17, 18, 25, 17, 16, 15],
        err: [0.05, 0.05, 0.06, 0.06, 0.07, 0.07, 0.08, 0.09, 0.15, 0.08, 0.07, 0.06],
        slo: '99.95%',
      },
      '6h': {
        labels: ['-6h', '-5.5h', '-5h', '-4.5h', '-4h', '-3.5h', '-3h', '-2.5h', 'rel-091', '-1.5h', '-1h', 'now'],
        rps: [720, 810, 920, 1030, 1140, 1240, 1330, 1410, 1540, 1470, 1420, 1395],
        p99: [11, 12, 13, 14, 15, 16, 17, 18, 26, 17, 16, 15],
        err: [0.04, 0.05, 0.05, 0.06, 0.06, 0.07, 0.08, 0.09, 0.16, 0.08, 0.07, 0.06],
        slo: '99.95%',
      },
      '24h': {
        labels: ['-24h', '-22h', '-20h', '-18h', '-16h', '-14h', '-12h', '-10h', 'rel-091', '-6h', '-3h', 'now'],
        rps: [540, 480, 430, 590, 820, 1080, 1280, 1390, 1560, 1440, 1410, 1395],
        p99: [10, 10, 9, 11, 13, 15, 16, 18, 27, 17, 16, 15],
        err: [0.04, 0.04, 0.03, 0.05, 0.06, 0.07, 0.08, 0.09, 0.17, 0.08, 0.07, 0.06],
        slo: '99.94%',
      },
    },
  },
};

export function buildTelemetrySVGGeometry(values, { width = 640, height = 176, padX = 28, padTop = 18, padBottom = 26 } = {}) {
  const max = Math.max(...values, 1);
  const min = Math.min(...values, 0);
  const span = Math.max(max - min, 1);
  const innerW = width - padX * 2;
  const innerH = height - padTop - padBottom;
  const points = values.map((val, i) => {
    const x = padX + (values.length > 1 ? (i / (values.length - 1)) * innerW : innerW / 2);
    const y = padTop + innerH - ((val - min) / span) * innerH;
    return { x: Number(x.toFixed(1)), y: Number(y.toFixed(1)), val };
  });
  const linePath = points.map((pt, i) => `${i === 0 ? 'M' : 'L'}${pt.x},${pt.y}`).join(' ');
  const baseLineY = height - padBottom;
  const areaPath = `${linePath} L${points[points.length - 1].x},${baseLineY} L${points[0].x},${baseLineY} Z`;
  return { points, linePath, areaPath, baseLineY, padX, padTop, width, height };
}

function escapeHTML(raw) {
  return String(raw)
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;');
}

function initOrchestrationExplorer() {
  const root = document.querySelector('[data-orch-explorer]');
  if (!root) return;
  const buttons = [...root.querySelectorAll('[data-orch-flow]')];
  const titleEl = root.querySelector('[data-orch-title]');
  const outEl = root.querySelector('[data-orch-output]');
  if (!buttons.length || !outEl) return;

  function select(key) {
    const flow = ORCHESTRATION_FLOWS[key] || ORCHESTRATION_FLOWS.watch;
    buttons.forEach((btn) => btn.setAttribute('aria-pressed', String(btn.dataset.orchFlow === key)));
    if (titleEl) titleEl.textContent = flow.title;
    outEl.textContent = flow.output;
  }
  buttons.forEach((btn) => btn.addEventListener('click', () => select(btn.dataset.orchFlow)));
  select('watch');
}

function initRolloutsWorkbench() {
  const root = document.querySelector('[data-rollouts-workbench]');
  if (!root) return;

  const modeTabs = [...root.querySelectorAll('[data-rollout-mode]')];
  const canaryPane = root.querySelector('[data-rollout-pane="canary"]');
  const bgPane = root.querySelector('[data-rollout-pane="bluegreen"]');
  const stepBtns = [...root.querySelectorAll('[data-canary-step]')];
  const probeBtns = [...root.querySelectorAll('[data-canary-probe]')];
  const routerBtns = [...root.querySelectorAll('[data-canary-router]')];
  const bgBtns = [...root.querySelectorAll('[data-bg-state]')];

  let mode = 'canary';
  let stepIndex = 2; // 25% default — visibly illustrates weighted split right away
  let probeMode = 'healthy';
  let router = 'gateway-api';
  let bgKey = 'preview';

  function renderProbeList(el, probes) {
    if (!el) return;
    el.innerHTML = probes.map((p) => (
      `<li><div><strong>${escapeHTML(p.name)}</strong><small>${escapeHTML(p.detail)}</small></div>`
      + `<span class="uplift-badge" data-tone="${escapeHTML(p.tone)}">${escapeHTML(p.status)}</span></li>`
    )).join('');
  }

  function renderCanary() {
    const state = evaluateCanaryScenario({ stepIndex, probeMode, router });
    stepBtns.forEach((b) => b.setAttribute('aria-pressed', String(Number(b.dataset.canaryStep) === stepIndex)));
    probeBtns.forEach((b) => b.setAttribute('aria-pressed', String(b.dataset.canaryProbe === probeMode)));
    routerBtns.forEach((b) => b.setAttribute('aria-pressed', String(b.dataset.canaryRouter === router)));

    const stableBar = root.querySelector('[data-bar-stable]');
    const canaryBar = root.querySelector('[data-bar-canary]');
    if (stableBar) {
      stableBar.style.width = `${state.stableWeight}%`;
      stableBar.textContent = state.stableWeight >= 18 ? `Stable ${state.stableWeight}%` : '';
    }
    if (canaryBar) {
      canaryBar.style.width = `${state.effectiveCanary}%`;
      canaryBar.dataset.tone = state.tone;
      canaryBar.textContent = state.effectiveCanary >= 18 ? `Canary ${state.effectiveCanary}%` : '';
    }
    const setText = (sel, text) => {
      const node = root.querySelector(sel);
      if (node) node.textContent = text;
    };
    setText('[data-canary-split]', `Stable ${state.stableWeight}% · Canary ${state.effectiveCanary}%`);
    setText('[data-canary-metrics]', `5xx: ${state.errRate} · Traffic: ${state.rps} · Soak: ${state.soakSeconds}s`);
    setText('[data-canary-verdict-title]', state.verdictTitle);
    setText('[data-canary-verdict-detail]', state.verdictDetail);
    setText('[data-canary-yaml]', state.routerYAML);

    const verdict = root.querySelector('[data-canary-verdict]');
    if (verdict) verdict.dataset.tone = state.tone;
    const badge = root.querySelector('[data-canary-badge]');
    if (badge) {
      badge.dataset.tone = state.tone;
      badge.textContent = state.tone === 'ok' ? 'Gate Passing' : state.tone === 'warn' ? 'Fail-Closed Hold' : 'Auto Rollback';
    }
    renderProbeList(root.querySelector('[data-canary-probes]'), state.probes);
  }

  function renderBlueGreen() {
    const state = BLUEGREEN_STATES[bgKey] || BLUEGREEN_STATES.preview;
    bgBtns.forEach((b) => b.setAttribute('aria-pressed', String(b.dataset.bgState === bgKey)));
    const setText = (sel, text) => {
      const node = root.querySelector(sel);
      if (node) node.textContent = text;
    };
    setText('[data-bg-active-rev]', `revision: "${state.activeRev}"`);
    setText('[data-bg-active-rs]', state.activeRS);
    setText('[data-bg-active-traffic]', state.activeTraffic);
    setText('[data-bg-preview-rev]', `revision: "${state.previewRev}"`);
    setText('[data-bg-preview-rs]', state.previewRS);
    setText('[data-bg-preview-traffic]', state.previewTraffic);
    setText('[data-bg-verdict-title]', state.verdictTitle);
    setText('[data-bg-verdict-detail]', state.verdictDetail);
    setText('[data-bg-yaml]', state.yaml);

    const verdict = root.querySelector('[data-bg-verdict]');
    if (verdict) verdict.dataset.tone = state.tone;
    const badge = root.querySelector('[data-bg-badge]');
    if (badge) {
      badge.dataset.tone = state.tone;
      badge.textContent = state.label;
    }
    renderProbeList(root.querySelector('[data-bg-probes]'), state.probes);
  }

  function setMode(next) {
    mode = next === 'bluegreen' ? 'bluegreen' : 'canary';
    modeTabs.forEach((tab) => tab.setAttribute('aria-selected', String(tab.dataset.rolloutMode === mode)));
    if (canaryPane) canaryPane.hidden = mode !== 'canary';
    if (bgPane) bgPane.hidden = mode !== 'bluegreen';
    if (mode === 'canary') renderCanary();
    else renderBlueGreen();
  }

  modeTabs.forEach((tab) => tab.addEventListener('click', () => setMode(tab.dataset.rolloutMode)));
  stepBtns.forEach((btn) => btn.addEventListener('click', () => { stepIndex = Number(btn.dataset.canaryStep); renderCanary(); }));
  probeBtns.forEach((btn) => btn.addEventListener('click', () => { probeMode = btn.dataset.canaryProbe; renderCanary(); }));
  routerBtns.forEach((btn) => btn.addEventListener('click', () => { router = btn.dataset.canaryRouter; renderCanary(); }));
  bgBtns.forEach((btn) => btn.addEventListener('click', () => { bgKey = btn.dataset.bgState; renderBlueGreen(); }));

  setMode('canary');
  renderBlueGreen();
}

function initRuntimesExplorer() {
  const root = document.querySelector('[data-runtimes-explorer]');
  if (!root) return;
  const tabs = [...root.querySelectorAll('[data-runtime-key]')];
  const rows = [...root.querySelectorAll('[data-runtime-row]')];
  if (!tabs.length) return;

  function select(key) {
    const rt = COMPUTE_RUNTIMES[key] || COMPUTE_RUNTIMES.sandbox;
    tabs.forEach((btn) => btn.setAttribute('aria-pressed', String(btn.dataset.runtimeKey === key)));
    rows.forEach((row) => row.setAttribute('data-active', String(row.dataset.runtimeRow === key)));
    const setText = (sel, text) => {
      const node = root.querySelector(sel);
      if (node) node.textContent = text;
    };
    setText('[data-rt-eyeline]', rt.eyeline);
    setText('[data-rt-name]', rt.name);
    setText('[data-rt-summary]', rt.summary);
    setText('[data-rt-isolation]', rt.isolation);
    setText('[data-rt-placement]', rt.placement);
    setText('[data-rt-telemetry]', rt.telemetry);
    setText('[data-rt-governance]', rt.governance);
    setText('[data-rt-manifest]', rt.manifest);
    setText('[data-rt-note]', rt.note);

    const badge = root.querySelector('[data-rt-badge]');
    if (badge) {
      badge.dataset.tone = rt.tone;
      badge.textContent = rt.badge;
    }
    const providers = root.querySelector('[data-rt-providers]');
    if (providers) {
      providers.innerHTML = rt.providers.map((p) => `<span class="runtime-chip">${escapeHTML(p)}</span>`).join('');
    }
  }

  tabs.forEach((btn) => btn.addEventListener('click', () => select(btn.dataset.runtimeKey)));
  rows.forEach((row) => row.addEventListener('click', () => select(row.dataset.runtimeRow)));
  select('sandbox');
}

function initTelemetryPlayground() {
  const root = document.querySelector('[data-telemetry-playground]');
  if (!root) return;

  const serviceBtns = [...root.querySelectorAll('[data-pg-service]')];
  const rangeBtns = [...root.querySelectorAll('[data-pg-range]')];
  const markerToggle = root.querySelector('[data-pg-markers]');
  const svg = root.querySelector('[data-pg-svg]');
  const missionBtns = [...document.querySelectorAll('[data-demo-jump]')];

  let serviceKey = 'checkout';
  let rangeKey = '1h';
  let showMarkers = true;
  let activeIdx = 7;

  function render() {
    const svc = TELEMETRY_SERIES[serviceKey] || TELEMETRY_SERIES.checkout;
    const win = svc.windows[rangeKey] || svc.windows['1h'];
    const idx = Math.max(0, Math.min(win.rps.length - 1, activeIdx));

    serviceBtns.forEach((b) => b.setAttribute('aria-pressed', String(b.dataset.pgService === serviceKey)));
    rangeBtns.forEach((b) => b.setAttribute('aria-pressed', String(b.dataset.pgRange === rangeKey)));
    if (markerToggle) markerToggle.setAttribute('aria-pressed', String(showMarkers));

    const setText = (sel, text) => {
      const node = root.querySelector(sel);
      if (node) node.textContent = text;
    };
    setText('[data-pg-kpi-rps]', `${win.rps[idx]} req/s`);
    setText('[data-pg-kpi-p99]', `${win.p99[idx]} ms`);
    setText('[data-pg-kpi-err]', `${win.err[idx].toFixed(2)}%`);
    setText('[data-pg-kpi-slo]', win.slo);
    setText('[data-pg-scrub]', `Sample ${win.labels[idx]} · ${svc.label} (${rangeKey}) · Release: ${svc.releaseTag}`);

    if (!svg) return;
    const rpsGeom = buildTelemetrySVGGeometry(win.rps);
    const p99Geom = buildTelemetrySVGGeometry(win.p99);
    const relX = rpsGeom.points[svc.releaseIdx]?.x ?? rpsGeom.points[0].x;
    const selPt = rpsGeom.points[idx];
    const selP99 = p99Geom.points[idx];

    const gridLines = [0.25, 0.5, 0.75].map((ratio) => {
      const y = (rpsGeom.padTop + (rpsGeom.baseLineY - rpsGeom.padTop) * ratio).toFixed(1);
      return `<line x1="${rpsGeom.padX}" y1="${y}" x2="${rpsGeom.width - rpsGeom.padX}" y2="${y}" stroke="rgba(181,217,253,0.12)" stroke-dasharray="3 4"/>`;
    }).join('');

    const relTagShort = svc.releaseTag.split(' · ')[0];
    const badgeW = Math.max(58, relTagShort.length * 7 + 16);
    const badgeX = Math.max(rpsGeom.padX, Math.min(relX - badgeW / 2, rpsGeom.width - rpsGeom.padX - badgeW));
    const markerMarkup = showMarkers
      ? `<line x1="${relX}" y1="${rpsGeom.padTop}" x2="${relX}" y2="${rpsGeom.baseLineY}" stroke="#f0b44c" stroke-width="1.5" stroke-dasharray="4 3"/>`
        + `<rect x="${badgeX.toFixed(1)}" y="1" width="${badgeW}" height="17" fill="#2a2415" stroke="#f0b44c" stroke-width="1"/>`
        + `<text x="${(badgeX + badgeW / 2).toFixed(1)}" y="12.5" text-anchor="middle" fill="#f6c873" font-size="10" font-family="ui-monospace,monospace">${escapeHTML(relTagShort)}</text>`
      : '';

    const xLabels = [0, 3, 7, 11].map((i) => (
      `<text x="${rpsGeom.points[i].x}" y="${rpsGeom.height - 7}" text-anchor="middle" fill="#8ea8be" font-size="10" font-family="ui-monospace,monospace">${escapeHTML(win.labels[i])}</text>`
    )).join('');

    const hitTargets = rpsGeom.points.map((pt, i) => (
      `<rect data-pg-point="${i}" x="${(pt.x - 24).toFixed(1)}" y="0" width="48" height="${rpsGeom.height}" fill="transparent"/>`
    )).join('');

    svg.innerHTML = [
      `<defs><linearGradient id="pg-area-fill" x1="0" y1="0" x2="0" y2="1"><stop offset="0%" stop-color="#5980a6" stop-opacity="0.42"/><stop offset="100%" stop-color="#5980a6" stop-opacity="0.02"/></linearGradient></defs>`,
      gridLines,
      `<line x1="${rpsGeom.padX}" y1="${rpsGeom.baseLineY}" x2="${rpsGeom.width - rpsGeom.padX}" y2="${rpsGeom.baseLineY}" stroke="rgba(181,217,253,0.28)"/>`,
      `<path d="${rpsGeom.areaPath}" fill="url(#pg-area-fill)"/>`,
      `<path d="${rpsGeom.linePath}" fill="none" stroke="#94bce3" stroke-width="2.2"/>`,
      `<path d="${p99Geom.linePath}" fill="none" stroke="#8be2a6" stroke-width="1.7" stroke-dasharray="5 3"/>`,
      markerMarkup,
      `<line x1="${selPt.x}" y1="${rpsGeom.padTop}" x2="${selPt.x}" y2="${rpsGeom.baseLineY}" stroke="#ffffff" stroke-opacity="0.55" stroke-width="1"/>`,
      `<circle cx="${selPt.x}" cy="${selPt.y}" r="4.5" fill="#94bce3" stroke="#0c141d" stroke-width="2"/>`,
      `<circle cx="${selP99.x}" cy="${selP99.y}" r="3.8" fill="#8be2a6" stroke="#0c141d" stroke-width="2"/>`,
      xLabels,
      hitTargets,
    ].join('');
  }

  serviceBtns.forEach((btn) => btn.addEventListener('click', () => {
    serviceKey = btn.dataset.pgService;
    activeIdx = TELEMETRY_SERIES[serviceKey]?.releaseIdx ?? 7;
    render();
  }));
  rangeBtns.forEach((btn) => btn.addEventListener('click', () => {
    rangeKey = btn.dataset.pgRange;
    render();
  }));
  if (markerToggle) {
    markerToggle.addEventListener('click', () => {
      showMarkers = !showMarkers;
      render();
    });
  }
  if (svg) {
    const scrubFromEvent = (event) => {
      const target = event.target.closest('[data-pg-point]');
      if (!target) return;
      activeIdx = Number(target.dataset.pgPoint);
      render();
    };
    svg.addEventListener('pointermove', scrubFromEvent);
    svg.addEventListener('click', scrubFromEvent);
  }

  // Mission cards jump directly into the live compiled Insights iframe below by clicking
  // the canonical deep-link tab (keeping verify-landing-demo.mjs link contracts untouched).
  missionBtns.forEach((btn) => {
    btn.addEventListener('click', () => {
      const target = btn.dataset.demoJump;
      const selector = target === 'charts'
        ? '#dashboards .chart-showcase-tabs a[data-demo-view="charts"]'
        : `#dashboards a[data-demo-dashboard="${CSS.escape(target)}"]`;
      const link = document.querySelector(selector);
      if (link) {
        link.click();
        const stage = document.querySelector('#dashboards .chart-showcase-stage');
        const reduced = window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
        if (stage) stage.scrollIntoView({ block: 'center', behavior: reduced ? 'auto' : 'smooth' });
      }
    });
  });

  render();
}

export function initPlatformUplift() {
  if (typeof document !== 'undefined') document.documentElement.dataset.upliftReady = 'true';
  initOrchestrationExplorer();
  initRolloutsWorkbench();
  initRuntimesExplorer();
  initTelemetryPlayground();
}

if (typeof document !== 'undefined') {
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', initPlatformUplift, { once: true });
  else initPlatformUplift();
}
