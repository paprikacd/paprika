#!/usr/bin/env node
// Usage: node hack/verify-landing-demo.mjs <built-directory>
// Checks the public demo console at <built-directory>/demo and the pages that open it.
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

// 3. The Insights demo page, which lists the whole library, and the counts on the front page.
const landing = readFileSync(join(built, 'index.html'), 'utf8');
const insights = readFileSync(join(built, 'insights.html'), 'utf8');
assert.match(landing, /<a [^>]*class="[^"]*pl-btn-primary" href="\.\/insights\.html"[^>]*>/, 'The front page must open the Insights demo');
assert.match(landing, /<span class="pl-anchor" id="dashboards">/, 'Older links to #dashboards must still land on Insights');
const links = [...insights.matchAll(/<a\b[^>]*\bdata-demo-dashboard="([^"]+)"[^>]*>/g)].map(match => {
  const attribute = (name) => decode(match[0].match(new RegExp(`\\b${name}="([^"]*)"`))?.[1] ?? '');
  return { id: match[1], href: attribute('href'), count: attribute('data-demo-widgets'), description: attribute('title') };
});
assert.ok(links.length > 0, 'The Insights demo page lists no dashboards');
for (const link of links) {
  assert.ok(library.has(link.id), `The Insights demo page links a dashboard the demo does not have: ${link.id}`);
  assert.equal(link.href, `./demo/dashboard/insights/?example=1&dashboard=${link.id}`, `Demo link for ${link.id} must be its deep link`);
  assert.ok(link.description.length >= 20, `Demo link for ${link.id} needs a description`);
  if (link.count && widgets.has(link.id)) assert.equal(Number(link.count), widgets.get(link.id), `The Insights demo page states ${link.count} widgets for ${link.id}; the example has ${widgets.get(link.id)}`);
}
const listed = new Set(links.map(link => link.id));
assert.equal(listed.size, links.length, 'The Insights demo page lists a dashboard twice');
for (const id of library) assert.ok(listed.has(id), `The Insights demo page does not list the example dashboard ${id}`);
assert.match(insights, /<a [^>]*class="[^"]+" href="\.\/demo\/dashboard\/insights\/\?view=charts" data-demo-view="charts">/, 'The Insights demo page needs a link to the chart browser');
const chartTypes = (readFileSync(join(project, 'ui/packages/insights/src/chart-browser/chart-types.ts'), 'utf8').match(/^    group: "/gm) ?? []).length;
const stated = (page, attribute) => Number(page.match(new RegExp(`<(?:strong|span) ${attribute}>(\\d+)<`))?.[1]);
assert.ok(chartTypes > 0);
assert.equal(stated(insights, 'data-demo-charts'), chartTypes, 'The Insights demo page states the wrong number of chart types');
assert.equal(stated(insights, 'data-demo-count'), library.size, 'The Insights demo page states the wrong number of dashboards');
assert.equal(stated(landing, 'data-dashboard-count'), library.size, 'The front page states the wrong number of dashboards');
// The six dashboards that run on the page itself, and the one it opens with.
const onPage = [...insights.matchAll(/data-board="[a-z]+" data-dashboard="([^"]+)"/g)].map((match) => match[1]);
assert.ok(onPage.length >= 6, 'The Insights demo page shows too few dashboards');
for (const id of onPage) assert.ok(library.has(id), `The Insights demo page shows a dashboard the library does not have: ${id}`);
assert.ok(insights.includes(`dashboard=${onPage[0]}" data-board-open`), 'The demo link must open the dashboard that shows first');
for (const asset of ['insights.js', 'insights.css']) assert.ok(existsSync(join(built, 'line', asset)), `Landing asset is missing: line/${asset}`);

console.log(`Verified the public demo console (${files.length} files, ${total} B) and its ${library.size} dashboards.`);
