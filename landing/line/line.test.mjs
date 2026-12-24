import test from 'node:test';
import assert from 'node:assert/strict';
import { existsSync, readFileSync } from 'node:fs';
import { gateFor, trailFor } from './agents.js';
import { FIRST, GROUPS, WALL } from './catalogue.mjs';
import { SCENES, paceKeeper, prepare } from './fleet.js';
import { renderWall } from './render.mjs';
import { WEIGHTS, rolloutState, sharesSoFar } from './rollout.js';
import { lanesAt, pack } from './wall.js';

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

test('the picture shows the canary at every step so far, and nothing of the steps to come', () => {
  assert.deepEqual(sharesSoFar(rolloutState('healthy', 2)), [0, 0.1, 0.25, -1, -1]);
  assert.deepEqual(sharesSoFar(rolloutState('healthy', 4)), [0, 0.1, 0.25, 0.5, 1]);
  assert.deepEqual(sharesSoFar(rolloutState('spike', 2)), [0, 0.1, 0, -1, -1]);
  // The page opens on the step the picture opens on.
  assert.deepEqual(SCENES.share.share, sharesSoFar(rolloutState('healthy', 2)));
});

test('every picture on the page is a scene, with a still for each theme and screen', () => {
  const html = page('index.html');
  const used = [...html.matchAll(/data-fleet="([^"]+)"/g)].map((match) => match[1]);
  assert.deepEqual([...used].sort(), Object.keys(SCENES).sort());
  for (const name of used) {
    for (const still of ['light', 'light-phone', 'dark', 'dark-phone']) {
      const path = `line/art/fleet-${name}-${still}.webp`;
      assert.ok(html.includes(`./${path}`) && existsSync(new URL(`../${path}`, import.meta.url)), path);
    }
    for (const phone of [false, true]) {
      const [width, height] = phone ? SCENES[name].phone.size : SCENES[name].size;
      const { toward } = prepare(name, width / height, phone);
      assert.ok(toward.length > 2000 && toward.every(Number.isFinite), `${name} has blocks to draw`);
    }
  }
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

test('the chart wall names every chart once, under a group you can filter to', () => {
  assert.equal(new Set(WALL.map((chart) => chart.type)).size, WALL.length);
  assert.equal(new Set(WALL.map((chart) => chart.name)).size, WALL.length);
  assert.deepEqual([...new Set(WALL.map((chart) => chart.group))].sort(), GROUPS.map((group) => group.id).sort());
  const wall = renderWall();
  assert.equal((wall.match(/data-open-chart/g) ?? []).length, WALL.length);
  assert.equal((wall.match(/data-late/g) ?? []).length, WALL.length - FIRST);
  assert.doesNotMatch(wall, /undefined|NaN/);
});

test('the wall hangs without overlaps, and nearly without gaps, at every width', () => {
  assert.deepEqual([1264, 900, 350].map(lanesAt), [3, 2, 1]);
  for (const lanes of [1, 2, 3]) {
    for (const [name, charts, filled] of [['first', WALL.slice(0, FIRST), 0.95], ['all', WALL, 0.97]]) {
      const { tiles, height } = pack(charts, lanes);
      let area = 0;
      tiles.forEach((tile, index) => {
        assert.ok(tile.x >= 0 && tile.x + tile.width <= lanes && tile.height >= charts[index].height);
        area += tile.width * (tile.height + 12);
        for (const other of tiles.slice(0, index)) {
          const apart = other.x >= tile.x + tile.width || tile.x >= other.x + other.width || other.y >= tile.y + tile.height || tile.y >= other.y + other.height;
          assert.ok(apart, `${name}: ${charts[index].type} overlaps another chart`);
        }
      });
      assert.ok(area / (lanes * (height + 12)) > filled, `${name} in ${lanes} lanes has holes`);
    }
  }
});

test('the pictures stand still for good once the page cannot keep up, and not for one hiccup', () => {
  let calm = false;
  const pace = paceKeeper(() => calm);
  const run = (times, gap) => { for (let frame = 0; frame < times; frame += 1) pace.took(gap); };
  run(1000, 34);
  pace.took(5000);
  assert.equal(pace.still(), false);
  run(4, 1200);
  assert.equal(pace.still(), true);
  run(1000, 34);
  assert.equal(pace.still(), true);
  calm = true;
  assert.equal(paceKeeper(() => calm).still(), true);
});
