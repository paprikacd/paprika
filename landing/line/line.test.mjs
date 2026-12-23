import test from 'node:test';
import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import { gateFor, trailFor } from './agents.js';
import { BOARDS } from './boards.js';
import { coverCrop } from './breeze.js';
import { TYPES, WALL, typeOf } from './catalogue.mjs';
import { LOOKS, lookClass, readSeries, shortNumber } from './charts.js';
import { renderBoards, renderTimeline, renderWall } from './render.mjs';
import { WEIGHTS, poppyEdge, rolloutState } from './rollout.js';
import { RANGES, clock, timelineState, valueAt, when } from './timeline.js';

const page = (name) => readFileSync(new URL(`../${name}`, import.meta.url), 'utf8');

test('a healthy canary moves one weight at a time and is promoted at the end', () => {
  WEIGHTS.forEach((weight, step) => {
    const state = rolloutState('healthy', step);
    assert.equal(state.share, weight);
    assert.equal(state.failed, false);
    assert.equal(state.next, WEIGHTS[step + 1] ?? null);
  });
  assert.deepEqual(rolloutState('healthy', 4).steps.at(-1), ['live', 'promoted']);
  assert.equal(rolloutState('healthy', 0).checks.query[0], 'pending');
});

test('errors and an empty query both end in a rollback, never in a pass', () => {
  assert.equal(rolloutState('spike', 1).failed, false);
  for (const [example, step] of [['spike', 2], ['empty', 1]]) {
    const state = rolloutState(example, step);
    assert.ok(state.failed);
    assert.equal(state.share, 0);
    assert.equal(state.next, null);
    assert.equal(state.checks.query[0], 'failed');
    assert.match(state.note, /all traffic went back to release 41/);
  }
});

test('the poppies always have the same number of points, so the shapes can ease into each other', () => {
  const points = (example, step) => poppyEdge(rolloutState(example, step).shares).split(',').length;
  const sizes = new Set(['healthy', 'spike', 'empty'].flatMap((example) => WEIGHTS.map((_, step) => points(example, step))));
  assert.equal(sizes.size, 1);
  // The page is drawn with the same edge the script would draw first.
  assert.ok(page('index.html').includes(`clip-path: ${poppyEdge(rolloutState('healthy', 2).shares)}`));
});

test('what the agent can do follows what it was allowed', () => {
  const all = { fleet: true, act: true, signals: true, boards: true };
  const tools = (scopes) => trailFor({ ...all, ...scopes }).map((step) => step.tool);
  assert.ok(tools({}).includes('rollback_release'));
  assert.ok(!tools({ act: false }).includes('rollback_release'));
  assert.ok(!tools({ fleet: false }).includes('get_rollout'));
  assert.ok(!tools({ boards: false }).includes('patch_dashboard'));
  assert.deepEqual(tools({ signals: false }), ['query_metrics']);
  // Paprika asks for a second confirmation before a rollback, and has no hold.
  assert.match(gateFor(true).note, /second yes/);
  assert.doesNotMatch(JSON.stringify([trailFor(all), gateFor(true)]), /\bhold/i);
  // The first answer is in the markup too, for readers without scripts.
  for (const { text } of trailFor({ ...all, act: false })) assert.ok(page('index.html').includes(text), text);
});

test('the chart wall has a drawing, a name and a group for every chart, and no two the same', () => {
  assert.equal(new Set(WALL.map((chart) => typeOf(chart.drawing))).size, WALL.length);
  assert.equal(Object.keys(TYPES).length, WALL.length);
  const used = new Set([...WALL, ...BOARDS.flatMap((board) => board.charts)].map((chart) => `${chart.drawing}.html`));
  assert.deepEqual([...used].sort(), readdirSync(new URL('chart-drawings/', import.meta.url)).sort());
  const wall = renderWall();
  assert.equal((wall.match(/data-enlarge/g) ?? []).length, WALL.length);
  assert.ok(!/undefined|NaN/.test(wall + renderBoards() + renderTimeline()));
});

test('drawings carry no ids or scripts that could clash when many share a page', () => {
  for (const file of readdirSync(new URL('chart-drawings/', import.meta.url))) {
    assert.doesNotMatch(readFileSync(new URL(`chart-drawings/${file}`, import.meta.url), 'utf8'), /\sid="|<script|\son\w+=/, file);
  }
});

test('a colour look swaps the palette and the ramp and leaves the rest', () => {
  const ember = LOOKS.find((look) => look.id === 'ember');
  assert.equal(lookClass('ck pal-paprika rm-paprika sc-linear', ember), 'ck pal-ember rm-thermal sc-linear');
  assert.equal(lookClass('ck pal-ocean fl-line', ember), 'ck pal-ember fl-line');
});

test('pointing at a chart reads the nearest sample, across midnight too', () => {
  const series = [['p50', ' ms', [1, 2, 3]], ['p99', ' ms', [100.4, 1234.5, 30]]];
  assert.deepEqual(readSeries(series, ['23:00', '00:00', '01:00'], 0.5), { title: '00:00', rows: [['p99', '1,235 ms'], ['p50', '2 ms']] });
  assert.equal(readSeries(series, ['Q1', 'Q2', 'Q3'], 1).title, 'Q3');
  assert.deepEqual([0.126, 12.4, 1234.5].map(shortNumber), ['0.13', '12', '1,235']);
});

test('the breeze crops a picture the way object-fit: cover does', () => {
  assert.deepEqual(coverCrop(200, 100, 100, 100), [0, 0.25, 1, 0.5]);
  assert.deepEqual(coverCrop(100, 100, 200, 100, 1), [0.5, 0, 0.5, 1]);
});

test('every signal stays inside its axis at every range, and last week has no event in it', () => {
  for (const board of BOARDS) {
    board.signals.forEach((signal, index) => {
      for (const { minutes } of RANGES) {
        for (let part = 0; part <= 50; part += 1) {
          for (const lastWeek of [false, true]) {
            const value = valueAt(board, index, part / 50 * minutes, { lastWeek });
            assert.ok(Number.isFinite(value) && value >= (signal.floor ?? 0) && value <= signal.top, `${board.name}, ${signal.name}`);
          }
        }
      }
    });
  }
  const [storefront] = BOARDS;
  const during = (storefront.events[0].ago + storefront.events[1].ago) / 2;
  assert.ok(valueAt(storefront, 1, during) > 300 && valueAt(storefront, 1, during, { lastWeek: true }) < 300);
});

test('the timeline shows only what happened in its range', () => {
  const [storefront] = BOARDS;
  assert.deepEqual(timelineState(storefront).events.map((event) => event.time), ['10:41', '14:20']);
  assert.equal(timelineState(storefront, { range: 60 }).events.length, 0);
  assert.match(timelineState(storefront, { range: 60 }).say, /Nothing changed in the last hour/);
  assert.match(timelineState(storefront, { marks: false }).say, /hidden/);
  assert.ok(timelineState(storefront, { compare: true }).signals.every((signal) => signal.lastWeek));
  assert.equal(clock(0), '18:00');
  assert.deepEqual([0, 1100, 2600].map((ago) => when(ago, 10080)), ['today', 'yesterday', '2 days ago']);
});
