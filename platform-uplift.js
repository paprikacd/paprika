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

export const CORRELATION_STEPS = [
  { key: 'alert', num: '01 · Alert', title: 'Alert Firing', sub: 'Span & SLO rule breach' },
  { key: 'trace', num: '02 · Trace', title: 'Trace Waterfall', sub: 'Multi-service OTel spans' },
  { key: 'events', num: '03 · Events', title: 'Event Correlation', sub: 'Deploy → incident arc' },
  { key: 'health', num: '04 · App', title: 'App Health & Logs', sub: 'SLO, probes & pod logs' },
  { key: 'dashboard', num: '05 · Board', title: 'Rich Dashboard', sub: 'Topology, heatmap & MCP' },
];

export const MCP_AUTHORING_PIPELINE = {
  endpoint: 'POST /observe/mcp',
  scope: 'paprika:observe + paprika:insights:write',
  note: 'The Observe MCP schema exposes 12 lint-verified rich widget templates (topology, span-waterfall, heatmap, slo-summary, flamegraph, stacked bars) so agents author demoset-grade boards and visually verify them via render_dashboard.',
  code: `// 1. Inspect available providers & rich plugin schemas
tools/call list_insights_providers {}
tools/call get_insights_schema { "kind": "plugin" }

// 2. Validate & live-execute all queries before saving
tools/call validate_dashboard {
  "execute": true,
  "dashboard": {
    "id": "tracing-alert-correlation",
    "title": "Tracing Alerts & Incident Correlation",
    "widgets": [
      { "type": "slo-summary",   "id": "checkout-slo" },
      { "type": "topology",      "id": "service-map" },
      { "type": "span-waterfall","id": "trace-waterfall" },
      { "type": "heatmap",       "id": "latency-heatmap" },
      { "type": "bar",           "id": "alert-severity-mix" },
      { "type": "table",         "id": "firing-alerts-table" }
    ]
  }
}

// 3. Persist dashboard & render native PNG proof
tools/call create_dashboard { "dashboard": { ... } }
tools/call render_dashboard {
  "id": "tracing-alert-correlation",
  "theme": "dark",
  "width": 1440
}`,
};

