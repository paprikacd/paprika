import assert from 'node:assert/strict';
import test from 'node:test';
import { readManifest, renderDocument } from './build-content.mjs';

const sampleDoc = readManifest().docs.find((doc) => doc.slug === 'dashboards');
const sourceRoutes = new Map([
  ['docs/guides/insights.md', 'docs/dashboards/'],
  ['docs/guides/pyroscope-provider.md', 'docs/pyroscope-provider/'],
]);

test('renders Callout admonitions and shorthand aliases with inner Markdown', () => {
  const md = [
    '# Guide',
    '',
    'Intro paragraph.',
    '',
    '<Note title="Read-only boundary">',
    'Queries inherit caller RBAC and link to [Pyroscope](pyroscope-provider.md).',
    '</Note>',
    '',
    '<Warning>',
    'Never commit credentials.',
    '</Warning>',
    '',
    '<Callout type="tip" title="Fast path">Use `paprika insights plan` first.</Callout>',
  ].join('\n');

  const rendered = renderDocument(sampleDoc, sourceRoutes, new Map(), md);
  assert.match(rendered.html, /class="mdx-callout mdx-callout--note"/);
  assert.match(rendered.html, /Read-only boundary/);
  assert.match(rendered.html, /href="\.\.\/\.\.\/docs\/pyroscope-provider\/"/);
  assert.match(rendered.html, /class="mdx-callout mdx-callout--warning"/);
  assert.match(rendered.html, /class="mdx-callout mdx-callout--tip"/);
  assert.match(rendered.html, /<code>paprika insights plan<\/code>/);
  assert.match(rendered.text, /Read-only boundary/);
  assert.match(rendered.text, /Never commit credentials/);
});

test('renders Focus cards and rewrites Demo Explorer URLs to site-relative links', () => {
  const md = [
    '# Guide',
    '',
    'Opening.',
    '',
    '<Focus eyebrow="Live explorer" badge="Sample data" title="Try Service Health" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-storefront-service" cta="Open in Demo Explorer">',
    'Inspect 17 synchronized panels in your browser.',
    '</Focus>',
  ].join('\n');

  const rendered = renderDocument(sampleDoc, sourceRoutes, new Map(), md);
  assert.match(rendered.html, /class="mdx-focus mdx-focus--demo"/);
  assert.match(rendered.html, /href="\.\.\/\.\.\/demo\/dashboard\/insights\/\?example=1&amp;dashboard=example-paprika-storefront-service"/);
  assert.match(rendered.html, /Open in Demo Explorer/);
});

test('renders Figure with intrinsic PNG dimensions, copied asset, and Demo Explorer action', () => {
  const assets = new Map();
  const md = [
    '# Guide',
    '',
    'Opening.',
    '',
    '<Figure title="Dashboard Authoring" badge="Diagram" caption="Authoring flow." href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?view=charts" cta="Browse charts">',
    '',
    '![Authoring diagram](../../landing/article-images/dashboard-authoring.png)',
    '',
    '</Figure>',
  ].join('\n');

  const rendered = renderDocument(sampleDoc, sourceRoutes, assets, md);
  assert.match(rendered.html, /class="mdx-figure"/);
  assert.match(rendered.html, /width="1200" height="675"/);
  assert.match(rendered.html, /content-assets\/landing\/article-images\/dashboard-authoring\.png/);
  assert.match(rendered.html, /href="\.\.\/\.\.\/demo\/dashboard\/insights\/\?view=charts"/);
  assert.ok(assets.has('landing/article-images/dashboard-authoring.png'));
});

test('renders Steps, CardGrid, Tabs (no-JS safe), and Columns with unique IDs', () => {
  const md = [
    '# Guide',
    '',
    'Opening.',
    '',
    '<Steps>',
    '<Step title="Create Secret">',
    'Apply the labelled Secret.',
    '</Step>',
    '<Step title="Verify Provider">',
    'Wait for `Ready=True`.',
    '</Step>',
    '</Steps>',
    '',
    '<CardGrid cols="2">',
    '<Card eyebrow="Profiles" badge="Live" title="Pyroscope" href="pyroscope-provider.md" cta="Configure">',
    'Flamebearer v1 stack frames.',
    '</Card>',
    '<Card eyebrow="Demo" title="Chart Browser" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?view=charts">',
    'Browse all 36 chart types.',
    '</Card>',
    '</CardGrid>',
    '',
    '<Tabs label="Auth">',
    '<Tab label="Bearer">',
    'Use `token`.',
    '</Tab>',
    '<Tab label="Basic">',
    'Use `username` and `password`.',
    '</Tab>',
    '</Tabs>',
    '',
    '<Columns cols="2">',
    '<Column title="Exact ID">',
    'Matches trace_id.',
    '</Column>',
    '<Column title="Approximate">',
    'Bounded time window.',
    '</Column>',
    '</Columns>',
  ].join('\n');

  const rendered = renderDocument(sampleDoc, sourceRoutes, new Map(), md);
  assert.match(rendered.html, /<ol class="mdx-steps">/);
  assert.match(rendered.html, />01<\/span>/);
  assert.match(rendered.html, />02<\/span>/);
  assert.match(rendered.html, /class="mdx-card-grid mdx-card-grid--2"/);
  assert.match(rendered.html, /href="\.\.\/\.\.\/docs\/pyroscope-provider\/"/);
  assert.match(rendered.html, /role="tablist"[^>]*hidden/);
  assert.match(rendered.html, /id="mdx-tabs-1-tab-1"/);
  assert.match(rendered.html, /id="mdx-tabs-1-panel-2"/);
  assert.match(rendered.html, /class="mdx-columns mdx-columns--2"/);
});

test('rejects unsafe URLs and keeps non-whitelisted HTML and fenced examples inert', () => {
  const safeMd = [
    '# Guide',
    '',
    'Opening.',
    '',
    '<script>alert(1)</script>',
    '',
    '<UnknownBox>raw</UnknownBox>',
    '',
    '```markdown',
    '<Note title="Literal">',
    'Stays inside code fence.',
    '</Note>',
    '```',
  ].join('\n');

  const rendered = renderDocument(sampleDoc, sourceRoutes, new Map(), safeMd);
  assert.ok(!rendered.html.includes('<script>'));
  assert.ok(!rendered.html.includes('<UnknownBox>'));
  assert.match(rendered.html, /&lt;Note title=&quot;Literal&quot;&gt;/);
  assert.ok(!rendered.html.includes('mdx-callout'));

  assert.throws(
    () => renderDocument(sampleDoc, sourceRoutes, new Map(), '# Guide\n\n<Focus title="Bad" href="javascript:alert(1)">No</Focus>\n'),
    /Unsafe or invalid Focus href/,
  );
  assert.throws(
    () => renderDocument(sampleDoc, sourceRoutes, new Map(), '# Guide\n\n<Note title="Unclosed">\nMissing end tag.\n'),
    /Unclosed <Note>/,
  );
});
