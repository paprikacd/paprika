/**
 * Client-side Kubernetes engineering tools for /tools/ (#250).
 * All calculations execute strictly inside the browser. Pasted manifests and
 * parameters are never transmitted over the network or sent to analytics.
 */

export function parseCpuMillicores(raw) {
  const value = String(raw ?? '').trim();
  if (/^\d+(?:\.\d+)?m$/.test(value)) return Math.round(Number(value.slice(0, -1)));
  if (/^\d+(?:\.\d+)?$/.test(value)) return Math.round(Number(value) * 1000);
  return 0;
}

export function parseMemoryMiB(raw) {
  const value = String(raw ?? '').trim();
  const match = value.match(/^(\d+(?:\.\d+)?)(Ki|Mi|Gi|Ti)?$/i);
  if (!match) return 0;
  const num = Number(match[1]);
  const unit = (match[2] || 'Mi').toLowerCase();
  if (unit === 'ki') return Math.round(num / 1024);
  if (unit === 'gi') return Math.round(num * 1024);
  if (unit === 'ti') return Math.round(num * 1024 * 1024);
  return Math.round(num);
}

export function generateDeploymentYAML(opts = {}) {
  const name = String(opts.name || 'orders-api').trim().replace(/[^a-z0-9-]/gi, '-').toLowerCase() || 'orders-api';
  const namespace = String(opts.namespace || 'prod').trim().replace(/[^a-z0-9-]/gi, '-').toLowerCase() || 'prod';
  const image = String(opts.image || 'ghcr.io/example/orders-api:1.14.2').trim();
  const replicas = Math.max(1, Math.min(200, Number(opts.replicas) || 3));
  const port = Math.max(1, Math.min(65535, Number(opts.port) || 8080));
  const strategy = opts.strategy === 'Recreate' ? 'Recreate' : 'RollingUpdate';
  const maxSurge = String(opts.maxSurge ?? '1').trim() || '1';
  const maxUnavailable = String(opts.maxUnavailable ?? '0').trim() || '0';
  const cpuReq = String(opts.cpuReq || '250m').trim();
  const memReq = String(opts.memReq || '256Mi').trim();
  const cpuLim = String(opts.cpuLim || '1').trim();
  const memLim = String(opts.memLim || '512Mi').trim();
  const readyPath = String(opts.readyPath || '/readyz').trim();
  const livePath = String(opts.livePath || '/healthz').trim();
  const includePDB = opts.includePDB !== false;

  const warnings = [];
  if (/:latest$/i.test(image) || !image.includes(':')) {
    warnings.push('Image tag is unpinned or :latest; pin a semver tag or immutable @sha256: digest.');
  }
  if (parseCpuMillicores(cpuReq) <= 0 || parseMemoryMiB(memReq) <= 0) {
    warnings.push('Requests must be positive Kubernetes CPU/memory quantities so the scheduler can place pods accurately.');
  }
  if (parseCpuMillicores(cpuLim) > 0 && parseCpuMillicores(cpuLim) < parseCpuMillicores(cpuReq)) {
    warnings.push('CPU limit is lower than CPU request.');
  }
  if (parseMemoryMiB(memLim) > 0 && parseMemoryMiB(memLim) < parseMemoryMiB(memReq)) {
    warnings.push('Memory limit is lower than memory request.');
  }
  if (replicas === 1 && strategy === 'RollingUpdate' && maxUnavailable !== '0') {
    warnings.push('Single-replica Deployment with maxUnavailable > 0 causes downtime during rollouts.');
  }

  const strategyBlock = strategy === 'Recreate'
    ? '  strategy:\n    type: Recreate'
    : `  strategy:\n    type: RollingUpdate\n    rollingUpdate:\n      maxSurge: ${maxSurge}\n      maxUnavailable: ${maxUnavailable}`;

  let yaml = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: ${name}
  namespace: ${namespace}
  labels:
    app.kubernetes.io/name: ${name}
spec:
  replicas: ${replicas}
${strategyBlock}
  selector:
    matchLabels:
      app.kubernetes.io/name: ${name}
  template:
    metadata:
      labels:
        app.kubernetes.io/name: ${name}
    spec:
      securityContext:
        runAsNonRoot: true
        seccompProfile:
          type: RuntimeDefault
      containers:
        - name: app
          image: ${image}
          ports:
            - name: http
              containerPort: ${port}
          securityContext:
            allowPrivilegeEscalation: false
            readOnlyRootFilesystem: true
            capabilities:
              drop: ["ALL"]
          startupProbe:
            httpGet:
              path: ${livePath}
              port: http
            failureThreshold: 24
            periodSeconds: 5
          readinessProbe:
            httpGet:
              path: ${readyPath}
              port: http
            periodSeconds: 5
            timeoutSeconds: 2
          livenessProbe:
            httpGet:
              path: ${livePath}
              port: http
            periodSeconds: 10
            failureThreshold: 3
          resources:
            requests:
              cpu: "${cpuReq}"
              memory: "${memReq}"
            limits:
              cpu: "${cpuLim}"
              memory: "${memLim}"`;

  if (includePDB && replicas >= 2) {
    const minAvail = Math.max(1, replicas - 1);
    yaml += `\n---\napiVersion: policy/v1\nkind: PodDisruptionBudget\nmetadata:\n  name: ${name}-pdb\n  namespace: ${namespace}\nspec:\n  minAvailable: ${minAvail}\n  selector:\n    matchLabels:\n      app.kubernetes.io/name: ${name}`;
  } else if (includePDB && replicas < 2) {
    warnings.push('PodDisruptionBudget omitted for 1-replica workload (minAvailable: 1 would block node drains).');
  }
  return { yaml, warnings };
}

export function simulateCanaryRollout(opts = {}) {
  const rawWeights = String(opts.weights || '10, 25, 50, 100')
    .split(',')
    .map((n) => Math.max(1, Math.min(100, Number(n.trim()))))
    .filter((n) => Number.isFinite(n) && n > 0);
  const weights = rawWeights.length ? rawWeights : [10, 25, 50, 100];
  const thresholdPct = Math.max(0.1, Number(opts.errorThresholdPct) || 1.0);
  const injectedStep = Number(opts.injectErrorAtStep) || 0;
  const injectedErrorPct = Math.max(0, Number(opts.injectedErrorPct) || 0);
  const baselineErrorPct = opts.baselineErrorPct === undefined || opts.baselineErrorPct === '' ? 0.2 : Math.max(0, Number(opts.baselineErrorPct));
  const minRps = opts.canaryRps === undefined || opts.canaryRps === '' ? 50 : Math.max(0, Number(opts.canaryRps));

  const steps = [];
  let abortedAtStep = null;
  let rollbackReason = '';

  for (let i = 0; i < weights.length; i++) {
    const stepNo = i + 1;
    const weight = weights[i];
    const observedErrorPct = (injectedStep > 0 && stepNo >= injectedStep) ? injectedErrorPct : baselineErrorPct;
    let status = 'promoted';
    let note = `Error rate ${observedErrorPct.toFixed(2)}% within <= ${thresholdPct.toFixed(2)}% threshold.`;
    if (minRps <= 0) {
      status = 'paused-no-traffic';
      note = 'Zero observed canary traffic: gate refuses to infer health from empty series.';
      abortedAtStep = stepNo;
      rollbackReason = note;
    } else if (observedErrorPct > thresholdPct) {
      status = 'aborted-rollback';
      note = `Observed error rate ${observedErrorPct.toFixed(2)}% exceeded ${thresholdPct.toFixed(2)}%; rolled back to 0% canary / 100% stable.`;
      abortedAtStep = stepNo;
      rollbackReason = note;
    }
    steps.push({ step: stepNo, weight, observedErrorPct, thresholdPct, status, note });
    if (abortedAtStep !== null) break;
  }

  return {
    steps,
    finalOutcome: abortedAtStep === null ? 'Promoted (100%)' : 'Aborted & Rolled Back (0% Canary)',
    abortedAtStep,
    rollbackReason,
  };
}

function flattenManifest(raw) {
  const trimmed = String(raw || '').trim();
  if (!trimmed) return {};
  if (trimmed.startsWith('{')) {
    try {
      const obj = JSON.parse(trimmed);
      return flattenObject(obj);
    } catch { /* fall through to line parser */ }
  }
  const map = {};
  const stack = [];
  for (const rawLine of trimmed.split('\n')) {
    const line = rawLine.replace(/#.*$/, '');
    if (!line.trim() || line.trim() === '---') continue;
    const indent = line.search(/\S/);
    const clean = line.trim().replace(/^-\s+/, '');
    const colon = clean.indexOf(':');
    if (colon < 0) continue;
    const key = clean.slice(0, colon).trim();
    const val = clean.slice(colon + 1).trim();
    while (stack.length && stack[stack.length - 1].indent >= indent) stack.pop();
    const fullKey = [...stack.map((s) => s.key), key].join('.');
    if (val === '') {
      stack.push({ indent, key });
    } else {
      map[fullKey] = val.replace(/^["']|["']$/g, '');
    }
  }
  return map;
}

function flattenObject(obj, prefix = '', out = {}) {
  if (!obj || typeof obj !== 'object') return out;
  for (const [key, val] of Object.entries(obj)) {
    const path = prefix ? `${prefix}.${key}` : key;
    if (val && typeof val === 'object' && !Array.isArray(val)) flattenObject(val, path, out);
    else out[path] = Array.isArray(val) ? JSON.stringify(val) : String(val);
  }
  return out;
}

function classifyDiffRisk(key) {
  const k = key.toLowerCase();
  if (/(image|privileged|rbac|role|serviceaccount|hostnetwork|hostpid|capabilities|seccomp)/.test(k)) return 'HIGH';
  if (/(replicas|cpu|memory|strategy|maxsurge|maxunavailable|probe|port|env)/.test(k)) return 'MEDIUM';
  return 'LOW';
}

export function diffKubernetesManifests(desiredText, observedText) {
  const desired = flattenManifest(desiredText);
  const observed = flattenManifest(observedText);
  const allKeys = [...new Set([...Object.keys(desired), ...Object.keys(observed)])].sort();
  const entries = [];
  for (const key of allKeys) {
    const d = desired[key];
    const o = observed[key];
    if (d === o) continue;
    const kind = d === undefined ? 'extra-live' : o === undefined ? 'missing-live' : 'changed';
    entries.push({ key, kind, desired: d ?? '(absent)', observed: o ?? '(absent)', risk: classifyDiffRisk(key) });
  }
  const hasHigh = entries.some((e) => e.risk === 'HIGH');
  const hasMedium = entries.some((e) => e.risk === 'MEDIUM');
  const riskLevel = entries.length === 0 ? 'SYNCED' : hasHigh ? 'HIGH' : hasMedium ? 'MEDIUM' : 'LOW';
  const summary = entries.length === 0
    ? 'Desired and observed manifests match across all inspected fields.'
    : `${entries.length} field difference(s) detected (highest risk: ${riskLevel}).`;
  return { entries, riskLevel, summary };
}

export function calculateCapacitySurge(opts = {}) {
  const replicas = Math.max(1, Number(opts.replicas) || 4);
  const cpuReqM = Math.max(1, parseCpuMillicores(opts.cpuReq || '250m'));
  const memReqMi = Math.max(1, parseMemoryMiB(opts.memReq || '256Mi'));
  const maxSurgeRaw = String(opts.maxSurge ?? '25%').trim();
  const maxUnavailRaw = String(opts.maxUnavailable ?? '0').trim();
  const pdbMinRaw = String(opts.pdbMinAvailable ?? '3').trim();

  const parseCount = (raw, roundUp) => {
    if (raw.endsWith('%')) {
      const pct = Number(raw.slice(0, -1)) / 100;
      return roundUp ? Math.ceil(replicas * pct) : Math.floor(replicas * pct);
    }
    return Math.max(0, Number(raw) || 0);
  };

  const surgePods = parseCount(maxSurgeRaw, true);
  const unavailPods = parseCount(maxUnavailRaw, false);
  const pdbMinPods = pdbMinRaw.endsWith('%') ? Math.ceil(replicas * (Number(pdbMinRaw.slice(0, -1)) / 100)) : Math.max(0, Number(pdbMinRaw) || 0);

  const peakPods = replicas + surgePods;
  const minAvailablePods = Math.max(0, replicas - unavailPods);
  const warnings = [];
  const pdbSafe = pdbMinPods < replicas || replicas === 1;
  if (pdbMinPods >= replicas && replicas > 1) {
    warnings.push(`PDB minAvailable (${pdbMinPods}) >= replicas (${replicas}): voluntary node drains will deadlock.`);
  }
  if (minAvailablePods < pdbMinPods) {
    warnings.push(`RollingUpdate min available (${minAvailablePods}) drops below PDB minAvailable (${pdbMinPods}).`);
  }
  if (surgePods === 0 && unavailPods === 0) {
    warnings.push('Both maxSurge and maxUnavailable resolve to 0: Kubernetes rejects this strategy.');
  }
  return {
    steadyPods: replicas,
    surgePods,
    peakPods,
    minAvailablePods,
    pdbMinPods,
    steadyCpuMillicores: replicas * cpuReqM,
    peakCpuMillicores: peakPods * cpuReqM,
    steadyMemMiB: replicas * memReqMi,
    peakMemMiB: peakPods * memReqMi,
    pdbSafe,
    warnings,
  };
}

function escapeHTML(value) {
  return String(value ?? '').replace(/[&<>"']/g, (ch) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[ch]);
}

function signalToolComplete() {
  if (typeof window === 'undefined') return;
  try {
    window.dispatchEvent(new CustomEvent('paprika:analytics', { detail: { name: 'tool_complete' } }));
  } catch { /* ignore */ }
}

function renderCanarySvg(sim) {
  const width = 640;
  const height = 180;
  const stepWidth = Math.floor((width - 80) / Math.max(sim.steps.length, 1));
  const bars = sim.steps.map((s, idx) => {
    const x = 44 + idx * stepWidth;
    const barH = Math.max(12, Math.round((s.weight / 100) * 100));
    const y = 132 - barH;
    const fill = s.status === 'promoted' ? '#3f6b48' : s.status === 'aborted-rollback' ? '#b84a39' : '#8a6b2e';
    return `<g>
      <rect x="${x}" y="${y}" width="${Math.max(36, stepWidth - 22)}" height="${barH}" fill="${fill}"/>
      <text x="${x + Math.max(18, (stepWidth - 22) / 2)}" y="${y - 6}" text-anchor="middle" font-size="12" fill="#1d2d3d" font-weight="600">${s.weight}%</text>
      <text x="${x + Math.max(18, (stepWidth - 22) / 2)}" y="152" text-anchor="middle" font-size="11" fill="#4f555a">Step ${s.step} (${s.observedErrorPct.toFixed(1)}%)</text>
    </g>`;
  }).join('');
  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${width} ${height}" width="${width}" height="${height}" role="img" aria-label="Canary step traffic weights and outcome"><rect width="${width}" height="${height}" fill="#f7f9fb" stroke="rgba(29,31,32,.14)"/><line x1="32" y1="132" x2="${width - 24}" y2="132" stroke="#5980a6"/>${bars}</svg>`;
}

