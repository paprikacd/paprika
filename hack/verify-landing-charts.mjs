#!/usr/bin/env node
// Usage:
//   node hack/verify-landing-charts.mjs <built-directory>     landing page plus the gallery at <built-directory>/charts
//   node hack/verify-landing-charts.mjs --gallery <dist-dir> the widget lab build alone (static checks and size budget)
import assert from 'node:assert/strict';
import { existsSync, readFileSync, readdirSync, statSync } from 'node:fs';
import { resolve, dirname, join, relative } from 'node:path';
import { fileURLToPath } from 'node:url';

const project = resolve(dirname(fileURLToPath(import.meta.url)), '..');

// Gallery size budget, measured on the widget lab build on 2026-11-24:
//   JS total 2,468,209 B; largest JS file 852,755 B (assets/index-*.js); fonts 1,176,152 B; directory 4,727,693 B.
// Each limit is the measurement plus 10%. Per-file limits: PNG 300 KiB, any other image 400 KiB.
// jsTotal re-measured 2026-12-09 after the paprika-charts port: 2,856,790 B (limit 3,142,469 B).
// The +234 KB over master is the lazily loaded country/state map layers; owner-approved.
const BUDGET = {
  jsTotal: 3142469,
  jsLargest: 937031,
  fontsTotal: 1293767,
  directoryTotal: 5200462,
  png: 300 * 1024,
  image: 400 * 1024,
};
// The chart wall's own module (ui/packages/insights/lab/src/wall), measured on 2026-12-23: JS 3,189,644 B, CSS 381,567 B.
// Each limit is the measurement plus 10%. It loads when a reader comes near the wall, never with the page.
const WALL_BUDGET = { js: 3508608, css: 419724 };
const FONT = /\.(ttf|otf|woff2?)$/;
const IMAGE = /\.(png|webp|jpe?g|gif|svg|avif)$/;

function walk(dir) {
  return readdirSync(dir, { withFileTypes: true }).flatMap(entry => {
    const path = join(dir, entry.name);
    return entry.isDirectory() ? walk(path) : [path];
  });
}

function verifyGallerySize(galleryDir) {
  const files = walk(galleryDir).map(path => ({ name: relative(galleryDir, path), bytes: statSync(path).size }));
  const sum = (items) => items.reduce((total, item) => total + item.bytes, 0);
  const js = files.filter(file => file.name.endsWith('.js'));
  const fonts = files.filter(file => FONT.test(file.name));
  const largestJs = js.reduce((largest, file) => (file.bytes > largest.bytes ? file : largest), { name: '', bytes: 0 });
  const measured = `measured ${sum(js)} B JS, largest ${largestJs.bytes} B, fonts ${sum(fonts)} B, directory ${sum(files)} B`;
  assert.ok(sum(js) <= BUDGET.jsTotal, `Gallery JavaScript exceeds ${BUDGET.jsTotal} B (${measured})`);
  assert.ok(largestJs.bytes <= BUDGET.jsLargest, `Largest gallery script ${largestJs.name} exceeds ${BUDGET.jsLargest} B`);
  assert.ok(sum(fonts) <= BUDGET.fontsTotal, `Gallery fonts exceed ${BUDGET.fontsTotal} B (${measured})`);
  assert.ok(sum(files) <= BUDGET.directoryTotal, `Gallery directory exceeds ${BUDGET.directoryTotal} B (${measured})`);
  for (const file of files) {
    if (file.name.endsWith('.png')) assert.ok(file.bytes <= BUDGET.png, `${file.name} is ${file.bytes} B; PNG limit is ${BUDGET.png} B`);
    if (IMAGE.test(file.name)) assert.ok(file.bytes <= BUDGET.image, `${file.name} is ${file.bytes} B; image limit is ${BUDGET.image} B`);
  }
  return files.length;
}

