import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { resolve, dirname } from 'node:path';
import { fileURLToPath } from 'node:url';
import {
  ORCHESTRATION_FLOWS,
  evaluateCanaryScenario,
  BLUEGREEN_STATES,
  COMPUTE_RUNTIMES,
  TELEMETRY_SERIES,
  buildTelemetrySVGGeometry,
} from './platform-uplift.js';

const here = dirname(fileURLToPath(import.meta.url));

test('ORCHESTRATION_FLOWS defines all four CLI workflows with real outputs', () => {
  for (const key of ['watch', 'apply', 'runs', 'promote']) {
    const flow = ORCHESTRATION_FLOWS[key];
    assert.ok(flow, `missing flow ${key}`);
    assert.match(flow.cmd, /^paprika /);
    assert.ok(flow.title.length > 5);
    assert.ok(flow.output.includes(flow.cmd));
  }
});

test('evaluateCanaryScenario computes progressive soak, fail-closed hold, and auto-rollback', () => {
  const healthy = evaluateCanaryScenario({ stepIndex: 2, probeMode: 'healthy', router: 'gateway-api' });
  assert.equal(healthy.desiredWeight, 25);
  assert.equal(healthy.effectiveCanary, 25);
  assert.equal(healthy.stableWeight, 75);
  assert.equal(healthy.soakSeconds, 180);
  assert.equal(healthy.tone, 'ok');
  assert.match(healthy.routerYAML, /provider: gateway-api/);
  assert.match(healthy.routerYAML, /# weight: 25/);

  const rollback = evaluateCanaryScenario({ stepIndex: 3, probeMode: 'error-spike', router: 'istio' });
  assert.equal(rollback.desiredWeight, 50);
  assert.equal(rollback.effectiveCanary, 0);
  assert.equal(rollback.stableWeight, 100);
  assert.equal(rollback.tone, 'fail');
  assert.match(rollback.verdictTitle, /Rolled Back/i);
  assert.match(rollback.routerYAML, /provider: istio/);
  assert.match(rollback.routerYAML, /# weight: 0/);

  const zeroTraffic = evaluateCanaryScenario({ stepIndex: 1, probeMode: 'zero-traffic', router: 'chart-weight' });
  assert.equal(zeroTraffic.effectiveCanary, 10);
  assert.equal(zeroTraffic.tone, 'warn');
  assert.match(zeroTraffic.errRate, /undefined/i);
  assert.match(zeroTraffic.verdictTitle, /Fail-Closed/i);
  assert.match(zeroTraffic.routerYAML, /canaryWeight: 10/);
});

test('BLUEGREEN_STATES covers preview, fail-closed gate block, promotion, and warm switchback', () => {
  for (const key of ['preview', 'blocked', 'promoted', 'switchback']) {
    const state = BLUEGREEN_STATES[key];
    assert.ok(state, `missing blue-green state ${key}`);
    assert.ok(state.probes.length >= 3);
    assert.ok(state.yaml.length > 40);
  }
  assert.equal(BLUEGREEN_STATES.blocked.tone, 'fail');
  assert.match(BLUEGREEN_STATES.switchback.verdictTitle, /Switchback/i);
});

test('COMPUTE_RUNTIMES covers sandbox, kubernetes, instance, and knative with manifests', () => {
  for (const key of ['sandbox', 'kubernetes', 'instance', 'knative']) {
    const rt = COMPUTE_RUNTIMES[key];
    assert.ok(rt, `missing compute runtime ${key}`);
    assert.ok(rt.providers.length >= 3);
    assert.ok(rt.manifest.split('\n').length >= 6);
    assert.ok(rt.isolation && rt.placement && rt.telemetry && rt.governance);
  }
  assert.match(COMPUTE_RUNTIMES.sandbox.manifest, /kind: Sandbox/);
  assert.match(COMPUTE_RUNTIMES.knative.manifest, /serving\.knative\.dev\/v1/);
});

test('TELEMETRY_SERIES and buildTelemetrySVGGeometry emit finite SVG coordinates', () => {
  for (const svc of Object.values(TELEMETRY_SERIES)) {
    for (const [windowKey, win] of Object.entries(svc.windows)) {
      assert.equal(win.labels.length, win.rps.length, `${svc.label} ${windowKey} labels/rps length`);
      assert.equal(win.p99.length, win.rps.length, `${svc.label} ${windowKey} p99/rps length`);
      assert.equal(win.err.length, win.rps.length, `${svc.label} ${windowKey} err/rps length`);
      const geom = buildTelemetrySVGGeometry(win.rps);
      assert.equal(geom.points.length, win.rps.length);
      assert.match(geom.linePath, /^M\d+/);
      assert.match(geom.areaPath, /Z$/);
      for (const pt of geom.points) {
        assert.ok(Number.isFinite(pt.x) && Number.isFinite(pt.y));
      }
    }
  }
});

test('landing/index.html wires all four platform pillars while preserving install & demo contracts', () => {
  const html = readFileSync(resolve(here, 'index.html'), 'utf8');
  for (const marker of [
    'id="orchestration"',
    'id="rollouts"',
    'id="runtimes"',
    'data-telemetry-playground',
    'platform-uplift.css',
    'platform-uplift.js',
    'demo-rollouts.webp',
  ]) {
    assert.ok(html.includes(marker), `expected ${marker} in landing/index.html`);
  }
  const copyTargets = [...html.matchAll(/data-copy-target="([^"]+)"/g)].map((m) => m[1]);
  assert.equal(copyTargets.length, 8, 'must preserve exact 8 install/MCP copy targets');
});