export function mountToolsPage(root = typeof document !== 'undefined' ? document : null) {
  if (!root || !root.querySelector('[data-k8s-tools]')) return;

  // Tab switching
  const tabs = [...root.querySelectorAll('[data-tool-tab]')];
  const panels = [...root.querySelectorAll('[data-tool-panel]')];
  const activate = (id) => {
    for (const tab of tabs) {
      const on = tab.getAttribute('data-tool-tab') === id;
      tab.setAttribute('aria-selected', String(on));
      tab.classList.toggle('is-active', on);
    }
    for (const panel of panels) {
      panel.hidden = panel.getAttribute('data-tool-panel') !== id;
    }
  };
  for (const tab of tabs) {
    tab.addEventListener('click', () => activate(tab.getAttribute('data-tool-tab')));
  }

  // 1. Deployment YAML Generator
  const genForm = root.querySelector('#tool-yaml-form');
  const genOut = root.querySelector('#tool-yaml-output');
  const genWarn = root.querySelector('#tool-yaml-warnings');
  const renderGen = (emit = false) => {
    if (!genForm || !genOut) return;
    const fd = new FormData(genForm);
    const res = generateDeploymentYAML({
      name: fd.get('name'), namespace: fd.get('namespace'), image: fd.get('image'),
      replicas: fd.get('replicas'), port: fd.get('port'), strategy: fd.get('strategy'),
      maxSurge: fd.get('maxSurge'), maxUnavailable: fd.get('maxUnavailable'),
      cpuReq: fd.get('cpuReq'), memReq: fd.get('memReq'), cpuLim: fd.get('cpuLim'), memLim: fd.get('memLim'),
      includePDB: fd.get('includePDB') === 'on',
    });
    genOut.textContent = res.yaml;
    if (genWarn) {
      genWarn.innerHTML = res.warnings.length
        ? `<ul class="tool-warnings">${res.warnings.map((w) => `<li>${escapeHTML(w)}</li>`).join('')}</ul>`
        : '<p class="tool-ok">No validation warnings detected.</p>';
    }
    if (emit) signalToolComplete();
  };
  genForm?.addEventListener('input', () => renderGen(false));
  genForm?.addEventListener('submit', (e) => { e.preventDefault(); renderGen(true); });
  root.querySelector('#tool-yaml-copy')?.addEventListener('click', () => {
    navigator.clipboard?.writeText(genOut?.textContent || '').catch(() => {});
    signalToolComplete();
  });
  renderGen(false);

  // 2. Canary Rollout Simulator
  const canaryForm = root.querySelector('#tool-canary-form');
  const canaryOut = root.querySelector('#tool-canary-output');
  const renderCanary = (emit = false) => {
    if (!canaryForm || !canaryOut) return;
    const fd = new FormData(canaryForm);
    const sim = simulateCanaryRollout({
      weights: fd.get('weights'),
      errorThresholdPct: fd.get('errorThresholdPct'),
      baselineErrorPct: fd.get('baselineErrorPct'),
      injectErrorAtStep: fd.get('injectErrorAtStep'),
      injectedErrorPct: fd.get('injectedErrorPct'),
      canaryRps: fd.get('canaryRps'),
    });
    canaryOut.innerHTML = `<p class="tool-outcome"><strong>Outcome:</strong> ${escapeHTML(sim.finalOutcome)}</p>${renderCanarySvg(sim)}<ol class="tool-step-list">${sim.steps.map((s) => `<li><strong>Step ${s.step} (${s.weight}%)</strong> — <code>${escapeHTML(s.status)}</code>: ${escapeHTML(s.note)}</li>`).join('')}</ol>`;
    if (emit) signalToolComplete();
  };
  canaryForm?.addEventListener('input', () => renderCanary(false));
  canaryForm?.addEventListener('submit', (e) => { e.preventDefault(); renderCanary(true); });
  renderCanary(false);

  // 3. Manifest Diff
  const diffForm = root.querySelector('#tool-diff-form');
  const diffOut = root.querySelector('#tool-diff-output');
  const renderDiff = (emit = false) => {
    if (!diffForm || !diffOut) return;
    const fd = new FormData(diffForm);
    const res = diffKubernetesManifests(fd.get('desired'), fd.get('observed'));
    diffOut.innerHTML = `<p class="tool-outcome"><strong>${escapeHTML(res.riskLevel)}</strong> — ${escapeHTML(res.summary)}</p>` + (res.entries.length
      ? `<div class="table-scroll" role="region" aria-label="Manifest differences" tabindex="0"><table class="tool-table"><thead><tr><th>Field</th><th>Status</th><th>Risk</th><th>Desired</th><th>Observed</th></tr></thead><tbody>${res.entries.map((e) => `<tr><td><code>${escapeHTML(e.key)}</code></td><td>${escapeHTML(e.kind)}</td><td><span class="risk-pill risk-${escapeHTML(e.risk.toLowerCase())}">${escapeHTML(e.risk)}</span></td><td><code>${escapeHTML(e.desired)}</code></td><td><code>${escapeHTML(e.observed)}</code></td></tr>`).join('')}</tbody></table></div>`
      : '');
    if (emit) signalToolComplete();
  };
  diffForm?.addEventListener('input', () => renderDiff(false));
  diffForm?.addEventListener('submit', (e) => { e.preventDefault(); renderDiff(true); });
  renderDiff(false);

  // 4. Capacity & Rollout Surge Calculator
  const capForm = root.querySelector('#tool-capacity-form');
  const capOut = root.querySelector('#tool-capacity-output');
  const renderCap = (emit = false) => {
    if (!capForm || !capOut) return;
    const fd = new FormData(capForm);
    const r = calculateCapacitySurge({
      replicas: fd.get('replicas'), cpuReq: fd.get('cpuReq'), memReq: fd.get('memReq'),
      maxSurge: fd.get('maxSurge'), maxUnavailable: fd.get('maxUnavailable'), pdbMinAvailable: fd.get('pdbMinAvailable'),
    });
    capOut.innerHTML = `<div class="tool-kpi-grid">
      <div><span>Steady Pods</span><strong>${r.steadyPods}</strong></div>
      <div><span>Peak Surge Pods</span><strong>${r.peakPods} (+${r.surgePods})</strong></div>
      <div><span>Peak CPU Requests</span><strong>${r.peakCpuMillicores}m</strong></div>
      <div><span>Peak Memory Requests</span><strong>${r.peakMemMiB} MiB</strong></div>
    </div>` + (r.warnings.length
      ? `<ul class="tool-warnings">${r.warnings.map((w) => `<li>${escapeHTML(w)}</li>`).join('')}</ul>`
      : '<p class="tool-ok">Rollout surge and PDB disruption budgets are consistent.</p>');
    if (emit) signalToolComplete();
  };
  capForm?.addEventListener('input', () => renderCap(false));
  capForm?.addEventListener('submit', (e) => { e.preventDefault(); renderCap(true); });
  renderCap(false);
}

if (typeof document !== 'undefined') {
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', () => mountToolsPage(document));
  else mountToolsPage(document);
}
