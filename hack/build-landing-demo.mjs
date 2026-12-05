#!/usr/bin/env node
// Assemble the public demo console: the product's Insights app in example mode, as static files under <output>/demo/.
//
// The demo is the console's own build, not a copy of its charts. It opens the sample workspace (the repository examples
// and the service overview), answers every query from fixtures in the bundle, and calls no API. Only the Insights route
// is published: the rest of the console needs a control plane.
//
// Usage: node hack/build-landing-demo.mjs <pages-output-directory>
//   PAPRIKA_PAGES_BASE       the site's path prefix (default /paprika)
//   PAPRIKA_DEMO_SKIP_BUILD  reuse ui/out as it is (it must have been built with the same base path)
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { cpSync, existsSync, mkdirSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { dirname, join, relative, resolve, sep } from 'node:path';
import { fileURLToPath } from 'node:url';

const repo = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const outputArg = process.argv[2];
if (!outputArg) { console.error('Usage: node hack/build-landing-demo.mjs <pages-output-directory>'); process.exit(2); }
const output = resolve(outputArg);
assert.ok(existsSync(output), `Pages output directory does not exist: ${output}`);
const base = (process.env.PAPRIKA_PAGES_BASE ?? '/paprika').replace(/\/+$/, '');
assert.match(base, /^(\/[A-Za-z0-9._-]+)*$/, `PAPRIKA_PAGES_BASE must be a URL path: ${base}`);
const demoBase = `${base}/demo`;
const ui = join(repo, 'ui');
const exported = join(ui, 'out');

if (!process.env.PAPRIKA_DEMO_SKIP_BUILD) {
  // NEXT_PUBLIC_PAPRIKA_DEMO_HOME makes the Insights page open the sample workspace and send "Back to Paprika" to the site.
  const result = spawnSync('npm', ['run', 'build'], {
    cwd: ui,
    stdio: 'inherit',
    env: { ...process.env, PAPRIKA_BASE_PATH: demoBase, NEXT_PUBLIC_PAPRIKA_DEMO_HOME: `${base}/` },
  });
  assert.equal(result.status, 0, 'The console build for the public demo failed');
}

const insights = join(exported, 'dashboard', 'insights');
const page = join(insights, 'index.html');
assert.ok(existsSync(page), `The console export has no Insights page: ${page}`);
const source = readFileSync(page, 'utf8');
assert.ok(source.includes(`${demoBase}/_next/`), `ui/out was not built with base path ${demoBase}; build it without PAPRIKA_DEMO_SKIP_BUILD`);

const demo = join(output, 'demo');
rmSync(demo, { recursive: true, force: true });
mkdirSync(join(demo, 'dashboard'), { recursive: true });
const next = join(exported, '_next');
// Include the Insights entry chunks and the chunks they reference for lazy loading.
// Other routes are absent from this export, and their chunks count toward its size budget.
const queue = readdirSync(insights, { recursive: true, withFileTypes: true })
  .filter(entry => entry.isFile() && /\.(?:html|txt)$/.test(entry.name))
  .map(entry => join(entry.parentPath, entry.name));
const demoChunks = new Set();
for (const file of queue) {
  for (const chunk of readFileSync(file, 'utf8').match(/\bstatic\/chunks\/[\w.~-]+\.(?:js|css)\b/g) ?? []) {
    if (demoChunks.has(chunk)) continue;
    demoChunks.add(chunk);
    queue.push(join(next, chunk));
  }
}
assert.ok(demoChunks.size, 'No static chunks were found for the Insights demo');
cpSync(next, join(demo, '_next'), {
  recursive: true,
  filter: path => {
    const asset = relative(next, path).split(sep).join('/');
    return !asset.startsWith('static/chunks/') || demoChunks.has(asset);
  },
});
cpSync(insights, join(demo, 'dashboard', 'insights'), { recursive: true });
for (const file of ['favicon.ico', 'icon.png']) if (existsSync(join(exported, file))) cpSync(join(exported, file), join(demo, file));

// The console's API lives at its origin's root (/auth, /api), outside this site's prefix, and a static site has neither.
// So the page answers those requests itself and none of them leaves the browser: "no sign-in configured" for the
// /auth/config request the console makes when it starts, and "not available" for anything else. The sample workspace
// needs no API; this is the guard for a control that would otherwise send a visitor's dashboard to a path that is not ours.
const siteRoot = `${base}/`;
const DEMO_API_SHIM = `<script data-paprika-demo-shim>(()=>{const f=window.fetch,site=${JSON.stringify(siteRoot)};window.fetch=function(i){try{const u=new URL(typeof i==="string"?i:i instanceof URL?i.href:i.url,location.href);if(u.origin===location.origin&&!u.pathname.startsWith(site)){const j=(b,s)=>Promise.resolve(new Response(JSON.stringify(b),{status:s,headers:{"Content-Type":"application/json"}}));return u.pathname==="/auth/config"?j({oidc:{enabled:false},basic:{enabled:false},session:{refreshEnabled:false}},200):j({error:"This demo runs on sample data and has no server."},503)}}catch(e){}return f.apply(this,arguments)}})()</script>`;
// The demo opens dark unless the visitor has chosen otherwise (ui/src/features/insights/insights-theme.tsx). The
// console draws only once its scripts have loaded, so until then the page would show the application's light ground.
// This paints the dark page colour for that moment, and stops applying as soon as the console is on the page.
const DEMO_GROUND = `<script data-paprika-demo-ground>(()=>{let t=null;try{t=localStorage.getItem("paprika-insights-theme")}catch{}if(t==="dark"||(t!=="light"&&(t!=="system"||matchMedia("(prefers-color-scheme: dark)").matches))){const s=document.createElement("style");s.textContent="html:not(:has([data-insights-theme])),html:not(:has([data-insights-theme])) body{background:#10171b}";document.head.appendChild(s)}})()</script>`;
assert.equal(source.split('<head>').length, 2, 'The Insights page must have exactly one <head>');
// noindex: the demo is an application on sample data, not a page to rank beside the guides.
writeFileSync(join(demo, 'dashboard', 'insights', 'index.html'), source.replace('<head>', `<head><meta name="robots" content="noindex"/>${DEMO_API_SHIM}${DEMO_GROUND}`));

writeFileSync(join(demo, 'index.html'), `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="robots" content="noindex">
<title>Paprika Insights demo</title>
<meta http-equiv="refresh" content="0; url=./dashboard/insights/?example=1&amp;dashboard=example-paprika-storefront-service">
<link rel="canonical" href="./dashboard/insights/?example=1&amp;dashboard=example-paprika-storefront-service">
</head>
<body>
<p><a href="./dashboard/insights/?example=1&amp;dashboard=example-paprika-storefront-service">Open the Paprika Insights demo</a>. It runs in your browser on sample data.</p>
</body>
</html>
`);
console.log(`Assembled the public demo console at ${demo} (base ${demoBase})`);
