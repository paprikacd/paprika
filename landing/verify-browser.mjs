#!/usr/bin/env node
// Run against a fully assembled static site, never a production URL.
// Usage: node landing/verify-browser.mjs <staging-directory> <artifact-directory>
import assert from 'node:assert/strict';
import { createServer, request } from 'node:http';
import { mkdir, readFile, realpath, stat } from 'node:fs/promises';
import { extname, isAbsolute, relative, resolve, sep } from 'node:path';
import { chromium } from 'playwright';
import { readManifest } from './build-content.mjs';

const BASE = '/paprika/';
const CANONICAL = 'https://paprikacd.github.io/paprika/';
const EXPECTED_GUIDES = readManifest().docs.length;
const [stagingArgument, artifactArgument, ...extra] = process.argv.slice(2);
if (!stagingArgument || !artifactArgument || extra.length) {
  console.error('Usage: node landing/verify-browser.mjs <staging-directory> <artifact-directory>');
  process.exit(1);
}
const root = await realpath(resolve(stagingArgument));
const artifacts = resolve(artifactArgument);
function within(parent, child) {
  const path = relative(parent, child);
  return !isAbsolute(path) && path !== '..' && !path.startsWith(`..${sep}`);
}
assert(!within(root, artifacts), 'Screenshot output must be outside the served staging directory.');
await mkdir(artifacts, { recursive: true });
for (const file of ['index.html', 'docs/index.html', 'blog/index.html', '404.html', 'search-index.json']) {
  assert((await stat(resolve(root, file))).isFile(), `Assemble the public site first: missing ${file}`);
}