function verifyGallery(chartsDir) {
  const gallery = readFileSync(join(chartsDir, 'index.html'), 'utf8');
  assert.match(gallery, /Paprika.*Chart/i, 'The gallery must describe charts');
  assert.match(gallery, /assets\/index-[^"']+\.js/, 'Missing Vite module entry');
  assert.match(gallery, /assets\/index-[^"']+\.css/, 'Missing Vite stylesheet entry');
  const allAssets = [...gallery.matchAll(/(?:src|href)="(\.\/assets\/[^"']+)"/g)].map((match) => match[1]);
  for (const asset of allAssets) {
    assert.ok(existsSync(join(chartsDir, asset)), 'Missing gallery dependency ' + asset);
  }
  assert.ok(existsSync(join(chartsDir, 'fonts/OFL.txt')), 'Retain bundled font attribution');
  return verifyGallerySize(chartsDir);
}

// The charts themselves: one module with its on-demand chunks and one stylesheet.
function verifyWall(dir) {
  for (const asset of ['wall.js', 'style.css']) assert.ok(existsSync(join(dir, asset)), `Missing chart wall asset: line/charts/${asset}`);
  const bytes = (ending) => walk(dir).filter((path) => path.endsWith(ending)).reduce((total, path) => total + statSync(path).size, 0);
  const [js, css] = [bytes('.js'), bytes('.css')];
  assert.ok(js <= WALL_BUDGET.js, `The chart wall's JavaScript is ${js} B; the limit is ${WALL_BUDGET.js} B`);
  assert.ok(css <= WALL_BUDGET.css, `The chart wall's stylesheet is ${css} B; the limit is ${WALL_BUDGET.css} B`);
}

function verifyLanding(dest) {
  const landing = readFileSync(join(dest, 'index.html'), 'utf8');
  assert.match(landing, /id="charts"/, 'Missing the chart wall section');
  assert.ok(landing.includes('href="./charts/"'), 'The chart wall must link the full catalogue');

  // The wall shows each type in the product's chart browser once, under one of its groups.
  const browser = readFileSync(join(project, 'ui/packages/insights/src/chart-browser/chart-types.ts'), 'utf8');
  const types = [...browser.matchAll(/^  "?([a-z][a-z0-9-]+)"?: \{\n    group: "/gm)].map((match) => match[1]).sort();
  const tiles = [...landing.matchAll(/<li class="wx-tile" data-chart="([^"]+)" data-group="([^"]+)"/g)];
  assert.ok(types.length > 0, 'chart-types.ts no longer lists its types by name');
  assert.deepEqual(tiles.map((match) => match[1]).sort(), types, 'The chart wall and the chart browser list different types');
  for (const [, type, group] of tiles) assert.ok(landing.includes(`data-wall-group="${group}"`), `The wall cannot be filtered to ${type}`);
  assert.equal(Number(landing.match(/<span data-chart-count>(\d+)<\/span>/)?.[1]), types.length, 'The landing page states the wrong number of chart types');
  assert.ok(landing.includes(`data-show-all>Show all ${types.length}</button>`), 'The wall button states the wrong number of chart types');
  verifyWall(join(dest, 'line/charts'));
  assert.ok(existsSync(join(dest, '.nojekyll')), 'GitHub Pages must serve generated assets without Jekyll filters');
  verifyGallery(join(dest, 'charts'));
  return tiles.length;
}

const args = process.argv.slice(2);
if (args[0] === '--gallery') {
  if (!args[1]) throw new Error('Usage: node hack/verify-landing-charts.mjs --gallery <dist-directory>');
  const files = verifyGallery(resolve(args[1]));
  console.log('Verified widget lab gallery and its size budget (' + files + ' files).');
} else {
  if (!args[0]) throw new Error('Usage: node hack/verify-landing-charts.mjs [--gallery] <built-directory>');
  const types = verifyLanding(resolve(args[0]));
  console.log('Verified the chart wall (' + types + ' types) and the full chart gallery.');
}
