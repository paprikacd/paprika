#!/usr/bin/env node
// Usage: node hack/verify-landing-demo.mjs <built-directory>
// Checks the public demo console at <built-directory>/demo and the landing chapter that opens it.
import assert from 'node:assert/strict';
import { existsSync, readFileSync, readdirSync, statSync } from 'node:fs';
import { dirname, join, relative, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const project = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const built = resolve(process.argv[2] ?? '');
assert.ok(process.argv[2] && existsSync(built), 'Usage: node hack/verify-landing-demo.mjs <built-directory>');
const base = (process.env.PAPRIKA_PAGES_BASE ?? '/paprika').replace(/\/+$/, '');
const demoBase = `${base}/demo`;

// Demo size budget, measured on the console export on 2026-12-15: 7,670,409 B (after portable chart kit
// and lazy Alerting, Events, Log Explorer, and Workbenches Hub chunks). The limit is the measurement
// plus 15%, so real growth in the console shows up here and not as a slower landing page.
const BUDGET = { directoryTotal: 8821000 };

function walk(dir) {
  return readdirSync(dir, { withFileTypes: true }).flatMap(entry => {
    const path = join(dir, entry.name);
    return entry.isDirectory() ? walk(path) : [path];
  });
}
const decode = (value) => value.replaceAll('&amp;', '&').replaceAll('&quot;', '"').replaceAll('&#x27;', "'").replaceAll('&lt;', '<').replaceAll('&gt;', '>');

// 1. The demo itself.
const demo = join(built, 'demo');
const pagePath = join(demo, 'dashboard', 'insights', 'index.html');
assert.ok(existsSync(pagePath), 'The demo has no Insights page at demo/dashboard/insights/index.html');
const page = readFileSync(pagePath, 'utf8');
// The page answers the console's API requests itself: no sign-in for /auth/config, "not available" for the rest.
const shim = page.match(/<script data-paprika-demo-shim>(.*?)<\/script>/s)?.[1] ?? '';
assert.ok(shim.includes('"/auth/config"') && shim.includes('503') && shim.includes(`site=${JSON.stringify(`${base}/`)}`), 'The demo page must answer every console API request itself');
assert.ok(page.indexOf('data-paprika-demo-shim') < page.indexOf('<script src='), 'The demo shim must run before the console scripts');
assert.ok(page.includes('<meta name="robots" content="noindex"/>'), 'The demo page must be noindex');
// The demo opens dark; the page paints that ground before the console's scripts have loaded.
assert.ok(page.indexOf('data-paprika-demo-ground') > 0 && page.indexOf('data-paprika-demo-ground') < page.indexOf('<script src='), 'The demo page must paint its dark ground before the console scripts');
const references = [...page.matchAll(/(?:href|src)="([^"]+)"/g)].map(match => decode(match[1])).filter(value => value.startsWith('/'));
assert.ok(references.length > 0, 'The demo page references no assets');
for (const reference of references) {
  assert.ok(reference.startsWith(`${demoBase}/`), `Demo asset escapes ${demoBase}/: ${reference}`);
  const file = join(demo, reference.slice(demoBase.length + 1).split('?')[0]);
  assert.ok(existsSync(file), `Demo asset is missing: ${reference}`);
}
assert.ok(existsSync(join(demo, 'index.html')), 'The demo has no entry page at demo/index.html');
// Only the Insights route is published: the rest of the console needs a control plane.
for (const route of ['applications', 'clusters', 'login', 'pipelines'])
  assert.ok(!existsSync(join(demo, route)) && !existsSync(join(demo, 'dashboard', route)), `The demo must not publish the console's ${route} route`);
const files = walk(demo).map(path => ({ name: relative(demo, path), bytes: statSync(path).size }));
const total = files.reduce((sum, file) => sum + file.bytes, 0);
assert.ok(total <= BUDGET.directoryTotal, `The demo directory is ${total} B; the budget is ${BUDGET.directoryTotal} B`);

// 2. The example library the demo opens: the repository examples and the service overview.
const catalog = JSON.parse(readFileSync(join(project, 'ui/packages/insights/src/repository-examples/catalog.json'), 'utf8'));
const widgets = new Map(catalog.flatMap(entry => entry.sample.dashboards).map(dashboard => [dashboard.id, dashboard.widgets.length]));
const exampleSource = readFileSync(join(project, 'ui/packages/insights/src/example.ts'), 'utf8');
const overview = exampleSource.match(/export const exampleDashboard: Dashboard = \{[\s\S]{0,200}?\bid: "([a-z][a-z0-9-]*)"/);
assert.ok(overview, 'example.ts no longer declares exampleDashboard with a literal id');
const library = new Set([overview[1], ...widgets.keys()]);

// 3. The landing chapter.
const landing = readFileSync(join(built, 'index.html'), 'utf8');
assert.match(landing, /<section id="dashboards" class="chart-showcase dashboard-demo/, 'Landing page is missing the #dashboards chapter');
const frame = landing.match(/<iframe id="dashboard-demo-frame"[^>]*\bdata-src="([^"]+)"[^>]*>/);
assert.ok(frame, 'Landing page is missing #dashboard-demo-frame with a data-src');
// The script loads the console when the chapter is near; markup that loads it would also load it without JavaScript.
assert.doesNotMatch(frame[0], /\ssrc="/, 'The demo frame must not load from the markup');
assert.match(landing, /data-demo-fallback>[^<]*<a href="\.\/demo\/dashboard\/insights\/\?example=1&amp;dashboard=/, 'The demo frame needs a plain link for browsers without JavaScript');
const links = [...landing.matchAll(/<a\b[^>]*\bdata-demo-dashboard="([^"]+)"[^>]*>/g)].map(match => {
  const attribute = (name) => decode(match[0].match(new RegExp(`\\b${name}="([^"]*)"`))?.[1] ?? '');
  return { id: match[1], href: attribute('href'), count: attribute('data-demo-widgets'), description: attribute('data-demo-description') };
});
assert.ok(links.length > 0, 'Landing page lists no demo dashboards');
for (const link of links) {
  assert.ok(library.has(link.id), `Landing page links a dashboard the demo does not have: ${link.id}`);
  assert.equal(link.href, `./demo/dashboard/insights/?example=1&dashboard=${link.id}`, `Demo link for ${link.id} must be its deep link`);
  assert.ok(link.description.length >= 20, `Demo link for ${link.id} needs a description`);
  if (link.count && widgets.has(link.id)) assert.equal(Number(link.count), widgets.get(link.id), `Landing page states ${link.count} widgets for ${link.id}; the example has ${widgets.get(link.id)}`);
}
const listed = new Set(links.map(link => link.id));
for (const id of library) assert.ok(listed.has(id), `Landing page does not list the example dashboard ${id}`);
assert.equal(decode(frame[1]), links[0].href, 'The demo frame must open the first listed dashboard');
// The chapter also opens the chart browser, and states how many chart types it shows.
assert.match(landing, /<a href="\.\/demo\/dashboard\/insights\/\?view=charts" data-demo-view="charts" data-demo-description="[^"]{20,}"/, 'Landing page needs a tab that opens the chart browser');
const chartTypes = (readFileSync(join(project, 'ui/packages/insights/src/chart-browser/chart-types.ts'), 'utf8').match(/^    group: "/gm) ?? []).length;
const statedCharts = landing.match(/<strong data-demo-charts>(\d+)<\/strong>/);
assert.ok(chartTypes > 0 && statedCharts && Number(statedCharts[1]) === chartTypes, `Landing page states ${statedCharts?.[1]} chart types; the chart browser has ${chartTypes}`);
const stated = landing.match(/<strong data-demo-count>(\d+)<\/strong>/);
assert.ok(stated && Number(stated[1]) === library.size, `Landing page states ${stated?.[1]} example dashboards; the demo has ${library.size}`);
assert.doesNotMatch(landing, /\b(?:thirty example dashboards|thirty-one chart types|all thirty dashboards)\b/i, 'Landing page prose contains stale dashboard or chart-type counts');
for (const asset of ['dashboard-demo.js', 'dashboard-demo.css']) assert.ok(existsSync(join(built, asset)), `Landing asset is missing: ${asset}`);

console.log(`Verified the public demo console (${files.length} files, ${total} B) and its ${library.size} dashboards on the landing page.`);