export const CORRELATION_SCENARIOS = {
  'checkout-db-pool': {
    appMeta: 'commerce/checkout-api · v2.15.0-rc2 (canary 25%)',
    statusBadge: 'Critical · 5 alerts firing',
    statusTone: 'fail',
    demoDashboard: 'example-paprika-storefront-service',
    alert: {
      title: 'Checkout Trace Waterfall: pgxpool.Acquire Span Error Burst',
      subtitle: 'Rule checkout-trace-db-span-errors targeting commerce/checkout-api · HMAC-SHA256 verified · Slack + PagerDuty',
      badge: 'critical · firing 36m',
      tone: 'fail',
      metrics: [
        { label: 'Observed value', value: '12.4%', note: 'Evaluated live every 5s' },
        { label: 'Alert threshold', value: '> 2.0%', note: 'OTel spanmetrics rule' },
        { label: 'Linked target', value: 'checkout-api', note: 'Deep-linked to trace & board' },
      ],
      runbook: [
        { step: 'step 1', title: 'Inspect correlated OTel trace', detail: 'Open trace 4bf92f3577b34da6a3ce929d0e0e4736 to isolate downstream pgxpool.Acquire wait.' },
        { step: 'step 2', title: 'Compare canary vs stable revision', detail: 'Verify checkout-api-canary-6d9a2e1f8-z8q1 (v2.15.0-rc2) against stable v2.14.3 baseline (64ms).' },
        { step: 'step 3', title: 'Hold or abort progressive rollout', detail: 'Freeze commerce/checkout-api-rollout at step 1 (25% weight) until pool cap is restored.' },
      ],
      mcpEndpoint: 'POST /observe/mcp',
      mcpScope: 'paprika:observe',
      mcpNote: 'Observe MCP exposes every firing rule, live metric evaluation, target application, and linked Insights dashboard.',
      mcpCode: `// Request
tools/call list_alert_rules {
  "application": "commerce/checkout-api",
  "state": "firing"
}

// Response (structuredContent)
{
  "total": 5, "firingCount": 5,
  "rules": [{
    "id": "checkout-trace-db-span-errors",
    "severity": "critical", "state": "firing",
    "lastValue": 12.4, "threshold": 2.0, "unit": "%",
    "application": "commerce/checkout-api",
    "dashboardId": "tracing-alert-correlation"
  }]
}`,
    },
    trace: {
      title: 'Multi-service OTel Trace · 4bf92f35…4736',
      subtitle: 'Trace 4bf92f3577b34da6a3ce929d0e0e4736 · POST /api/v2/checkout · 1,182ms · 5 services · 2 error spans on canary',
      badge: '1,182ms · HTTP 503',
      tone: 'fail',
      traceId: '4bf92f3577b34da6a3ce929d0e0e4736',
      totalMs: 1182,
      defaultSpanIdx: 3,
      spans: [
        {
          id: 'sp-edge',
          service: 'edge-gateway',
          op: 'POST /api/v2/checkout',
          depth: 0,
          startMs: 0,
          durMs: 1182,
          tone: 'fail',
          attrs: ['http.status_code=503', 'net.host.name=checkout.prod', 'paprika.release=rel-284'],
          event: 'Upstream returned 503 Service Unavailable after 1,170ms (canary route weight 25%)',
        },
        {
          id: 'sp-auth',
          service: 'auth-session',
          op: 'grpc.VerifyToken',
          depth: 1,
          startMs: 14,
          durMs: 28,
          tone: 'ok',
          attrs: ['rpc.system=grpc', 'rpc.grpc.status_code=OK', 'k8s.pod.name=auth-session-7b4d-q9x2'],
          event: '',
        },
        {
          id: 'sp-chk',
          service: 'checkout-api',
          op: 'CheckoutHandler.SubmitOrder',
          depth: 1,
          startMs: 46,
          durMs: 1118,
          tone: 'fail',
          attrs: ['service.version=v2.15.0-rc2', 'k8s.pod.name=checkout-api-canary-6d9a2e1f8-z8q1', 'canary.track=true'],
          event: 'Order submit aborted: downstream pgxpool.Acquire deadline exceeded',
        },
        {
          id: 'sp-pgx',
          service: 'checkout-api',
          op: 'pgxpool.Acquire (orders-db)',
          depth: 2,
          startMs: 74,
          durMs: 964,
          tone: 'fail',
          attrs: ['db.system=postgresql', 'db.pool.max_conns=8', 'db.pool.waiting=41', 'error.type=context.DeadlineExceeded'],
          event: 'EXCEPTION: context deadline exceeded waiting for idle conn (max_conns=8 lowered from 32 in v2.15.0-rc2)',
        },
        {
          id: 'sp-pay',
          service: 'payments-ledger',
          op: 'grpc.ReserveAuthHold',
          depth: 2,
          startMs: 1044,
          durMs: 108,
          tone: 'warn',
          attrs: ['rpc.system=grpc', 'retry.attempt=1', 'ledger.action=compensate_void'],
          event: 'Compensating void issued because order reservation failed',
        },
      ],
      mcpEndpoint: 'POST /observe/mcp',
      mcpScope: 'paprika:observe',
      mcpNote: 'Click any span row to inspect its OpenTelemetry attributes and recorded exception event.',
      mcpCode: `// Request
tools/call query_traces {
  "service": "checkout-api",
  "status": "error",
  "minDurationMs": 500,
  "limit": 5
}

// Response (trace detail)
{
  "traceId": "4bf92f3577b34da6a3ce929d0e0e4736",
  "durationMs": 1182,
  "rootSpan": "edge-gateway POST /api/v2/checkout",
  "errorSpans": [
    "checkout-api pgxpool.Acquire (964ms, max_conns=8)"
  ]
}`,
    },
    events: {
      title: 'Correlated Timeline · Rollout → Pool Exhaustion → Alert → Hold',
      subtitle: 'Kubernetes Events, Paprika Release transitions, and Alert transitions stitched onto one chronological rail',
      badge: '4 correlated events',
      tone: 'warn',
      items: [
        {
          time: '12:04:12',
          kind: 'ReleaseStarted',
          tone: 'info',
          title: 'Canary rollout commerce/checkout-api-rollout advanced to step 1 (25% weight)',
          detail: 'Revision v2.15.0-rc2 applied ConfigMap diff PG_POOL_MAX=8 (previously 32).',
        },
        {
          time: '12:06:04',
          kind: 'SpanErrorBurst',
          tone: 'fail',
          title: 'OpenTelemetry error spans surged 0.14% → 12.4% on checkout-api-canary',
          detail: 'pgxpool.Acquire queue depth crossed 40 waiting goroutines; p99 jumped from 64ms to 1,182ms.',
        },
        {
          time: '12:06:20',
          kind: 'AlertFiring',
          tone: 'fail',
          title: 'Alert checkout-trace-db-span-errors transitioned pending → firing (critical)',
          detail: 'Correlated with 124× 1h/5m SLO burn alert and linked to dashboard tracing-alert-correlation.',
        },
        {
          time: '12:06:45',
          kind: 'CanaryHeld',
          tone: 'warn',
          title: 'Paprika rollout controller held promotion at 25% (fail-closed gate)',
          detail: 'AnalysisRun checkout-canary-gate failed 5xx & p99 probes; automatic abort queued after soak window.',
        },
      ],
      mcpEndpoint: 'POST /observe/mcp',
      mcpScope: 'paprika:observe',
      mcpNote: 'list_events fuses Kubernetes events, alert state transitions, and rollout milestones into one filtered feed.',
      mcpCode: `// Request
tools/call list_events {
  "application": "commerce/checkout-api",
  "window": "1h",
  "includeAlertTransitions": true
}

// Response (structuredContent)
{
  "total": 4,
  "events": [
    { "type": "ReleaseStarted", "rev": "v2.15.0-rc2", "weight": 25 },
    { "type": "SpanErrorBurst", "span": "pgxpool.Acquire", "rate": 12.4 },
    { "type": "AlertFiring",    "rule": "checkout-trace-db-span-errors" },
    { "type": "CanaryHeld",     "reason": "analysis-gate-failed" }
  ]
}`,
    },
    health: {
      title: 'Application Health, SLO Burn & Live Canary Pod Logs',
      subtitle: 'Readiness, sync state, active alert rollups, and structured pod logs scoped to commerce/checkout-api',
      badge: 'Degraded · SLO Breaching',
      tone: 'fail',
      checks: [
        { label: 'App Health & Sync', value: 'Degraded / Synced', note: '3/4 pods Ready · canary pod CrashLoop/503' },
        { label: '30d Error Budget', value: '48.56% left', note: '124× burn rate (1h/5m fast window)' },
        { label: 'Active Alerts', value: '5 firing', note: '2 critical · 2 warning · 1 SLO burn' },
      ],
      logs: `2026-12-16T12:06:11.402Z WARN  pod=checkout-api-canary-6d9a2e1f8-z8q1 rev=v2.15.0-rc2 trace_id=4bf92f3577b34da6a3ce929d0e0e4736 msg="pgxpool acquire slow" wait_ms=812 pool_max=8 waiting=37
2026-12-16T12:06:11.554Z ERROR pod=checkout-api-canary-6d9a2e1f8-z8q1 rev=v2.15.0-rc2 trace_id=4bf92f3577b34da6a3ce929d0e0e4736 msg="submit order failed" err="context deadline exceeded" http_status=503
2026-12-16T12:06:12.019Z INFO  pod=checkout-api-stable-5c8b4f9d2-k2m9 rev=v2.14.3     trace_id=91c8a0e12d4b77f809ac13f26a82d104 msg="submit order ok" dur_ms=61 pool_max=32 http_status=200`,
      mcpEndpoint: 'POST /mcp',
      mcpScope: 'paprika:fleet:read',
      mcpNote: 'Fleet MCP (/mcp) inspects live Application health, resource diffs, and pod logs with zero kubeconfig sprawl.',
      mcpCode: `// Request (Fleet MCP)
tools/call get_application {
  "namespace": "commerce",
  "name": "checkout-api"
}
tools/call get_logs {
  "namespace": "commerce",
  "pod": "checkout-api-canary-6d9a2e1f8-z8q1",
  "tailLines": 50
}

// Response
{
  "phase": "Degraded", "sync": "Synced",
  "alertsFiring": 5, "canaryWeight": 25,
  "sloState": "breaching", "burnRate1h": 124.2
}`,
    },
    dashboard: {
      title: 'Correlated Rich Dashboard · tracing-alert-correlation',
      subtitle: '14 widgets across 5 analytical rows: SLO burn, service topology, span waterfall, latency heatmap & alert triage',
      badge: '14/14 widgets live',
      tone: 'ok',
      nodes: [
        { name: 'edge-gateway', metric: '545 rps', tone: 'warn', x: 18, y: 52 },
        { name: 'checkout-api', metric: '12.4% err', tone: 'fail', x: 146, y: 52 },
        { name: 'orders-db', metric: '8/8 conns', tone: 'fail', x: 274, y: 18 },
        { name: 'payments-ledger', metric: '108ms p99', tone: 'ok', x: 274, y: 86 },
      ],
      ops: [
        { name: 'pgxpool.Acquire (orders-db)', p99: '964ms', pct: 92, tone: 'fail' },
        { name: 'CheckoutHandler.SubmitOrder', p99: '1,118ms', pct: 100, tone: 'fail' },
        { name: 'grpc.ReserveAuthHold', p99: '108ms', pct: 26, tone: 'warn' },
        { name: 'grpc.VerifyToken', p99: '28ms', pct: 10, tone: 'ok' },
      ],
      mcpEndpoint: 'POST /observe/mcp',
      mcpScope: 'paprika:observe + paprika:insights:write',
      mcpNote: 'Click "Author rich board" above to see the exact MCP sequence that validates, creates, and renders this board.',
      mcpCode: `// Request (Verify saved dashboard live)
tools/call query_dashboard {
  "id": "tracing-alert-correlation",
  "timeRange": "6h"
}

// Response
{
  "dashboardId": "tracing-alert-correlation",
  "widgetsTotal": 14, "widgetsOk": 14,
  "slo": { "state": "breaching", "budgetRemainingPct": 48.56 },
  "renderCheck": "native-go-svg-png: PASS (1440x960)"
}`,
    },
  },
  'search-shard-fanout': {
    appMeta: 'search/search-indexer · v4.9.1 (shard-3 rebalance)',
    statusBadge: 'Warning · 2 alerts firing',
    statusTone: 'warn',
    demoDashboard: 'example-paprika-platform-command',
    alert: {
      title: 'Search Fan-out Tail Latency: Shard-3 Segment Merge Contention',
      subtitle: 'Rule search-shard-p99-regression targeting search/search-indexer · OTel histogram p99 · Ops channel',
      badge: 'warning · firing 18m',
      tone: 'warn',
      metrics: [
        { label: 'Observed p99', value: '642 ms', note: 'Shard-3 hot partition' },
        { label: 'Alert threshold', value: '> 350 ms', note: '5m rolling p99 budget' },
        { label: 'Linked target', value: 'search-indexer', note: 'Deep-linked to trace & board' },
      ],
      runbook: [
        { step: 'step 1', title: 'Inspect scatter-gather trace', detail: 'Compare shard-0/1/2 (~42ms) against shard-3 (588ms) inside trace 7a11e90c3f8412b09e2d84a1cc3098b2.' },
        { step: 'step 2', title: 'Confirm background compaction event', detail: 'Check K8s event stream for index-compactor CronJob throttling IO on node-pool-search-2.' },
        { step: 'step 3', title: 'Pause compaction or shift read replica', detail: 'Route read queries to shard-3-replica while Lucene segment merge completes.' },
      ],
      mcpEndpoint: 'POST /observe/mcp',
      mcpScope: 'paprika:observe',
      mcpNote: 'Alert instances carry target application, firing duration, threshold metadata, and exact dashboard links.',
      mcpCode: `// Request
tools/call list_alert_instances {
  "application": "search/search-indexer",
  "state": "firing"
}

// Response (structuredContent)
{
  "total": 2, "firingCount": 2,
  "instances": [{
    "ruleId": "search-shard-p99-regression",
    "severity": "warning", "state": "firing",
    "value": 642, "threshold": 350, "unit": "ms",
    "labels": { "shard": "shard-3" }
  }]
}`,
    },
    trace: {
      title: 'Multi-service OTel Trace · 7a11e90c…98b2',
      subtitle: 'Trace 7a11e90c3f8412b09e2d84a1cc3098b2 · GET /api/v1/search?q=espresso · 642ms · shard-3 merge lock',
      badge: '642ms · Tail Skew',
      tone: 'warn',
      traceId: '7a11e90c3f8412b09e2d84a1cc3098b2',
      totalMs: 642,
      defaultSpanIdx: 3,
      spans: [
        {
          id: 'sp-s-root',
          service: 'search-gateway',
          op: 'GET /api/v1/search',
          depth: 0,
          startMs: 0,
          durMs: 642,
          tone: 'warn',
          attrs: ['http.status_code=200', 'search.fanout.shards=4', 'search.slowest_shard=shard-3'],
          event: 'Scatter-gather waited 546ms for shard-3 after shards 0–2 returned',
        },
        {
          id: 'sp-s-0',
          service: 'search-indexer',
          op: 'QueryShard(shard-0)',
          depth: 1,
          startMs: 18,
          durMs: 41,
          tone: 'ok',
          attrs: ['search.shard=0', 'index.cache_hit=true', 'k8s.node=vke-search-01'],
          event: '',
        },
        {
          id: 'sp-s-1',
          service: 'search-indexer',
          op: 'QueryShard(shard-1)',
          depth: 1,
          startMs: 18,
          durMs: 46,
          tone: 'ok',
          attrs: ['search.shard=1', 'index.cache_hit=true', 'k8s.node=vke-search-01'],
          event: '',
        },
        {
          id: 'sp-s-3',
          service: 'search-indexer',
          op: 'QueryShard(shard-3) · MergeWait',
          depth: 1,
          startMs: 20,
          durMs: 588,
          tone: 'warn',
          attrs: ['search.shard=3', 'io.iops_throttled=true', 'merge.segments=19', 'k8s.node=vke-search-02'],
          event: 'CONTENTION: Lucene tier-3 segment merge holding NVMe IO queue (512ms wait)',
        },
        {
          id: 'sp-s-rank',
          service: 'ranking-scorer',
          op: 'MergeAndRerankTop50',
          depth: 1,
          startMs: 610,
          durMs: 26,
          tone: 'ok',
          attrs: ['ml.model=bm25-v3', 'docs.scored=200'],
          event: '',
        },
      ],
      mcpEndpoint: 'POST /observe/mcp',
      mcpScope: 'paprika:observe',
      mcpNote: 'Span waterfalls immediately separate normal shards (41ms) from the single straggler shard (588ms).',
      mcpCode: `// Request
tools/call query_traces {
  "service": "search-indexer",
  "minDurationMs": 350,
  "limit": 5
}

// Response
{
  "traceId": "7a11e90c3f8412b09e2d84a1cc3098b2",
  "durationMs": 642,
  "stragglerSpan": "QueryShard(shard-3) 588ms (io.iops_throttled=true)"
}`,
    },
    events: {
      title: 'Correlated Timeline · Bulk Ingest → Compaction → Shard Skew',
      subtitle: 'CronJob schedule, node IO pressure, and latency alert correlated automatically by namespace & workload',
      badge: '3 correlated events',
      tone: 'warn',
      items: [
        {
          time: '11:48:00',
          kind: 'CronJobStarted',
          tone: 'info',
          title: 'search/catalog-compactor-294128 scheduled full tier-3 merge on vke-search-02',
          detail: 'Compacted 19 segments (14.2 GiB) concurrently with peak midday catalog traffic.',
        },
        {
          time: '11:51:18',
          kind: 'NodeIOPressure',
          tone: 'warn',
          title: 'NVMe write queue depth spiked on node vke-search-02 hosting shard-3',
          detail: 'Read latency on shard-3 rose 12× while shard-0/1/2 on vke-search-01 stayed flat.',
        },
        {
          time: '11:52:05',
          kind: 'AlertFiring',
          tone: 'warn',
          title: 'Alert search-shard-p99-regression firing (642ms > 350ms)',
          detail: 'Attached trace exemplar 7a11e90c3f8412b09e2d84a1cc3098b2 and linked platform-command board.',
        },
      ],
      mcpEndpoint: 'POST /observe/mcp',
      mcpScope: 'paprika:observe',
      mcpNote: 'Cross-referencing CronJob events against shard span skew explains tail latency in seconds.',
      mcpCode: `// Request
tools/call list_events {
  "application": "search/search-indexer",
  "window": "1h"
}

// Response
{
  "total": 3,
  "events": [
    { "type": "CronJobStarted", "job": "catalog-compactor-294128" },
    { "type": "NodeIOPressure", "node": "vke-search-02", "shard": "shard-3" },
    { "type": "AlertFiring",    "rule": "search-shard-p99-regression" }
  ]
}`,
    },
    health: {
      title: 'Application Health, Shard Readiness & Compaction Logs',
      subtitle: 'All pods remain Ready with 0% 5xx, while p99 budget warns on shard-3 IO contention',
      badge: 'Healthy (Latency Warn)',
      tone: 'warn',
      checks: [
        { label: 'App Health & Sync', value: 'Healthy / Synced', note: '4/4 StatefulSet shards Ready · 0 restarts' },
        { label: '30d Latency SLO', value: '91.40% left', note: '6.8× burn on p99 < 350ms target' },
        { label: 'Active Alerts', value: '2 firing', note: '0 critical · 2 warning (shard-3)' },
      ],
      logs: `2026-12-16T11:51:42.104Z WARN  pod=search-indexer-3 node=vke-search-02 trace_id=7a11e90c3f8412b09e2d84a1cc3098b2 msg="segment merge throttling readers" merge_segments=19 io_wait_ms=512
2026-12-16T11:51:42.681Z INFO  pod=search-indexer-3 node=vke-search-02 trace_id=7a11e90c3f8412b09e2d84a1cc3098b2 msg="query completed slow" shard=3 dur_ms=588 docs=50
2026-12-16T11:51:42.710Z INFO  pod=search-indexer-0 node=vke-search-01 trace_id=7a11e90c3f8412b09e2d84a1cc3098b2 msg="query completed" shard=0 dur_ms=41 docs=50`,
      mcpEndpoint: 'POST /mcp',
      mcpScope: 'paprika:fleet:read',
      mcpNote: 'Agents can pull StatefulSet pod logs per shard and compare them with node inventory over Fleet MCP.',
      mcpCode: `// Request (Fleet MCP)
tools/call get_application {
  "namespace": "search",
  "name": "search-indexer"
}
tools/call get_logs {
  "namespace": "search",
  "pod": "search-indexer-3",
  "tailLines": 50
}

// Response
{
  "phase": "Healthy", "sync": "Synced",
  "alertsFiring": 2, "readyReplicas": "4/4"
}`,
    },
    dashboard: {
      title: 'Correlated Rich Dashboard · Platform Command & Shard Heatmap',
      subtitle: 'Pinpoints shard-level skew with service flow topology, latency heatmaps, and trace exemplars on one board',
      badge: '12/12 widgets live',
      tone: 'ok',
      nodes: [
        { name: 'search-gateway', metric: '890 rps', tone: 'ok', x: 18, y: 52 },
        { name: 'shard-0..2', metric: '42ms p99', tone: 'ok', x: 146, y: 18 },
        { name: 'shard-3', metric: '588ms p99', tone: 'warn', x: 146, y: 86 },
        { name: 'ranking-scorer', metric: '26ms p99', tone: 'ok', x: 274, y: 52 },
      ],
      ops: [
        { name: 'QueryShard(shard-3) · MergeWait', p99: '588ms', pct: 95, tone: 'warn' },
        { name: 'GET /api/v1/search (root)', p99: '642ms', pct: 100, tone: 'warn' },
        { name: 'QueryShard(shard-1)', p99: '46ms', pct: 12, tone: 'ok' },
        { name: 'MergeAndRerankTop50', p99: '26ms', pct: 8, tone: 'ok' },
      ],
      mcpEndpoint: 'POST /observe/mcp',
      mcpScope: 'paprika:observe + paprika:insights:write',
      mcpNote: 'Click "Author rich board" above to see how MCP builds and visually verifies dashboards across 36 chart types.',
      mcpCode: `// Request
tools/call query_dashboard {
  "id": "example-paprika-platform-command",
  "timeRange": "6h"
}

// Response
{
  "dashboardId": "example-paprika-platform-command",
  "widgetsTotal": 12, "widgetsOk": 12,
  "renderCheck": "native-go-svg-png: PASS (1440x960)"
}`,
    },
  },
};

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

