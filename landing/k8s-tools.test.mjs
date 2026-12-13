import test from 'node:test';
import assert from 'node:assert/strict';
import {
  calculateCapacitySurge,
  diffKubernetesManifests,
  generateDeploymentYAML,
  simulateCanaryRollout,
} from './k8s-tools.js';

test('generateDeploymentYAML emits hardened Deployment + PDB and flags :latest', () => {
  const safe = generateDeploymentYAML({ name: 'checkout', namespace: 'prod', image: 'ghcr.io/org/checkout:2.1.0', replicas: 3 });
  assert.match(safe.yaml, /kind: Deployment/);
  assert.match(safe.yaml, /kind: PodDisruptionBudget/);
  assert.match(safe.yaml, /readinessProbe:/);
  assert.equal(safe.warnings.length, 0);

  const risky = generateDeploymentYAML({ name: 'checkout', image: 'ghcr.io/org/checkout:latest', replicas: 1, maxUnavailable: '1' });
  assert.ok(risky.warnings.some((w) => w.includes(':latest')));
  assert.ok(risky.warnings.some((w) => w.includes('downtime')));
});

test('simulateCanaryRollout promotes healthy steps and rolls back on threshold breach or zero traffic', () => {
  const ok = simulateCanaryRollout({ weights: '10, 25, 50, 100', errorThresholdPct: 1.0, baselineErrorPct: 0.2, canaryRps: 40 });
  assert.equal(ok.abortedAtStep, null);
  assert.equal(ok.steps.length, 4);

  const rolledBack = simulateCanaryRollout({ weights: '10, 25, 50, 100', errorThresholdPct: 1.0, injectErrorAtStep: 2, injectedErrorPct: 3.5, canaryRps: 40 });
  assert.equal(rolledBack.abortedAtStep, 2);
  assert.equal(rolledBack.steps.length, 2);
  assert.equal(rolledBack.steps[1].status, 'aborted-rollback');

  const noTraffic = simulateCanaryRollout({ weights: '10, 25', canaryRps: 0 });
  assert.equal(noTraffic.abortedAtStep, 1);
  assert.equal(noTraffic.steps[0].status, 'paused-no-traffic');
});

test('diffKubernetesManifests flags image changes as HIGH risk and replica drift as MEDIUM', () => {
  const desired = 'kind: Deployment\nspec:\n  replicas: 3\n  image: ghcr.io/org/app:v2\n';
  const observed = 'kind: Deployment\nspec:\n  replicas: 2\n  image: ghcr.io/org/app:v1\n';
  const diff = diffKubernetesManifests(desired, observed);
  assert.equal(diff.riskLevel, 'HIGH');
  assert.equal(diff.entries.length, 2);
  assert.equal(diff.entries.find((e) => e.key.includes('image')).risk, 'HIGH');
  assert.equal(diff.entries.find((e) => e.key.includes('replicas')).risk, 'MEDIUM');
});

test('calculateCapacitySurge computes peak surge resources and detects PDB deadlock', () => {
  const clean = calculateCapacitySurge({ replicas: 4, cpuReq: '250m', memReq: '256Mi', maxSurge: '25%', maxUnavailable: '0', pdbMinAvailable: '3' });
  assert.equal(clean.peakPods, 5);
  assert.equal(clean.peakCpuMillicores, 1250);
  assert.equal(clean.peakMemMiB, 1280);
  assert.equal(clean.pdbSafe, true);
  assert.equal(clean.warnings.length, 0);

  const deadlock = calculateCapacitySurge({ replicas: 3, cpuReq: '500m', memReq: '512Mi', maxSurge: '1', maxUnavailable: '0', pdbMinAvailable: '3' });
  assert.equal(deadlock.pdbSafe, false);
  assert.ok(deadlock.warnings.some((w) => w.includes('deadlock')));
});