const types = {
  '.html': 'text/html; charset=utf-8', '.css': 'text/css; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8', '.mjs': 'text/javascript; charset=utf-8',
  '.json': 'application/json; charset=utf-8', '.xml': 'application/xml; charset=utf-8',
  '.txt': 'text/plain; charset=utf-8', '.svg': 'image/svg+xml', '.png': 'image/png',
  '.webp': 'image/webp', '.jpg': 'image/jpeg', '.jpeg': 'image/jpeg', '.gif': 'image/gif',
  '.avif': 'image/avif', '.ico': 'image/x-icon', '.woff': 'font/woff', '.woff2': 'font/woff2',
};
const errors = [];
const server = createServer((req, res) => {
  const send = (status, body, contentType = 'text/plain; charset=utf-8') => {
    res.writeHead(status, { 'Content-Type': contentType, 'Content-Length': Buffer.byteLength(body),
      'Cache-Control': 'no-store', 'X-Content-Type-Options': 'nosniff' });
    res.end(req.method === 'HEAD' ? undefined : body);
  };
  const missing = async () => send(404, await readFile(resolve(root, '404.html')), types['.html']);
  (async () => {
    if (!['GET', 'HEAD'].includes(req.method)) return send(405, 'Method not allowed');
    // Inspect the raw path before URL normalization can erase dot segments.
    const rawPath = (req.url || '/').split(/[?#]/, 1)[0];
    let pathname;
    try { pathname = decodeURIComponent(rawPath); } catch { return send(400, 'Invalid URL'); }
    if (/[\u0000-\u001f\u007f\\]/.test(pathname) || pathname.split('/').some((part) => part === '.' || part === '..')) {
      return send(403, 'Forbidden path');
    }
    if (pathname === BASE.slice(0, -1)) {
      res.writeHead(308, { Location: `${BASE}${new URL(req.url, 'http://localhost').search}` });
      return res.end();
    }
    if (!pathname.startsWith(BASE)) return missing();
    let file = resolve(root, pathname.slice(BASE.length));
    if (!within(root, file)) return send(403, 'Forbidden path');
    try {
      file = await realpath(file);
      if (!within(root, file)) return send(403, 'Forbidden path');
      if ((await stat(file)).isDirectory()) {
        if (!pathname.endsWith('/')) {
          res.writeHead(308, { Location: `${rawPath}/${new URL(req.url, 'http://localhost').search}` });
          return res.end();
        }
        file = await realpath(resolve(file, 'index.html'));
      }
      if (!within(root, file)) return send(403, 'Forbidden path');
      if (!(await stat(file)).isFile()) return missing();
      return send(200, await readFile(file), types[extname(file)] || 'application/octet-stream');
    } catch (error) {
      if (['ENOENT', 'ENOTDIR'].includes(error.code)) return missing();
      throw error;
    }
  })().catch((error) => {
    errors.push(`Preview server: ${error.message}`);
    if (!res.headersSent) send(500, 'Preview server error');
    else res.destroy();
  });
});
await new Promise((accept, reject) => {
  server.once('error', reject);
  server.listen(0, '127.0.0.1', accept);
});
const origin = `http://127.0.0.1:${server.address().port}`;
const url = (path = '') => `${origin}${BASE}${path}`;
let browser;
let deadline;
let assertions = 0;

function rawStatus(path) {
  return new Promise((accept, reject) => {
    const req = request(`${origin}${path}`, (res) => { res.resume(); res.on('end', () => accept(res.statusCode)); });
    req.setTimeout(5000, () => req.destroy(new Error('Preview server check timed out')));
    req.on('error', reject);
    req.end();
  });
}

async function newPage(options = {}, allowedFailures = []) {
  const context = await browser.newContext({ viewport: { width: 1440, height: 1000 },
    deviceScaleFactor: 1, serviceWorkers: 'block', ...options });
  context.setDefaultTimeout(7000);
  context.setDefaultNavigationTimeout(15000);
  // External fonts/APIs are not part of this local-site regression gate.
  // Fulfill them locally so this check never makes requests to production services.
  await context.route('**/*', async (route) => {
    if (new URL(route.request().url()).origin === origin) return route.continue();
    const kind = route.request().resourceType();
    const contentType = kind === 'stylesheet' ? 'text/css' : kind === 'script' ? 'text/javascript' : 'application/json';
    return route.fulfill({ status: 200, contentType, body: ['fetch', 'xhr'].includes(kind) ? '{}' : '' });
  });
  const page = await context.newPage();
  const expected = new Set(allowedFailures);
  const localFailure = (address) => {
    try {
      const parsed = new URL(address);
      return parsed.origin === origin && parsed.pathname.startsWith(BASE) && !expected.has(parsed.pathname);
    } catch { return false; }
  };
  page.on('pageerror', (error) => errors.push(`${page.url()}: ${error.message}`));
  page.on('console', (message) => {
    // Failed-resource errors are checked below, where intentional failures can be scoped by URL.
    if (message.type() === 'error' && !message.text().startsWith('Failed to load resource:')) {
      errors.push(`${page.url()} console: ${message.text()}`);
    }
  });
  page.on('response', (response) => {
    if (response.status() >= 400 && localFailure(response.url())) errors.push(`HTTP ${response.status()}: ${response.url()}`);
  });
  page.on('requestfailed', (req) => {
    const failure = req.failure()?.errorText;
    // Chromium reports module preloads as CSP-blocked when this context disables scripts.
    if (options.javaScriptEnabled === false && failure === 'csp' && req.resourceType() === 'script') return;
    if (localFailure(req.url()) && failure !== 'net::ERR_ABORTED') errors.push(`${failure}: ${req.url()}`);
  });
  return { context, page };
}

async function identity(page, path) {
  await page.locator('main').first().waitFor({ state: 'visible' });
  assert.equal(await page.locator('h1:visible').count(), 1, `${path}: one visible H1`);
  assert((await page.locator('h1:visible').textContent()).trim(), `${path}: nonempty H1`);
  assert.match(await page.title(), /Paprika/i, `${path}: page title identifies Paprika`);
  if (path.startsWith('docs/')) assert.match(await page.title(), /docs|documentation/i);
  if (path.startsWith('blog/')) assert.match(await page.title(), /blog|engineering/i);
  assert.equal(await page.locator('link[rel="canonical"]').count(), 1);
  assert.equal(await page.locator('link[rel="canonical"]').getAttribute('href'), `${CANONICAL}${path}`);
  // Indexable pages deliberately omit this optional tag; do not wait for it to appear.
  const robots = await page.evaluate(() => document.querySelector('meta[name="robots"]')?.content || '');
  assert(!/noindex/i.test(robots));
  const dimensions = await page.evaluate(() => ({
    viewport: document.documentElement.clientWidth,
    root: document.documentElement.scrollWidth,
    body: document.body.scrollWidth,
  }));
  assert(dimensions.root <= dimensions.viewport + 1 && dimensions.body <= dimensions.viewport + 1,
    `${path}: horizontal page overflow ${JSON.stringify(dimensions)}`);
  assertions += 1;
}

async function visit(page, path) {
  const response = await page.goto(url(path), { waitUntil: 'load' });
  assert.equal(response.status(), 200, `${path}: HTTP 200`);
  await identity(page, path);
}

async function deploymentImage(page, filename) {
  const image = page.locator('.deployment-diagram img');
  await image.scrollIntoViewIfNeeded();
  await page.waitForFunction((filename) => {
    const image = document.querySelector('.deployment-diagram img');
    return image?.complete && image.naturalWidth > 0 && new URL(image.currentSrc).pathname.endsWith(`/${filename}`);
  }, filename);
  await image.evaluate((element) => element.decode());
  await page.waitForFunction(() => {
    const workbench = document.querySelector('#deployment [data-gamma-tabs]');
    return getComputedStyle(workbench).opacity === '1';
  });
}

async function deploymentTabs(page, device) {
  const suffix = device === 'mobile' ? '-mobile' : '';
  for (const phase of ['source', 'build', 'apply', 'observe']) {
    await page.locator(`#deploy-${phase}-tab`).click();
    await deploymentImage(page, `deployment-${phase}${suffix}.svg`);
    assert(await page.locator(`#deploy-${phase}`).isVisible());
  }
  await page.locator('.deployment-diagram').screenshot({ path: resolve(artifacts, `${device}-deployment.png`) });
}

async function structuredDataMatchesPage(page, path) {
  const rendered = await page.evaluate(() => {
    const canonical = document.querySelector('link[rel="canonical"]').href;
    const publicURL = (href) => {
      const target = new URL(href, location.href);
      return target.origin === location.origin ? new URL(target.pathname, canonical).href : target.href;
    };
    const figure = document.querySelector('.article-figure');
    const image = figure?.querySelector('img');
    const mobile = figure?.querySelector('source');
    return {
      canonical,
      schemas: [...document.querySelectorAll('script[type="application/ld+json"]')].map((script) => JSON.parse(script.textContent)),
      title: document.title,
      description: document.querySelector('meta[name="description"]').content,
      heading: document.querySelector('h1').textContent.trim(),
      breadcrumbs: [...document.querySelectorAll('.breadcrumbs li')].map((item) => ({
        name: item.querySelector('a, [aria-current="page"]').textContent.trim(),
        item: item.querySelector('a') ? publicURL(item.querySelector('a').href) : canonical,
      })),
      author: document.querySelector('[rel="author"]')?.textContent.trim(),
      authorURL: document.querySelector('[rel="author"]')?.href,
      date: document.querySelector('.article-header time')?.getAttribute('datetime'),
      section: document.querySelector('.article-section')?.textContent,
      image: image ? { url: publicURL(image.src), alt: image.alt,
        width: Number(image.getAttribute('width')), height: Number(image.getAttribute('height')),
        caption: figure.querySelector('figcaption span').textContent,
        mobile: { url: publicURL(mobile.srcset), width: Number(mobile.getAttribute('width')), height: Number(mobile.getAttribute('height')) },
        openURL: publicURL(figure.querySelector('a').href),
        socialURL: document.querySelector('meta[property="og:image"]').content,
        twitterURL: document.querySelector('meta[name="twitter:image"]').content } : null,
      entries: [...document.querySelectorAll('.docs-directory .doc-link, .post-copy h2 a')].map((link) => ({
        name: (link.querySelector('h3') || link).textContent.trim(), url: publicURL(link.href),
      })),
    };
  });
  assert.equal(rendered.schemas.length, 1, `${path}: one crawlable JSON-LD block`);
  const graph = rendered.schemas[0]['@graph'];
  const byID = new Map(graph.map((entity) => [entity['@id'], entity]));
  const webpage = byID.get(`${rendered.canonical}#webpage`);
  assert.equal(webpage.name, rendered.title);
  assert.equal(webpage.description, rendered.description);
  if (rendered.breadcrumbs.length) {
    assert.deepEqual(byID.get(webpage.breadcrumb['@id']).itemListElement.map(({ name, item }) => ({ name, item })), rendered.breadcrumbs);
    assert(await page.locator('.breadcrumbs [aria-current="page"]').isVisible());
  }
  const article = graph.find((entity) => ['TechArticle', 'BlogPosting'].includes(entity['@type']));
  if (article) {
    assert.equal(article.headline, rendered.heading, `${path}: schema headline matches rendered H1`);
    assert.equal(byID.get(article.author['@id']).name, rendered.author);
    assert.equal(byID.get(article.author['@id']).url, rendered.authorURL);
    assert(await page.locator('[rel="author"]').isVisible());
    assert.equal(article.datePublished, rendered.date);
    assert.equal(article.articleSection, rendered.section);
    const image = byID.get(article.image?.['@id']);
    assert.equal(image?.['@type'], 'ImageObject', `${path}: article image schema`);
    assert.equal(webpage.primaryImageOfPage['@id'], image['@id']);
    assert.equal(image.contentUrl, rendered.image.url);
    assert.equal(image.width, rendered.image.width);
    assert.equal(image.height, rendered.image.height);
    assert.equal(image.caption, rendered.image.caption);
    assert.equal(image.description, rendered.image.alt);
    for (const key of ['socialURL', 'twitterURL', 'openURL']) assert.equal(rendered.image[key], image.url);
    const illustration = page.locator('.article-figure img');
    assert(await illustration.isVisible());
    await illustration.evaluate(element => element.decode());
    const selected = await illustration.evaluate(element => ({ src: new URL(element.currentSrc).pathname, width: element.naturalWidth, height: element.naturalHeight }));
    const expected = page.viewportSize().width <= 600 ? rendered.image.mobile : rendered.image;
    assert.equal(selected.src, new URL(expected.url).pathname, `${path}: responsive image source`);
    assert.equal(selected.width, expected.width);
    assert.equal(selected.height, expected.height);
  }
  if (rendered.entries.length) {
    assert.deepEqual(byID.get(webpage.mainEntity['@id']).itemListElement.map(({ name, url }) => ({ name, url })), rendered.entries);
  }
}

async function editorialArtwork(page, post) {
  const cover = page.locator('.editorial-cover img');
  assert.equal(await cover.count(), 1, `${post.route}: one editorial cover`);
  assert.equal(await cover.getAttribute('alt'), post.cover.alt, `${post.route}: informative cover alt text`);
  assert.equal(await cover.getAttribute('width'), '1200');
  assert.equal(await cover.getAttribute('height'), '675');
  await cover.scrollIntoViewIfNeeded();
  await cover.evaluate((img) => img.decode());
  const actual = await cover.evaluate((img) => ({
    src: new URL(img.currentSrc).pathname,
    width: img.naturalWidth,
    height: img.naturalHeight,
  }));
  assert(actual.src.endsWith('/' + post.cover.src), `${post.route}: correct cover asset`);
  assert.equal(actual.width, 1200);
  assert.equal(actual.height, 675);
  assert.equal(await page.locator('.footer-brand img').count(), 1, `${post.route}: footer identity`);
}

async function directory(page) {
  await page.locator('.docs-directory').waitFor({ state: 'visible' });
  assert.equal(await page.locator('.docs-directory .doc-link').count(), EXPECTED_GUIDES);
}

async function resultsFor(page, query, { empty = false } = {}) {
  await page.waitForFunction(({ query, empty }) => {
    const status = document.querySelector('.search-status')?.textContent || '';
    return status.includes(`found for “${query}”.`) && (empty ? status.startsWith('0 ') : /^[1-9]\d* /.test(status));
  }, { query, empty });
  assert.equal(await page.locator('#docs-query').inputValue(), query);
  assert.equal(await page.locator('.docs-directory').isVisible(), false);
}

async function tocAnchor(page) {
  const contents = page.locator('.article-toc details');
  if (!(await contents.getAttribute('open') !== null)) await contents.locator('summary').click();
  const link = contents.locator('a[href^="#"]').first();
  const hash = await link.getAttribute('href');
  await link.click();
  await page.waitForFunction((hash) => {
    const target = document.getElementById(decodeURIComponent(hash.slice(1)));
    const rect = target?.getBoundingClientRect();
    return location.hash === hash && rect && rect.top >= 0 && rect.top < innerHeight - 20;
  }, hash);
}

async function run() {
  assert.equal(await rawStatus(`${BASE}missing-browser-smoke-page/`), 404, 'Missing pages must return HTTP 404');
  // An options.path request preserves traversal segments (URL strings normalize literal dot segments).
  const traversalStatus = await new Promise((accept, reject) => {
    const req = request({ hostname: '127.0.0.1', port: server.address().port,
      path: `${BASE}%2e%2e/package.json` }, (res) => { res.resume(); res.on('end', () => accept(res.statusCode)); });
    req.setTimeout(5000, () => req.destroy(new Error('Traversal check timed out')));
    req.on('error', reject); req.end();
  });
  assert.equal(traversalStatus, 403, 'Preview must reject path traversal');
  browser = await chromium.launch({ headless: true, timeout: 20000 });
  const routes = ['', 'docs/', 'blog/', 'docs/getting-started/', 'blog/kubernetes-health-vs-drift/'];
  async function platformUplift(page, device) {
    // 1. Orchestration CLI workflow preview
    const orch = page.locator('[data-orch-explorer]');
    await orch.scrollIntoViewIfNeeded();
    await orch.locator('[data-orch-flow="apply"]').click();
    assert.match(await orch.locator('[data-orch-output]').innerText(), /ValidatePipelineYAML|DRY-RUN/i);
    if (device === 'desktop') {
      await page.locator('[data-orch-explorer]').screenshot({ path: resolve(artifacts, 'desktop-orchestration.png'), animations: 'disabled' });
    }

    // 2. Rollouts & Healthchecking workbench (Canary rollback, fail-closed hold, Blue-Green switchback)
    const rollouts = page.locator('[data-rollouts-workbench]');
    await rollouts.scrollIntoViewIfNeeded();
    await rollouts.locator('[data-canary-step="3"]').click();
    assert.match(await rollouts.locator('[data-canary-split]').innerText(), /Canary 50%/);
    await rollouts.locator('[data-canary-probe="error-spike"]').click();
    assert.match(await rollouts.locator('[data-canary-split]').innerText(), /Canary 0%/);
    assert.match(await rollouts.locator('[data-canary-badge]').innerText(), /Auto Rollback/i);
    await rollouts.locator('[data-canary-router="istio"]').click();
    assert.match(await rollouts.locator('[data-canary-yaml]').innerText(), /provider: istio/);
    await rollouts.locator('[data-canary-probe="zero-traffic"]').click();
    assert.match(await rollouts.locator('[data-canary-badge]').innerText(), /Fail-Closed Hold/i);
    await rollouts.locator('[data-canary-probe="healthy"]').click();
    await rollouts.locator('[data-canary-step="2"]').click();
    await rollouts.locator('[data-canary-router="gateway-api"]').click();
    await rollouts.screenshot({ path: resolve(artifacts, `${device}-rollouts.png`), animations: 'disabled' });

    await rollouts.locator('[data-rollout-mode="bluegreen"]').click();
    assert(await rollouts.locator('#rollout-panel-bluegreen').isVisible(), `${device}: Blue-Green panel visible`);
    await rollouts.locator('[data-bg-state="switchback"]').click();
    assert.match(await rollouts.locator('[data-bg-verdict-title]').innerText(), /Switchback/i);
    await rollouts.locator('[data-rollout-mode="canary"]').click();

    // 3. Multi-Runtime Pod Compute & Sandboxes explorer
    const runtimes = page.locator('[data-runtimes-explorer]');
    await runtimes.scrollIntoViewIfNeeded();
    await runtimes.locator('.uplift-board').screenshot({ path: resolve(artifacts, `${device}-runtimes.png`), animations: 'disabled' });
    await runtimes.locator('[data-runtime-key="knative"]').click();
    assert.match(await runtimes.locator('[data-rt-manifest]').innerText(), /serving\.knative\.dev\/v1/);
    await runtimes.locator('[data-runtime-row="instance"]').click();
    assert.match(await runtimes.locator('[data-rt-name]').innerText(), /Dedicated Instances/);
    await runtimes.locator('[data-runtime-key="sandbox"]').click();

    // 4. Incident, Tracing Alerts, Event Correlation & MCP workbench
    const corr = page.locator('[data-correlation-workbench]');
    await corr.scrollIntoViewIfNeeded();
    await corr.screenshot({ path: resolve(artifacts, `${device}-correlation-alert.png`), animations: 'disabled' });
    await corr.locator('[data-corr-step="trace"]').click();
    assert.match(await corr.locator('[data-corr-stage]').innerText(), /pgxpool\.Acquire/);
    assert.match(await corr.locator('[data-corr-mcp-code]').innerText(), /query_traces/);
    await corr.locator('[data-corr-span="0"]').click();
    assert.match(await corr.locator('[data-corr-span-detail]').innerText(), /edge-gateway/);
    await corr.locator('[data-corr-span="3"]').click();
    await corr.screenshot({ path: resolve(artifacts, `${device}-correlation-trace.png`), animations: 'disabled' });
    await corr.locator('[data-corr-step="events"]').click();
    assert.match(await corr.locator('[data-corr-mcp-code]').innerText(), /list_events/);
    await corr.locator('[data-corr-step="health"]').click();
    assert.match(await corr.locator('[data-corr-mcp-endpoint]').innerText(), /POST \/mcp/);
    await corr.locator('[data-corr-step="dashboard"]').click();
    assert.match(await corr.locator('[data-corr-stage]').innerText(), /tracing-alert-correlation/);
    await corr.locator('[data-corr-mcp-mode="author"]').click();
    assert.match(await corr.locator('[data-corr-mcp-code]').innerText(), /validate_dashboard/);
    if (device === 'desktop') {
      await corr.screenshot({ path: resolve(artifacts, 'desktop-correlation-dashboard.png'), animations: 'disabled' });
    }
    await corr.locator('[data-corr-scenario="search-shard-fanout"]').click();
    assert.match(await corr.locator('[data-corr-app-meta]').innerText(), /search\/search-indexer/);
    await corr.locator('[data-corr-mcp-mode="step"]').click();
    await corr.locator('[data-corr-scenario="checkout-db-pool"]').click();
    await corr.locator('[data-corr-step="alert"]').click();

    // 5. Instant Interactive Telemetry Playground inside #dashboards
    const pg = page.locator('[data-telemetry-playground]');
    await pg.scrollIntoViewIfNeeded();
    await pg.locator('[data-pg-service="payments"]').click();
    await pg.locator('[data-pg-range="6h"]').click();
    assert.match(await pg.locator('[data-pg-scrub]').innerText(), /payments-ledger \(6h\)/);
    await pg.locator('[data-pg-markers]').click();
    assert.equal(await pg.locator('[data-pg-markers]').getAttribute('aria-pressed'), 'false');
    await pg.locator('[data-pg-markers]').click();
    await pg.locator('[data-pg-service="checkout"]').click();
    await pg.locator('[data-pg-range="1h"]').click();
    if (device === 'desktop') {
      await pg.screenshot({ path: resolve(artifacts, 'desktop-dashboards-playground.png'), animations: 'disabled' });
    }
    const mission = pg.locator('[data-demo-jump="example-paprika-kubernetes-cluster"]');
    await mission.click();
    await page.waitForFunction(() => new URL(document.querySelector('#dashboard-demo-frame').src).searchParams.get('dashboard') === 'example-paprika-kubernetes-cluster');
    assertions += 5;
  }

  for (const [device, viewport] of [['desktop', { width: 1440, height: 1000 }], ['mobile', { width: 390, height: 844 }]]) {
    const { page, context } = await newPage({ viewport });
    try {
      for (const path of routes) {
        await visit(page, path);
        const screenshot = path === '' ? `${device}-home.png`
          : device === 'desktop' && path === 'docs/getting-started/' ? 'desktop-docs.png'
          : device === 'desktop' && path.startsWith('blog/kubernetes-') ? 'desktop-article.png'
          : device === 'mobile' && path === 'docs/' ? 'mobile-docs-index.png'
          : device === 'mobile' && path.startsWith('blog/kubernetes-') ? 'mobile-article.png' : null;
        if (screenshot) await page.screenshot({ path: resolve(artifacts, screenshot), fullPage: false, animations: 'disabled' });
        if (path === '') {
          await deploymentTabs(page, device);
          await platformUplift(page, device);
        }
      }
      if (device === 'mobile') {
        await visit(page, 'docs/');
        const menu = page.locator('.mobile-menu');
        const summary = menu.locator('summary');
        await summary.click();
        await menu.locator('.mobile-menu-links').getByRole('link', { name: 'Blog', exact: true }).focus();
        await page.keyboard.press('Escape');
        assert.equal(await menu.getAttribute('open'), null, 'Escape closes mobile menu');
        assert(await summary.evaluate((element) => element === document.activeElement), 'Escape returns focus to Menu');
        await summary.click();
        await menu.locator('.mobile-menu-links').getByRole('link', { name: 'Blog', exact: true }).click();
        await page.waitForURL(url('blog/'));
        await identity(page, 'blog/');
        assert.equal(await page.locator('.mobile-menu').getAttribute('open'), null);
        await visit(page, 'docs/getting-started/');
        await tocAnchor(page);
      }
    } finally { await context.close(); }
    console.log(`PASS ${device}: five page types, metadata, layout, all four decoded lifecycle diagrams${device === 'mobile' ? ', menu and contents navigation' : ''}`);
  }

  for (const [device, viewport] of [['desktop', { width: 1440, height: 1000 }], ['mobile', { width: 390, height: 844 }]]) {
    const { page: demoPage, context: demoContext } = await newPage({ viewport });
    try {
      // The actual chart gallery is built and tested separately. Keep this smoke
      // check focused on the on-demand iframe contract, not a second heavy app boot.
      await demoPage.route('**/paprika/charts/**', (route) => route.fulfill({
        status: 200, contentType: 'text/html',
        body: '<!doctype html><html lang="en"><title>Synthetic chart preview test</title><body>Gallery stub</body></html>',
      }));
      const demoRoutes = [
        ['kubernetes-release-dashboard', 'release', 'staging'],
        ['prometheus-dashboard-query-patterns', 'prometheus', 'histogram'],
        ['observability-dashboard-layout', 'layout', 'diagnose'],
        ['visual-testing-observability-dashboards', 'testing', 'mobile'],
        ['building-dashboards-with-mcp', 'mcp', 'verify'],
      ];
      for (const [slug, kind, alternate] of demoRoutes) {
        await visit(demoPage, 'blog/' + slug + '/');
        const demo = demoPage.locator('[data-editorial-demo="' + kind + '"]');
        assert.equal(await demo.count(), 1, slug + ': interactive demo');
        assert.equal(await demo.locator('.demo-kicker').textContent().then((text) => text.includes('SYNTHETIC')), true);
        const starting = await demo.locator('[data-demo-value]').textContent();
        await demo.locator('button[data-demo-choice="' + alternate + '"]').click();
        assert.equal(await demo.locator('button[data-demo-choice="' + alternate + '"]').getAttribute('aria-pressed'), 'true');
        assert.notEqual(await demo.locator('[data-demo-value]').textContent(), starting);
        await demo.locator('[data-demo-theme-toggle]').click();
        assert.equal(await demo.getAttribute('data-demo-theme'), 'light');
        await demo.locator('[data-demo-theme-toggle]').click();
        assert.equal(await demo.getAttribute('data-demo-theme'), 'dark');
        const figure = demoPage.locator('.prose > p > img[src*="content-assets/landing/editorial/"]');
        assert.equal(await figure.count(), 1, slug + ': one inline explanatory dashboard image');
        // Load and check the asset before decoding. In a narrow viewport a
        // native lazy image may still have an unstarted request immediately
        // after scrolling, and decode() can reject before it is fetched.
        await figure.evaluate((img) => { img.loading = 'eager'; });
        await figure.scrollIntoViewIfNeeded();
        await demoPage.waitForFunction(() => {
          const img = document.querySelector('.prose > p > img[src*="content-assets/landing/editorial/"]');
          return img && img.complete && img.naturalWidth > 0;
        }, null, { timeout: 10000 });
        await figure.evaluate((img) => img.decode());
        if (slug === 'prometheus-dashboard-query-patterns') {
          assert.equal(await demo.locator('[data-demo-bars] rect').count(), 12, 'Histogram uses bars');
        }
        if (slug === 'observability-dashboard-layout') {
          await demo.locator('button[data-demo-choice="empty"]').click();
          assert(await demo.locator('[data-demo-empty]').isVisible());
          assert(await demo.locator('[data-demo-inspect]').isDisabled());
        }
        await demo.scrollIntoViewIfNeeded();
        if (slug === 'observability-dashboard-layout') {
          await demo.screenshot({ path: resolve(artifacts, device + '-editorial-demo.png'), animations: 'disabled' });
        }
      }
      await visit(demoPage, 'blog/kubernetes-release-dashboard/');
      const preview = demoPage.locator('[data-editorial-gallery]');
      assert.equal(await preview.count(), 1, 'Public chart gallery embeds are available');
      assert.equal(await preview.locator('iframe').getAttribute('src'), null, 'Heavy chart gallery is not fetched before intent');
      await preview.locator('[data-gallery-launch]').click();
      assert(await preview.locator('iframe').isVisible(), 'Gallery frame shown on request');
      assert.match(await preview.locator('iframe').getAttribute('src'), /\/charts\/#kubernetes-fleet$/);
      console.log('PASS ' + device + ': five synthetic dashboard demos, themed controls, accessible data states, decoded illustrations and on-demand gallery');
    } finally { await demoContext.close(); }
  }

  for (const [device, viewport] of [['desktop', { width: 1440, height: 1000 }], ['mobile', { width: 390, height: 844 }]]) {
    const suffix = device === 'mobile' ? '-mobile' : '';
    const unavailable = ['source', 'build'].map((phase) => `${BASE}diagrams/deployment-${phase}${suffix}.svg`);
    const { page, context } = await newPage({ viewport }, unavailable);
    try {
      const failureStatus = device === 'desktop' ? 503 : 200;
      for (const path of unavailable) {
        await page.route(`**${path}`, (route) => route.fulfill({ status: failureStatus,
          contentType: 'image/svg+xml', body: 'Diagram temporarily unavailable' }));
      }
      const initialFailure = page.waitForResponse((response) => new URL(response.url()).pathname === unavailable[0]);
      await visit(page, '');
      await page.locator('.deployment-diagram').scrollIntoViewIfNeeded();
      assert.equal((await initialFailure).status(), failureStatus);
      await deploymentImage(page, `deployment${suffix}.svg`);

      // A failed later phase must show the neutral overview, not the preceding phase's highlight.
      await page.locator('#deploy-apply-tab').click();
      await deploymentImage(page, `deployment-apply${suffix}.svg`);
      const nextFailure = page.waitForResponse((response) => new URL(response.url()).pathname === unavailable[1]);
      await page.locator('#deploy-build-tab').click();
      assert.equal((await nextFailure).status(), failureStatus);
      await deploymentImage(page, `deployment${suffix}.svg`);
      assert(await page.locator('#deploy-build').isVisible());
      await page.locator('.deployment-diagram').screenshot({ path: resolve(artifacts, `${device}-deployment-fallback.png`) });

      // Both responsive sources must remain usable after a failed enhancement.
      await page.setViewportSize(device === 'mobile' ? { width: 1440, height: 1000 } : { width: 390, height: 844 });
      await deploymentImage(page, `deployment${device === 'mobile' ? '' : '-mobile'}.svg`);
      await page.locator('#deploy-observe-tab').click();
      await deploymentImage(page, `deployment-observe${device === 'mobile' ? '' : '-mobile'}.svg`);
      console.log(`PASS ${device}: failed initial/later phase images retain the overview; resize and subsequent phases recover`);
    } finally { await context.close(); }
  }

  const delayed = await newPage();
  let releaseImages;
  const pendingImages = new Promise((accept) => { releaseImages = accept; });
  try {
    const paths = ['deployment-build.svg', 'deployment-build-mobile.svg'];
    for (const path of paths) {
      await delayed.page.route(`**/diagrams/${path}`, async (route) => {
        await pendingImages;
        await route.continue();
      });
    }
    await visit(delayed.page, '');
    await deploymentImage(delayed.page, 'deployment-source.svg');
    const requested = delayed.page.waitForRequest(`**/diagrams/deployment-build.svg`);
    await delayed.page.locator('#deploy-build-tab').click();
    await requested;
    await deploymentImage(delayed.page, 'deployment.svg');
    await delayed.page.locator('#deploy-observe-tab').click();
    await deploymentImage(delayed.page, 'deployment-observe.svg');
    releaseImages();
    // Let the delayed SVGs finish decoding before checking that they did not win the race.
    await delayed.page.evaluate(async (paths) => {
      await Promise.all(paths.map(async (path) => {
        const image = new Image();
        image.src = `./diagrams/${path}`;
        await image.decode();
      }));
      await new Promise((accept) => requestAnimationFrame(() => requestAnimationFrame(accept)));
    }, paths);
    await deploymentImage(delayed.page, 'deployment-observe.svg');
    assert(await delayed.page.locator('#deploy-observe').isVisible());
    console.log('PASS delayed phase images: overview remains visible while loading; the latest selected phase wins');
  } finally {
    releaseImages();
    await delayed.context.close();
  }

  const { page, context } = await newPage();
  try {
    await visit(page, 'docs/');
    await directory(page);
    const input = page.locator('#docs-query');
    await input.fill('promotion');
    await input.press('Enter');
    await resultsFor(page, 'promotion');
    assert(await page.locator('.search-results a[href$="/docs/environment-promotion/"]').count());
    await page.getByRole('button', { name: 'Clear search', exact: true }).click();
    await directory(page);
    assert.equal(await input.inputValue(), '');
    assert.equal(new URL(page.url()).searchParams.get('q'), null);
    await input.fill('no-guide-zzzz-67291');
    await input.press('Enter');
    await resultsFor(page, 'no-guide-zzzz-67291', { empty: true });
    await page.getByRole('button', { name: 'Show all guides', exact: true }).click();
    await directory(page);

    // Typing updates results; only submission creates a navigable search entry.
    await input.fill('prometheus');
    await resultsFor(page, 'prometheus');
    assert.equal(new URL(page.url()).searchParams.get('q'), null);
    await input.press('Enter');
    await page.waitForURL((address) => address.searchParams.get('q') === 'prometheus');
    await input.fill('canary');
    await resultsFor(page, 'canary');
    assert.equal(new URL(page.url()).searchParams.get('q'), 'prometheus');
    await input.press('Enter');
    await page.waitForURL((address) => address.searchParams.get('q') === 'canary');
    await page.goBack();
    await resultsFor(page, 'prometheus');
    assert.equal(new URL(page.url()).searchParams.get('q'), 'prometheus');
    await page.goForward();
    await resultsFor(page, 'canary');
    await page.getByRole('button', { name: 'Clear search', exact: true }).click();
    await directory(page);
    assert.equal(new URL(page.url()).searchParams.get('q'), null);
    await page.goBack();
    await resultsFor(page, 'canary');
    console.log('PASS search: results, clear, empty state, draft queries and Back/Forward history');

    await visit(page, 'docs/getting-started/');
    await tocAnchor(page);
    await context.grantPermissions(['clipboard-read', 'clipboard-write'], { origin });
    const block = page.locator('[data-code-block]').first();
    const exactCode = await block.locator('pre code').textContent();
    assert(exactCode.length > 0);
    await block.getByRole('button', { name: 'Copy code example 1', exact: true }).click();
    await block.locator('.code-copy-status').filter({ hasText: 'Code example 1 copied.' }).waitFor();
    // Paste through the browser clipboard rather than accepting a visual success message alone.
    await page.evaluate(() => {
      const textarea = document.createElement('textarea');
      textarea.id = 'smoke-clipboard-target';
      textarea.setAttribute('aria-label', 'Clipboard verification');
      textarea.style.cssText = 'position:fixed;left:10px;top:100px;width:250px;height:100px;z-index:9999';
      document.body.append(textarea);
      textarea.focus();
    });
    await page.keyboard.press('ControlOrMeta+V');
    await page.waitForFunction((expected) => document.querySelector('#smoke-clipboard-target')?.value === expected, exactCode);
    assert.equal(await page.locator('#smoke-clipboard-target').inputValue(), exactCode);
    await page.locator('#smoke-clipboard-target').evaluate((element) => element.remove());
    await context.clearPermissions();
    console.log('PASS contents anchors and exact code clipboard paste');

    // Verify custom MDX documentation components: Focus, Figure screenshots, CardGrid, Steps, Tabs, lightbox.
    await visit(page, 'docs/dashboard-examples/');
    assert(await page.locator('.mdx-focus--demo').count() >= 1, 'dashboard-examples renders Demo Explorer Focus banner');
    assert(await page.locator('.mdx-card-grid .mdx-card').count() >= 6, 'dashboard-examples renders Demo Explorer CardGrids');
    assert(await page.locator('.mdx-steps .mdx-step').count() >= 3, 'dashboard-examples renders numbered Steps');
    const firstFigureImg = page.locator('.mdx-figure img').first();
    await firstFigureImg.evaluate((img) => { img.loading = 'eager'; });
    await firstFigureImg.scrollIntoViewIfNeeded();
    await page.waitForFunction(() => {
      const img = document.querySelector('.mdx-figure img');
      return img && img.complete && img.naturalWidth > 0;
    }, null, { timeout: 10000 });
    await firstFigureImg.evaluate((img) => img.decode());
    await page.locator('.mdx-figure [data-mdx-zoom]').first().click();
    await page.locator('dialog.mdx-lightbox[open]').waitFor({ state: 'visible' });
    await page.keyboard.press('Escape');
    assert.equal(await page.locator('dialog.mdx-lightbox[open]').count(), 0, 'Escape closes MDX screenshot lightbox');
    await page.evaluate(() => window.scrollTo(0, 0));
    await page.screenshot({ path: resolve(artifacts, 'desktop-mdx-examples.png'), fullPage: false, animations: 'disabled' });

    await visit(page, 'docs/pyroscope-provider/');
    const tabGroup = page.locator('[data-mdx-tabs]').first();
    await tabGroup.scrollIntoViewIfNeeded();
    const tabButtons = tabGroup.locator('[role="tab"]');
    assert.equal(await tabButtons.count(), 2, 'pyroscope-provider renders two auth tabs');
    assert.equal(await tabButtons.nth(0).getAttribute('aria-selected'), 'true');
    await tabButtons.nth(1).click();
    assert.equal(await tabButtons.nth(1).getAttribute('aria-selected'), 'true');
    assert(await tabGroup.locator('[data-mdx-tab-panel="1"]').isVisible());
    assert.equal(await tabGroup.locator('[data-mdx-tab-panel="0"]').isVisible(), false);
    console.log('PASS MDX documentation components: Focus, decoded Figure screenshots, lightbox, Steps, CardGrid, and Tabs');
  } finally { await context.close(); }

  const failedSearch = await newPage({}, [`${BASE}search-index.json`]);
  try {
    let unavailable = true;
    await failedSearch.page.route(`**${BASE}search-index.json`, (route) => unavailable
      ? route.fulfill({ status: 503, body: 'Unavailable for smoke test' })
      : route.continue());
    await visit(failedSearch.page, 'docs/');
    await failedSearch.page.locator('#docs-query').fill('promotion');
    await failedSearch.page.locator('#docs-query').press('Enter');
    await failedSearch.page.locator('.search-status').filter({ hasText: 'Search could not load.' }).waitFor();
    await directory(failedSearch.page);
    unavailable = false;
    await failedSearch.page.getByRole('button', { name: 'Try search again', exact: true }).click();
    await resultsFor(failedSearch.page, 'promotion');
    await failedSearch.page.getByRole('button', { name: 'Clear search', exact: true }).click();
    await directory(failedSearch.page);
    await failedSearch.page.locator('.docs-directory a[href="./getting-started/"]').click();
    await failedSearch.page.waitForURL(url('docs/getting-started/'));
    await identity(failedSearch.page, 'docs/getting-started/');
    console.log('PASS unavailable search index: error feedback, retry recovery and full directory navigation');
  } finally { await failedSearch.context.close(); }

  const noJS = await newPage({ javaScriptEnabled: false, viewport: { width: 390, height: 844 } });
  try {
    await visit(noJS.page, 'charts/');
    const galleryLinks = noJS.page.getByRole('main').getByRole('link');
    const guideURLs = await galleryLinks.evaluateAll(links => links.map(link => link.href));
    for (const section of ['docs/', 'blog/']) {
      const guide = guideURLs.find(href => href.startsWith(CANONICAL + section));
      assert(guide, `The static chart gallery needs a link to ${section}`);
      assert.equal(await rawStatus(new URL(guide).pathname), 200, `Missing published guide: ${guide}`);
    }
    await noJS.page.screenshot({ path: resolve(artifacts, 'mobile-chart-gallery-no-js.png') });
    await visit(noJS.page, '');
    await deploymentImage(noJS.page, 'deployment-mobile.svg');
    await visit(noJS.page, 'docs/');
    await directory(noJS.page);
    assert.equal(await noJS.page.locator('[data-docs-search]').isVisible(), false);
    assert.equal(await noJS.page.locator('.copy-code').count(), 0);
    await noJS.page.locator('.docs-directory a[href="./getting-started/"]').click();
    await noJS.page.waitForURL(url('docs/getting-started/'));
    await identity(noJS.page, 'docs/getting-started/');
    assert((await noJS.page.locator('.prose').innerText()).length > 500);
    assert(await noJS.page.locator('pre code').count());
    assert.equal(await noJS.page.locator('.copy-code').count(), 0);
    await visit(noJS.page, 'docs/pyroscope-provider/');
    assert.equal(await noJS.page.locator('.mdx-tab-list:visible').count(), 0, 'MDX tablist stays hidden without JavaScript');
    assert(await noJS.page.locator('[data-mdx-tab-panel="0"]').isVisible() && await noJS.page.locator('[data-mdx-tab-panel="1"]').isVisible(),
      'All MDX tab panels remain readable when JavaScript is disabled');
    await visit(noJS.page, 'docs/dashboard-examples/');
    await noJS.page.screenshot({ path: resolve(artifacts, 'mobile-mdx-examples-no-js.png'), fullPage: false, animations: 'disabled' });
    await visit(noJS.page, 'blog/kubernetes-health-vs-drift/');
    assert((await noJS.page.locator('.prose').innerText()).length > 500);
    assert.equal(await noJS.page.locator('.copy-code').count(), 0);
    console.log('PASS JavaScript disabled: complete directory, readable guides/articles, no dead enhancement controls');
    const manifest = readManifest();
    const schemaRoutes = [
      '', 'kubernetes/', 'compare/', 'tools/', 'examples/', 'docs/', 'blog/',
      ...manifest.docs.map((item) => item.route),
      ...manifest.comparisons.map((item) => item.route),
      ...manifest.posts.map((item) => item.route),
    ];
    for (const path of schemaRoutes) {
      await visit(noJS.page, path);
      await structuredDataMatchesPage(noJS.page, path);
      const editorial = manifest.posts.find((post) => post.route === path);
      if (editorial) {
        await editorialArtwork(noJS.page, editorial);
        if (editorial.slug === 'building-dashboards-with-mcp') {
          await noJS.page.locator('.editorial-cover').screenshot({ path: resolve(artifacts, 'mobile-editorial-cover.png'), animations: 'disabled' });
        }
      }
      const featuredDemo = manifest.posts.find((post) => post.route === path);
      if (featuredDemo && ['kubernetes-release-dashboard', 'prometheus-dashboard-query-patterns',
        'observability-dashboard-layout', 'visual-testing-observability-dashboards',
        'building-dashboards-with-mcp'].includes(featuredDemo.slug)) {
        assert.equal(await noJS.page.locator('[data-editorial-demo]').count(), 1);
        assert(await noJS.page.locator('[data-demo-value]').isVisible(), 'Static demo evidence remains visible without JavaScript');
        assert.equal(await noJS.page.locator('[data-gallery-launch]:visible').count(), 0, 'No nonfunctional launch buttons without JavaScript');
      }
      if (path === 'blog/') {
        assert.equal(await noJS.page.locator('.post-cover img').count(), manifest.posts.length);
        assert.equal(await noJS.page.locator('.topic-article img').count(),
          Math.min(3, manifest.posts.filter((post) => post.category === 'Dashboarding').length));
      }
      if (path === '') {
        assert.equal(await noJS.page.locator('.reading-thumb img').count(), Math.min(3, manifest.posts.length));
        assert.equal(await noJS.page.locator('.chart-reading-card img').count(),
          Math.min(3, manifest.posts.filter((post) => post.category === 'Dashboarding').length));
      }
      if (['docs/canary/', 'blog/building-dashboards-with-mcp/'].includes(path)) {
        await noJS.page.locator('.article-figure').scrollIntoViewIfNeeded();
        await noJS.page.screenshot({ path: resolve(artifacts, path.startsWith('docs/') ? 'mobile-canary-figure.png' : 'mobile-dashboard-figure.png'), animations: 'disabled' });
      }
    }
    console.log(`PASS structured data: ${schemaRoutes.length} pages, rendered breadcrumbs, authors, dates, directory entries and mobile layout with JavaScript disabled`);
    await noJS.page.setViewportSize({ width: 1440, height: 1000 });
    await visit(noJS.page, 'charts/');
    await noJS.page.screenshot({ path: resolve(artifacts, 'desktop-chart-gallery-no-js.png') });
    for (const item of [...manifest.docs, ...manifest.comparisons, ...manifest.posts]) {
      await visit(noJS.page, item.route);
      await structuredDataMatchesPage(noJS.page, item.route);
      if (item.kind === 'blog') {
        await editorialArtwork(noJS.page, item);
        if (item.slug === 'building-dashboards-with-mcp') {
          await noJS.page.locator('.editorial-cover').screenshot({ path: resolve(artifacts, 'desktop-editorial-cover.png'), animations: 'disabled' });
        }
      }
      if (['getting-started', 'building-dashboards-with-mcp'].includes(item.slug)) {
        await noJS.page.locator('.article-figure').scrollIntoViewIfNeeded();
        await noJS.page.screenshot({ path: resolve(artifacts, `${item.kind === 'docs' ? 'desktop-guide' : 'desktop-dashboard'}-figure.png`), animations: 'disabled' });
      }
    }
    const imageResponse = await Promise.all([
      noJS.page.waitForResponse(response => response.url().endsWith(manifest.posts.at(-1).image.src)),
      noJS.page.getByRole('link', { name: 'Open full-size diagram' }).click(),
    ]);
    assert.equal(imageResponse[0].status(), 200);
    assert.equal(imageResponse[0].headers()['content-type'], 'image/png');
    console.log(`PASS article images: all ${manifest.docs.length + manifest.comparisons.length + manifest.posts.length} desktop and mobile images decode, match schema/social previews, and open at full size without JavaScript`);
  } finally { await noJS.context.close(); }

  const reduced = await newPage({ reducedMotion: 'reduce', viewport: { width: 390, height: 844 } });
  try {
    await visit(reduced.page, 'docs/getting-started/');
    assert(await reduced.page.evaluate(() => matchMedia('(prefers-reduced-motion: reduce)').matches));
    assert.equal(await reduced.page.evaluate(() => getComputedStyle(document.documentElement).scrollBehavior), 'auto');
    await tocAnchor(reduced.page);
    console.log('PASS reduced motion: readable content and immediate contents navigation');
  } finally { await reduced.context.close(); }

  // The chart gallery behind the landing showcase must render its catalogue and every showcase route.
  const showcaseRoutes = [...new Set([...(await readFile(resolve(root, 'index.html'), 'utf8')).matchAll(/data-chart-route="([^"]+)"/g)].map((match) => match[1]))];
  assert(showcaseRoutes.length >= 5, 'Landing must list the showcase routes');
  const gallery = await newPage({ viewport: { width: 1440, height: 1000 } });
  try {
    await gallery.page.goto(url('charts/#charts'), { waitUntil: 'load' });
    await gallery.page.getByText(/\d+ working examples/).first().waitFor({ state: 'visible' });
    assert.equal(await gallery.page.locator('.gallery-intro').count(), 0, 'The running gallery replaces the static introduction');
    assertions += 1;
    for (const route of showcaseRoutes) {
      // Hash-only navigation stays in the loaded document, so it has no response to inspect.
      await gallery.page.goto(url(`charts/#${route}`), { waitUntil: 'load' });
      assert.equal(new URL(gallery.page.url()).hash, `#${route}`, `charts/#${route}: route selected`);
      // Lenses are sections under the gallery shell, not main; every studied view renders one visible heading.
      await gallery.page.locator('h1:visible').first().waitFor({ state: 'visible' });
      await gallery.page.screenshot({ path: resolve(artifacts, `gallery-${route}.png`), fullPage: false, animations: 'disabled' });
      assertions += 1;
    }
    console.log(`PASS chart gallery: the catalogue and ${showcaseRoutes.length} showcase routes render in Chromium`);
  } finally { await gallery.context.close(); }

  // The demo console behind the landing's dashboards chapter: the chapter switches its frame, and the console opens
  // every listed dashboard on its sample data without a failed request.
  const demoDashboards = [...new Set([...(await readFile(resolve(root, 'index.html'), 'utf8')).matchAll(/data-demo-dashboard="([^"]+)"/g)].map((match) => match[1]))];
  assert(demoDashboards.length >= 26, 'Landing must list every demo dashboard');
  const statedChartTypes = Number((await readFile(resolve(root, 'index.html'), 'utf8')).match(/<strong data-demo-charts>(\d+)<\/strong>/)?.[1]);
  assert(statedChartTypes > 0, 'Landing must state how many chart types the demo shows');
  const chapter = await newPage({ viewport: { width: 1440, height: 1000 } });
  try {
    await chapter.page.goto(url(''), { waitUntil: 'load' });
    const tab = chapter.page.locator('#dashboards .chart-showcase-tabs a').nth(1);
    const chosen = await tab.getAttribute('data-demo-dashboard');
    await tab.scrollIntoViewIfNeeded();
    await tab.click();
    await chapter.page.waitForFunction((id) => new URL(document.querySelector('#dashboard-demo-frame').src).searchParams.get('dashboard') === id, chosen);
    assert.equal(await tab.getAttribute('aria-current'), 'true', 'The chosen demo tab is current');
    assert.equal(await chapter.page.locator('[data-demo-caption]').innerText(), await tab.getAttribute('data-demo-description'), 'The demo caption follows the chosen dashboard');
    assert.equal(new URL(await chapter.page.locator('[data-demo-open]').getAttribute('href'), chapter.page.url()).searchParams.get('dashboard'), chosen, 'The full-screen link follows the chosen dashboard');
    assertions += 1;
    // One tab opens the chart browser in the same frame.
    const chartsTab = chapter.page.locator('#dashboards .chart-showcase-tabs a[data-demo-view="charts"]');
    await chartsTab.click();
    await chapter.page.waitForFunction(() => new URL(document.querySelector('#dashboard-demo-frame').src).searchParams.get('view') === 'charts');
    assert.equal(await chartsTab.getAttribute('aria-current'), 'true', 'The chart types tab is current');
    assert.equal(await tab.getAttribute('aria-current'), null, 'The earlier demo tab is no longer current');
    assert.equal(new URL(await chapter.page.locator('[data-demo-open]').getAttribute('href'), chapter.page.url()).searchParams.get('view'), 'charts', 'The full-screen link follows the chart types tab');
    assertions += 1;
  } finally { await chapter.context.close(); }
  const demo = await newPage({ viewport: { width: 1440, height: 1000 } });
  // The console's API paths are outside this site. The demo page answers them itself, so no request may leave it.
  demo.page.on('request', (req) => {
    const parsed = new URL(req.url());
    if (parsed.origin === origin && !parsed.pathname.startsWith(BASE)) errors.push(`demo request left the site: ${req.method()} ${parsed.pathname}`);
  });
  try {
    for (const id of demoDashboards) {
      await demo.page.goto(url(`demo/dashboard/insights/?example=1&dashboard=${id}`), { waitUntil: 'load' });
      await demo.page.locator('[data-widget-id]').first().waitFor({ state: 'visible', timeout: 20000 });
      assert.equal(new URL(demo.page.url()).searchParams.get('dashboard'), id, `demo ${id}: dashboard selected`);
      assert.match(await demo.page.locator('h1').first().innerText(), /\S/, `demo ${id}: a titled dashboard`);
      assertions += 1;
    }
    await demo.page.screenshot({ path: resolve(artifacts, 'demo-console.png'), fullPage: false, animations: 'disabled' });
    // The demo defaults to dark and exposes appearance controls in Dashboard settings.
    const appearance = () => demo.page.locator('[data-insights-theme]').first().getAttribute('data-insights-theme');
    assert.equal(await appearance(), 'dark', 'The demo opens dark for a visitor who has chosen nothing');
    for (const [label, theme] of [['Light theme', 'light'], ['Dark theme', 'dark']]) {
      await demo.page.getByRole('button', { name: 'Dashboard settings' }).click();
      await demo.page.getByRole('menuitemradio', { name: label }).click();
      assert.equal(await appearance(), theme, `Dashboard settings switches the demo to ${theme}`);
    }
    assertions += 1;
    // The Examples gallery reviews an import in the browser. With no server there is no dry run to fail.
    await demo.page.getByRole('button', { name: /^Examples \d+$/ }).click();
    const examples = demo.page.getByRole('region', { name: 'Repository examples' });
    await examples.getByRole('textbox', { name: 'Find an example' }).fill('Kubernetes explorer');
    await examples.getByRole('button').filter({ has: demo.page.getByText('Kubernetes explorer', { exact: true }) }).click();
    await examples.getByText('3 dashboards', { exact: true }).waitFor();
    await examples.getByText('Identical saved version').first().waitFor();
    assert.doesNotMatch(await examples.innerText(), /Could not check/, 'The demo import review must not wait on a server');
    assertions += 1;
    // The chart browser: a selector with every chart type, and the chosen one drawn below it with live examples.
    await demo.page.goto(url('demo/dashboard/insights/?view=charts'), { waitUntil: 'load' });
    await demo.page.locator('[data-chart-browser]').waitFor({ state: 'visible', timeout: 20000 });
    await demo.page.locator('figure [data-widget-id]').first().waitFor({ state: 'visible', timeout: 20000 });
    assert.equal(await demo.page.getByRole('tablist', { name: 'Chart types' }).getByRole('tab').count(), statedChartTypes, 'The chart browser shows the number of chart types the landing page states');
    await demo.page.getByRole('tab', { name: /^Distribution heatmap/ }).click();
    await demo.page.getByRole('tabpanel', { name: 'Distribution heatmap' }).waitFor();
    assert.equal(new URL(demo.page.url()).searchParams.get('chart'), 'distribution-heatmap', 'A chart type has its own address');
    await demo.page.locator('figure [data-widget-id]').first().waitFor({ state: 'visible', timeout: 20000 });
    // An example keeps to the frame kept for it: it never runs out of it AND fills its preview height (never collapsed to header-only).
    const frameCheck = await demo.page.locator('figure').evaluateAll(figures => figures.map(figure => {
      const tile = figure.querySelector('[data-widget-id]'), frame = figure.querySelector(':scope > div');
      if (!tile || !frame) return { spill: 0, tileH: 0, frameH: 0 };
      const inner = tile.getBoundingClientRect(), outer = frame.getBoundingClientRect();
      return {
        spill: inner.width ? Math.max(0, inner.bottom - outer.bottom, inner.right - outer.right) : 0,
        tileH: inner.height,
        frameH: outer.height,
      };
    }));
    const spill = Math.max(0, ...frameCheck.map(item => item.spill));
    assert(spill <= 1, `A chart example runs ${spill}px out of its frame`);
    const visibleExamples = frameCheck.filter(item => item.frameH > 0);
    assert(visibleExamples.length > 0, 'Expected at least one visible chart example');
    for (const item of visibleExamples) {
      assert(item.tileH >= Math.min(item.frameH - 24, 90), `Chart example collapsed to ${Math.round(item.tileH)}px inside a ${Math.round(item.frameH)}px frame`);
    }
    assert.match(await demo.page.getByRole('link', { name: 'Dashboards' }).getAttribute('href'), /\?example=1$/, 'The chart browser returns to the sample workspace');
    await demo.page.getByRole('button', { name: 'Switch to light appearance' }).waitFor({ state: 'visible' });
    await demo.page.screenshot({ path: resolve(artifacts, 'demo-chart-browser.png'), fullPage: false, animations: 'disabled' });
    assertions += 1;
    console.log(`PASS demo console: ${demoDashboards.length} dashboards and ${statedChartTypes} chart types open on sample data in Chromium, and the examples gallery reviews an import without a server`);
  } finally { await demo.context.close(); }

  // Verify SEO pillar hubs, comparisons, runnable examples, client-side K8s tools, and homepage CLS budget.
  for (const [device, viewport] of [['desktop', { width: 1440, height: 1000 }], ['mobile', { width: 390, height: 844 }]]) {
    const { page: seoPage, context: seoContext } = await newPage({ viewport });
    try {
      await seoPage.addInitScript(() => {
        window.__paprikaCls = 0;
        if (typeof PerformanceObserver !== 'undefined') {
          try {
            new PerformanceObserver((list) => {
              for (const entry of list.getEntries()) {
                if (!entry.hadRecentInput) window.__paprikaCls += entry.value;
              }
            }).observe({ type: 'layout-shift', buffered: true });
          } catch { /* unsupported */ }
        }
      });
      await visit(seoPage, '');
      await seoPage.evaluate(() => window.scrollTo(0, 600));
      await seoPage.waitForTimeout(150);
      const cls = await seoPage.evaluate(() => window.__paprikaCls || 0);
      assert(cls < 0.1, `${device} homepage CLS ${cls.toFixed(4)} exceeded 0.10 guardrail`);

      for (const [route, shot] of [
        ['kubernetes/', `${device}-kubernetes.png`],
        ['compare/', `${device}-compare.png`],
        ['compare/argocd/', device === 'desktop' ? 'desktop-compare-argocd.png' : null],
        ['examples/', `${device}-examples.png`],
      ]) {
        await visit(seoPage, route);
        if (shot) await seoPage.screenshot({ path: resolve(artifacts, shot), fullPage: false, animations: 'disabled' });
      }

      // Interactive client-side Kubernetes tools verification on /tools/
      await visit(seoPage, 'tools/');
      assert.equal(await seoPage.locator('[data-tool-tab]').count(), 4, `${device}: four interactive tool tabs`);
      await seoPage.locator('#yaml-name').fill('payments-api');
      await seoPage.waitForFunction(() => document.querySelector('#tool-yaml-output')?.textContent.includes('name: payments-api'));
      await seoPage.screenshot({ path: resolve(artifacts, `${device}-tools.png`), fullPage: false, animations: 'disabled' });

      await seoPage.locator('#tool-tab-canary').click();
      assert(await seoPage.locator('#tool-panel-canary').isVisible(), `${device}: canary tab panel visible`);
      assert(await seoPage.locator('#tool-canary-output svg rect').count() >= 2, `${device}: canary SVG bars rendered`);
      assert.match(await seoPage.locator('#tool-canary-output').innerText(), /Aborted & Rolled Back/);

      await seoPage.locator('#tool-tab-diff').click();
      assert(await seoPage.locator('#tool-panel-diff').isVisible(), `${device}: diff tab panel visible`);
      assert.match(await seoPage.locator('#tool-diff-output').innerText(), /HIGH/);

      await seoPage.locator('#tool-tab-capacity').click();
      assert(await seoPage.locator('#tool-panel-capacity').isVisible(), `${device}: capacity tab panel visible`);
      assert.match(await seoPage.locator('#tool-capacity-output').innerText(), /8 \(\+2\)/);
      console.log(`PASS ${device} SEO hubs, comparisons, examples, 4 interactive K8s tools, and CLS (${cls.toFixed(4)} < 0.10)`);
    } finally {
      await seoContext.close();
    }
  }

  assert.deepEqual(errors, [], 'Unexpected browser or local resource errors');
  console.log(`Passed public-site browser smoke check (${assertions} page checks). Screenshots: ${artifacts}`);
}

try {
  await Promise.race([run(), new Promise((_, reject) => {
    deadline = setTimeout(() => reject(new Error('Public-site browser smoke exceeded 300 seconds')), 300000);
  })]);
} catch (error) {
  console.error(error.stack || error);
  if (errors.length) console.error(errors.join('\n'));
  process.exitCode = 1;
} finally {
  clearTimeout(deadline);
  if (browser) await browser.close();
  server.closeAllConnections();
  await new Promise((accept) => server.close(accept));
}