function initCorrelationWorkbench() {
  const root = document.querySelector('[data-correlation-workbench]');
  if (!root) return;

  const scenarioBtns = [...root.querySelectorAll('[data-corr-scenario]')];
  const stepTabs = [...root.querySelectorAll('[data-corr-step]')];
  const mcpModeBtns = [...root.querySelectorAll('[data-corr-mcp-mode]')];
  const stageEl = root.querySelector('[data-corr-stage]');
  const prevBtn = root.querySelector('[data-corr-prev]');
  const nextBtn = root.querySelector('[data-corr-next]');

  let scenarioKey = 'checkout-db-pool';
  let stepKey = 'alert';
  let mcpMode = 'step';
  let selectedSpanIdx = CORRELATION_SCENARIOS[scenarioKey].trace.defaultSpanIdx;

  const toneColors = {
    fail: { fill: '#fdf4f4', stroke: '#a33d3d', text: '#7b2222' },
    warn: { fill: '#fef9ef', stroke: '#b9770e', text: '#7a4b00' },
    ok: { fill: '#f2f8f3', stroke: '#3f6b48', text: '#244a2c' },
  };

  function jumpToLiveDemo(dashboardId) {
    const link = document.querySelector(`#dashboards a[data-demo-dashboard="${CSS.escape(dashboardId)}"]`);
    if (link) {
      link.click();
      const stage = document.querySelector('#dashboards .chart-showcase-stage');
      const reduced = window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
      if (stage) stage.scrollIntoView({ block: 'center', behavior: reduced ? 'auto' : 'smooth' });
    }
  }

  function renderTopologySVG(nodes) {
    const [n0, n1, n2, n3] = nodes;
    const isFanout = n1.y < 40 && n2.y > 60;
    const edges = isFanout
      ? [
          [n0.x + 104, n0.y + 20, n1.x, n1.y + 20, '#5980a6'],
          [n0.x + 104, n0.y + 20, n2.x, n2.y + 20, '#b9770e'],
          [n1.x + 104, n1.y + 20, n3.x, n3.y + 20, '#5980a6'],
          [n2.x + 104, n2.y + 20, n3.x, n3.y + 20, '#b9770e'],
        ]
      : [
          [n0.x + 104, n0.y + 20, n1.x, n1.y + 20, '#5980a6'],
          [n1.x + 104, n1.y + 20, n2.x, n2.y + 20, '#a33d3d'],
          [n1.x + 104, n1.y + 20, n3.x, n3.y + 20, '#3f6b48'],
        ];

    const edgeMarkup = edges.map(([x1, y1, x2, y2, color]) => (
      `<line x1="${x1}" y1="${y1}" x2="${x2}" y2="${y2}" stroke="${color}" stroke-width="2" stroke-dasharray="${color === '#a33d3d' ? '4 3' : ''}"/>`
    )).join('');

    const nodeMarkup = nodes.map((nd) => {
      const c = toneColors[nd.tone] || toneColors.ok;
      return `<g>`
        + `<rect x="${nd.x}" y="${nd.y}" width="104" height="40" fill="${c.fill}" stroke="${c.stroke}" stroke-width="1.5"/>`
        + `<text x="${nd.x + 52}" y="${nd.y + 16}" text-anchor="middle" fill="#0d1b2a" font-size="10.5" font-weight="600" font-family="ui-monospace,monospace">${escapeHTML(nd.name)}</text>`
        + `<text x="${nd.x + 52}" y="${nd.y + 31}" text-anchor="middle" fill="${c.text}" font-size="10" font-family="ui-monospace,monospace">${escapeHTML(nd.metric)}</text>`
        + `</g>`;
    }).join('');

    return `<svg class="corr-topo-svg" viewBox="0 0 396 142" role="img" aria-label="Synthetic service dependency topology">${edgeMarkup}${nodeMarkup}</svg>`;
  }

  function renderStage(sc) {
    if (!stageEl) return;
    if (stepKey === 'alert') {
      const a = sc.alert;
      stageEl.innerHTML = [
        `<div class="corr-stage-head"><div><h3>${escapeHTML(a.title)}</h3><p>${escapeHTML(a.subtitle)}</p></div><span class="uplift-badge" data-tone="${escapeHTML(a.tone)}">${escapeHTML(a.badge)}</span></div>`,
        `<div class="corr-metrics-strip">${a.metrics.map((m) => (
          `<div class="corr-metric-box"><span>${escapeHTML(m.label)}</span><strong>${escapeHTML(m.value)}</strong><small>${escapeHTML(m.note)}</small></div>`
        )).join('')}</div>`,
        `<ul class="corr-list">${a.runbook.map((r) => (
          `<li><div><strong>${escapeHTML(r.title)}</strong><small>${escapeHTML(r.detail)}</small></div><code>${escapeHTML(r.step)}</code></li>`
        )).join('')}</ul>`,
      ].join('');
      return;
    }

    if (stepKey === 'trace') {
      const t = sc.trace;
      const idx = Math.max(0, Math.min(t.spans.length - 1, selectedSpanIdx));
      const active = t.spans[idx];
      const rows = t.spans.map((sp, i) => {
        const leftPct = ((sp.startMs / t.totalMs) * 100).toFixed(2);
        const widthPct = Math.max(2, (sp.durMs / t.totalMs) * 100).toFixed(2);
        const indent = sp.depth * 10;
        return `<button type="button" class="corr-wf-row" data-corr-span="${i}" aria-pressed="${i === idx}">`
          + `<span class="corr-wf-svc" style="padding-left:${indent}px"><b>${escapeHTML(sp.service)}</b><span>${escapeHTML(sp.op)}</span></span>`
          + `<span class="corr-wf-track"><span class="corr-wf-bar" data-tone="${escapeHTML(sp.tone)}" style="left:${leftPct}%;width:${widthPct}%"></span></span>`
          + `<span class="corr-wf-dur">${sp.durMs}ms</span>`
          + `</button>`;
      }).join('');

      const attrs = active.attrs.map((kv) => `<span class="corr-attr-chip">${escapeHTML(kv)}</span>`).join('');
      const ev = active.event
        ? `<div class="corr-span-event">${escapeHTML(active.event)}</div>`
        : '';

      stageEl.innerHTML = [
        `<div class="corr-stage-head"><div><h3>${escapeHTML(t.title)}</h3><p>${escapeHTML(t.subtitle)}</p></div><span class="uplift-badge" data-tone="${escapeHTML(t.tone)}">${escapeHTML(t.badge)}</span></div>`,
        `<div class="corr-waterfall"><div class="corr-wf-head"><span>Trace ${escapeHTML(t.traceId.slice(0, 16))}… · ${t.spans.length} spans</span><span>0ms → ${t.totalMs}ms</span></div><div class="corr-wf-rows">${rows}</div></div>`,
        `<div class="corr-span-detail" data-corr-span-detail><div class="corr-span-detail-head"><span>Selected span · ${escapeHTML(active.service)} · ${escapeHTML(active.op)}</span><span>+${active.startMs}ms · ${active.durMs}ms</span></div><div class="corr-attr-grid">${attrs}</div>${ev}</div>`,
      ].join('');
      return;
    }

    if (stepKey === 'events') {
      const e = sc.events;
      stageEl.innerHTML = [
        `<div class="corr-stage-head"><div><h3>${escapeHTML(e.title)}</h3><p>${escapeHTML(e.subtitle)}</p></div><span class="uplift-badge" data-tone="${escapeHTML(e.tone)}">${escapeHTML(e.badge)}</span></div>`,
        `<ul class="corr-timeline">${e.items.map((it) => (
          `<li data-tone="${escapeHTML(it.tone)}"><span class="corr-tl-time">${escapeHTML(it.time)}</span><div class="corr-tl-body"><strong>${escapeHTML(it.title)}</strong><p>${escapeHTML(it.detail)}</p></div><span class="uplift-badge" data-tone="${escapeHTML(it.tone)}">${escapeHTML(it.kind)}</span></li>`
        )).join('')}</ul>`,
      ].join('');
      return;
    }

    if (stepKey === 'health') {
      const h = sc.health;
      stageEl.innerHTML = [
        `<div class="corr-stage-head"><div><h3>${escapeHTML(h.title)}</h3><p>${escapeHTML(h.subtitle)}</p></div><span class="uplift-badge" data-tone="${escapeHTML(h.tone)}">${escapeHTML(h.badge)}</span></div>`,
        `<div class="corr-metrics-strip">${h.checks.map((c) => (
          `<div class="corr-metric-box"><span>${escapeHTML(c.label)}</span><strong>${escapeHTML(c.value)}</strong><small>${escapeHTML(c.note)}</small></div>`
        )).join('')}</div>`,
        `<pre class="corr-log-box">${escapeHTML(h.logs)}</pre>`,
      ].join('');
      return;
    }

    const d = sc.dashboard;
    stageEl.innerHTML = [
      `<div class="corr-stage-head"><div><h3>${escapeHTML(d.title)}</h3><p>${escapeHTML(d.subtitle)}</p></div><span class="uplift-badge" data-tone="${escapeHTML(d.tone)}">${escapeHTML(d.badge)}</span></div>`,
      `<div class="corr-mini-board">`
        + `<div class="corr-mini-panel"><div class="corr-mini-panel-head"><span>Service topology</span><span>OTel edges</span></div>${renderTopologySVG(d.nodes)}</div>`
        + `<div class="corr-mini-panel"><div class="corr-mini-panel-head"><span>Span latency breakdown</span><span>p99 ms</span></div><div class="corr-op-bars">${d.ops.map((op) => (
          `<div class="corr-op-row"><div class="corr-op-row-top"><span>${escapeHTML(op.name)}</span><span>${escapeHTML(op.p99)}</span></div><div class="corr-op-track"><div class="corr-op-fill" data-tone="${escapeHTML(op.tone)}" style="width:${op.pct}%"></div></div></div>`
        )).join('')}</div></div>`
      + `</div>`,
      `<div style="display:flex;align-items:center;justify-content:space-between;flex-wrap:wrap;gap:10px">`
        + `<span class="corr-foot-note">Includes SLO burn, service topology, span waterfall, heatmap &amp; alert tables.</span>`
        + `<button type="button" class="uplift-pill" data-corr-open-demo="${escapeHTML(sc.demoDashboard)}">Explore live console below ↓</button>`
      + `</div>`,
    ].join('');
  }

  function render() {
    const sc = CORRELATION_SCENARIOS[scenarioKey] || CORRELATION_SCENARIOS['checkout-db-pool'];
    const stepIdx = CORRELATION_STEPS.findIndex((s) => s.key === stepKey);
    const activeStep = sc[stepKey] || sc.alert;

    scenarioBtns.forEach((btn) => btn.setAttribute('aria-pressed', String(btn.dataset.corrScenario === scenarioKey)));
    stepTabs.forEach((tab) => {
      const selected = tab.dataset.corrStep === stepKey;
      tab.setAttribute('aria-selected', String(selected));
      tab.tabIndex = selected ? 0 : -1;
    });
    mcpModeBtns.forEach((btn) => btn.setAttribute('aria-pressed', String(btn.dataset.corrMcpMode === mcpMode)));

    const metaEl = root.querySelector('[data-corr-app-meta]');
    if (metaEl) metaEl.textContent = sc.appMeta;
    const badgeEl = root.querySelector('[data-corr-status-badge]');
    if (badgeEl) {
      badgeEl.dataset.tone = sc.statusTone;
      badgeEl.textContent = sc.statusBadge;
    }

    renderStage(sc);

    const mcpEndpointEl = root.querySelector('[data-corr-mcp-endpoint]');
    const mcpScopeEl = root.querySelector('[data-corr-mcp-scope]');
    const mcpCodeEl = root.querySelector('[data-corr-mcp-code]');
    const mcpNoteEl = root.querySelector('[data-corr-mcp-note]');

    if (mcpMode === 'author') {
      if (mcpEndpointEl) mcpEndpointEl.textContent = MCP_AUTHORING_PIPELINE.endpoint;
      if (mcpScopeEl) mcpScopeEl.textContent = MCP_AUTHORING_PIPELINE.scope;
      if (mcpCodeEl) mcpCodeEl.textContent = MCP_AUTHORING_PIPELINE.code;
      if (mcpNoteEl) mcpNoteEl.textContent = MCP_AUTHORING_PIPELINE.note;
    } else {
      if (mcpEndpointEl) mcpEndpointEl.textContent = activeStep.mcpEndpoint;
      if (mcpScopeEl) mcpScopeEl.textContent = activeStep.mcpScope;
      if (mcpCodeEl) mcpCodeEl.textContent = activeStep.mcpCode;
      if (mcpNoteEl) mcpNoteEl.textContent = activeStep.mcpNote;
    }

    if (prevBtn) prevBtn.disabled = stepIdx <= 0;
    if (nextBtn) nextBtn.disabled = stepIdx >= CORRELATION_STEPS.length - 1;
  }

  scenarioBtns.forEach((btn) => btn.addEventListener('click', () => {
    scenarioKey = btn.dataset.corrScenario;
    selectedSpanIdx = CORRELATION_SCENARIOS[scenarioKey]?.trace.defaultSpanIdx ?? 0;
    render();
  }));

  stepTabs.forEach((tab, idx) => {
    tab.addEventListener('click', () => {
      stepKey = tab.dataset.corrStep;
      render();
    });
    tab.addEventListener('keydown', (event) => {
      let nextIdx = -1;
      if (event.key === 'ArrowRight') nextIdx = (idx + 1) % stepTabs.length;
      else if (event.key === 'ArrowLeft') nextIdx = (idx - 1 + stepTabs.length) % stepTabs.length;
      else if (event.key === 'Home') nextIdx = 0;
      else if (event.key === 'End') nextIdx = stepTabs.length - 1;
      if (nextIdx >= 0) {
        event.preventDefault();
        stepKey = stepTabs[nextIdx].dataset.corrStep;
        render();
        stepTabs[nextIdx].focus();
      }
    });
  });

  mcpModeBtns.forEach((btn) => btn.addEventListener('click', () => {
    mcpMode = btn.dataset.corrMcpMode === 'author' ? 'author' : 'step';
    render();
  }));

  if (prevBtn) {
    prevBtn.addEventListener('click', () => {
      const idx = CORRELATION_STEPS.findIndex((s) => s.key === stepKey);
      if (idx > 0) {
        stepKey = CORRELATION_STEPS[idx - 1].key;
        render();
      }
    });
  }
  if (nextBtn) {
    nextBtn.addEventListener('click', () => {
      const idx = CORRELATION_STEPS.findIndex((s) => s.key === stepKey);
      if (idx < CORRELATION_STEPS.length - 1) {
        stepKey = CORRELATION_STEPS[idx + 1].key;
        render();
      }
    });
  }

  if (stageEl) {
    stageEl.addEventListener('click', (event) => {
      const spanBtn = event.target.closest('[data-corr-span]');
      if (spanBtn) {
        selectedSpanIdx = Number(spanBtn.dataset.corrSpan);
        render();
        return;
      }
      const demoBtn = event.target.closest('[data-corr-open-demo]');
      if (demoBtn) {
        jumpToLiveDemo(demoBtn.dataset.corrOpenDemo);
      }
    });
  }

  render();
}

export function initPlatformUplift() {
  if (typeof document !== 'undefined') document.documentElement.dataset.upliftReady = 'true';
  initOrchestrationExplorer();
  initRolloutsWorkbench();
  initRuntimesExplorer();
  initCorrelationWorkbench();
  initTelemetryPlayground();
}

if (typeof document !== 'undefined') {
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', initPlatformUplift, { once: true });
  else initPlatformUplift();
}
