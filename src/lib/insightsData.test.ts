import test from 'node:test';
import assert from 'node:assert/strict';
import {
  buildInsightsDataset,
  clampCursorIndex,
  formatMetricNumber,
} from './insightsData';

test('formatMetricNumber formats integers, decimals, units, and explicit nulls cleanly', () => {
  assert.equal(formatMetricNumber(null, 2, 'ms'), '—');
  assert.equal(formatMetricNumber(1240, 0, 'req/s'), '1,240 req/s');
  assert.equal(formatMetricNumber(0.42, 2, '%'), '0.42 %');
});

test('clampCursorIndex keeps keyboard and hover indices in bounds', () => {
  assert.equal(clampCursorIndex(-3, 31), 0);
  assert.equal(clampCursorIndex(99, 31), 30);
  assert.equal(clampCursorIndex(18, 31), 18);
});

test('buildInsightsDataset preserves explicit missing-sample bands and varies by service', () => {
  const checkout = buildInsightsDataset('checkout-api', 'Production', '30m');
  const payments = buildInsightsDataset('payments-api', 'Production', '30m');

  assert.equal(checkout.samples.length, 31);
  assert.equal(checkout.samples[22].p95, null);
  assert.equal(checkout.samples[23].p95, null);
  assert.equal(checkout.samples[24].p95, null);
  assert.notEqual(checkout.samples[18].p95, null);
  assert.ok((payments.samples[18].p95 ?? 0) > (checkout.samples[18].p95 ?? 0));
  assert.equal(checkout.calendarDays.length, 42);
});
