#!/usr/bin/env node
/** Build readable public pages from the maintained repository Markdown. */
import assert from 'node:assert/strict';
import { copyFileSync, existsSync, mkdirSync, readFileSync, realpathSync, rmSync, statSync, writeFileSync } from 'node:fs';
import { dirname, isAbsolute, join, relative, resolve, sep } from 'node:path';
import { fileURLToPath } from 'node:url';
import MarkdownIt from 'markdown-it';
import GithubSlugger from 'github-slugger';
import { renderWall } from './line/render.mjs';
import { jsonScript, pageStructuredData, repositoryURL, siteURL } from './structured-data.mjs';
import { renderDashboardDemo, renderGalleryPreview } from './article-demos.js';
import { registerMdxComponents } from './docs-components.mjs';

export { siteURL } from './structured-data.mjs';

const landingRoot = dirname(fileURLToPath(import.meta.url));
const repoRoot = resolve(landingRoot, '..');
const socialImage = `${siteURL}demo-applications.webp`;
const sectionDescriptions = {
  Start: 'Install the operator, learn the resource model, and find your way around the CLI.',
  Deliver: 'Run pipelines, promote revisions, and inspect your Kubernetes deployments.',
  Observe: 'Connect telemetry, build dashboards, and verify what your data is telling you.',
  Integrate: 'Connect your tools and agents through the CLI, API, and authenticated MCP surfaces.',
};

export function escapeHTML(value) {
  return String(value).replace(/[&<>"']/g, (character) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[character]);
}
const escapeXML = escapeHTML;
const encodePath = (value) => value.split('/').map(encodeURIComponent).join('/');
const publicURL = (route) => new URL(route, siteURL).href;
const assetPrefix = (route) => '../'.repeat(route.split('/').filter(Boolean).length) || './';
const sourceURL = (source) => `${repositoryURL}/blob/master/${encodePath(source)}`;
const dateLabel = (date) => new Intl.DateTimeFormat('en-AU', { day: 'numeric', month: 'long', year: 'numeric', timeZone: 'UTC' }).format(new Date(date));

function insideRepository(path) {
  const absolute = resolve(repoRoot, path);
  const fromRoot = relative(repoRoot, absolute);
  if (fromRoot.startsWith(`..${sep}`) || fromRoot === '..' || isAbsolute(fromRoot)) {
    throw new Error(`Source escapes the repository: ${path}`);
  }
  if (existsSync(absolute)) {
    const actual = relative(repoRoot, realpathSync(absolute));
    if (actual.startsWith(`..${sep}`) || actual === '..' || isAbsolute(actual)) {
      throw new Error(`Source symlink escapes the repository: ${path}`);
    }
  }
  return absolute;
}

export function readManifest(path = join(landingRoot, 'content/site.json')) {
  const manifest = validateManifest(JSON.parse(readFileSync(path, 'utf8')));
  // Readers see the guides section by section. Keep one order everywhere, wherever a new guide was added to the file.
  const sections = [...new Set(manifest.docs.map((item) => item.section))];
  manifest.docs = sections.flatMap((section) => manifest.docs.filter((item) => item.section === section));
  return manifest;
}

export function readAnalyticsConfig(path = join(landingRoot, 'content/analytics.json')) {
  return validateAnalyticsConfig(JSON.parse(readFileSync(path, 'utf8')));
}

export function validateAnalyticsConfig(config) {
  assert.equal(config.provider, 'flaggr', 'The public site uses Flaggr analytics');
  assert.ok(config.siteId === null || (typeof config.siteId === 'string' && /^site_[A-Za-z0-9_-]{1,123}$/.test(config.siteId)),
    'Use the public site_ identifier issued by Flaggr, never an API or MCP credential');
  for (const key of ['projectId', 'serviceId']) {
    assert.ok(config[key] === null || (typeof config[key] === 'string' && config[key].length > 0 && config[key].length <= 128), `Invalid Flaggr ${key}`);
  }
  return config;
}

/** Stable intent labels only; never derive conversion names from visible text. */
export function annotateAnalyticsLinks(html, route) {
  return html.replace(/<a\b[^>]*>/gi, (tag) => {
    if (/\bdata-analytics-event=/.test(tag)) return tag;
    const href = tag.match(/\bhref="([^"]+)"/)?.[1]?.replaceAll('&amp;', '&');
    if (!href || (href.startsWith('#') && href !== '#get-started')) return tag;
    let target;
    try { target = new URL(href, publicURL(route)); } catch { return tag; }
    let event;
    if (target.origin === 'https://github.com' && /^\/paprikacd\/paprika\/releases\/download\/[^/]+\/paprika_[^/]+\.(?:tar\.gz|zip)$/.test(target.pathname)) event = 'cli_download';
    if (target.origin === new URL(siteURL).origin) {
      if (target.pathname === '/paprika/docs/getting-started/' || (target.pathname === '/paprika/' && target.hash === '#get-started')) event = 'get_started';
      else if (['/paprika/tour.html', '/paprika/insights.html'].includes(target.pathname)) event = 'demo_open';
      else if (target.pathname.startsWith('/paprika/docs/')) event = 'docs_open';
      else if (target.pathname.startsWith('/paprika/blog/')) event = 'blog_open';
      else if (target.pathname.startsWith('/paprika/compare/')) event = 'compare_open';
      else if (target.pathname.startsWith('/paprika/tools/')) event = 'tool_open';
    }
    return event ? tag.replace(/^<a\b/i, `<a data-analytics-event="${event}"`) : tag;
  });
}

export function readGAConfig(measurementId = process.env.GA_MEASUREMENT_ID || '') {
  const id = String(measurementId).trim();
  if (!id) {
    return { enabled: false, origin: new URL(siteURL).origin, gaMeasurementId: '', gaPrivacyReviewed: false };
  }
  assert.match(id, /^G-[A-Z0-9]{4,32}$/, 'GA_MEASUREMENT_ID must be a public GA4 measurement ID (G-...)');
  return { enabled: true, origin: new URL(siteURL).origin, gaMeasurementId: id, gaPrivacyReviewed: true };
}

export function renderAnalyticsConfigScript(gaConfig, flaggrEnabled) {
  const payload = {
    enabled: Boolean(gaConfig?.enabled),
    origin: gaConfig?.origin || new URL(siteURL).origin,
    gaMeasurementId: gaConfig?.enabled ? gaConfig.gaMeasurementId : '',
    gaPrivacyReviewed: Boolean(gaConfig?.enabled && gaConfig?.gaPrivacyReviewed),
    flaggrEnabled: Boolean(flaggrEnabled),
  };
  return `// Public identifiers only; generated during public site build.\nwindow.PAPRIKA_ANALYTICS = Object.freeze(${JSON.stringify(payload, null, 2)});\n`;
}

export function instrumentPage(html, route, config, gaConfig = { enabled: false }) {
  const stripped = html
    .replace(/<!-- paprika-analytics:start -->[\s\S]*?<!-- paprika-analytics:end -->\n?/g, '')
    .replace(/^[ \t]*<link[^>]+href="[^"]*cookie-banner\.css[^"]*"[^>]*>\r?\n?/gm, '')
    .replace(/^[ \t]*<script[^>]+src="[^"]*analytics-config\.js[^"]*"[^>]*><\/script>\r?\n?/gm, '')
    .replace(/^[ \t]*<script[^>]+src="[^"]*google-analytics\.js[^"]*"[^>]*><\/script>\r?\n?/gm, '');
  const clean = annotateAnalyticsLinks(stripped, route);
  const hasFlaggr = Boolean(config && config.siteId);
  const hasGA = Boolean(gaConfig && gaConfig.enabled);
  if ((!hasFlaggr && !hasGA) || route === '404.html' || route === 'charts/') return clean;
  const prefix = route.endsWith('.html') ? './' : assetPrefix(route);
  const lines = [
    '<!-- paprika-analytics:start -->',
    `<link rel="stylesheet" href="${prefix}cookie-banner.css?v=consent-1"/>`,
    `<script src="${prefix}analytics-config.js?v=consent-1" defer></script>`,
    `<script src="${prefix}google-analytics.js?v=consent-1" defer></script>`,
  ];
  if (hasFlaggr) {
    lines.push(`<script id="paprika-analytics" defer src="${prefix}analytics.js?v=flaggr-2" data-site-id="${config.siteId}"></script>`);
  }
  lines.push('<!-- paprika-analytics:end -->\n');
  assert.ok(clean.includes('</head>'), `Missing head in ${route || '/'}`);
  return clean.replace('</head>', `${lines.join('\n')}</head>`);
}

export function validateManifest(manifest) {
  const routes = new Set();
  const sources = new Set();
  if (manifest.comparisons === undefined) manifest.comparisons = [];
  assert.ok(Array.isArray(manifest.comparisons), 'comparisons must be a list when provided');
  for (const kind of ['docs', 'posts', 'comparisons']) {
    if (kind !== 'comparisons') {
      assert.ok(Array.isArray(manifest[kind]) && manifest[kind].length, `${kind} must be a non-empty list`);
    }
    for (const item of manifest[kind]) {
      assert.match(item.slug, /^[a-z0-9]+(?:-[a-z0-9]+)*$/, `Invalid slug: ${item.slug}`);
      for (const key of ['title', 'description', 'source', kind === 'posts' ? 'category' : 'section']) {
        assert.ok(typeof item[key] === 'string' && item[key].trim(), `${item.slug} needs ${key}`);
      }
      assert.ok(!isAbsolute(item.source), 'Source paths must be repository-relative');
      const absoluteSource = insideRepository(item.source);
      assert.equal(relative(repoRoot, absoluteSource).split(sep).join('/'), item.source, 'Source paths must be normalized');
      assert.match(item.source, /\.md$/, 'Public content sources must be Markdown');
      item.kind = kind === 'docs' ? 'docs' : kind === 'posts' ? 'blog' : 'compare';
      item.route = `${item.kind}/${item.slug}/`;
      assert.ok(!routes.has(item.route), `Duplicate route: ${item.route}`);
      assert.ok(!sources.has(item.source), `Duplicate source: ${item.source}`);
      routes.add(item.route);
      sources.add(item.source);
      if (kind === 'posts') {
        assert.match(item.date, /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/, `${item.slug} needs a UTC publication timestamp`);
        const date = new Date(item.date);
        assert.ok(!Number.isNaN(date.valueOf()) && date.toISOString() === item.date.replace('Z', '.000Z'), `Invalid publication date: ${item.date}`);
      }
      if (kind === 'posts') {
        assert.ok(item.cover && typeof item.cover === 'object', `${item.slug} needs an editorial cover`);
        assert.match(item.cover.src, /^editorial\/[a-z0-9-]+\.svg$/, 'Editorial covers must be local SVG assets');
        for (const key of ['alt', 'caption']) {
          assert.ok(typeof item.cover[key] === 'string' && item.cover[key].trim(), `${item.slug} cover needs ${key}`);
        }
        const artwork = readFileSync(insideRepository(`landing/${item.cover.src}`), 'utf8');
        assert.ok(artwork.length >= 500 && artwork.length < 200_000, `Invalid cover size: ${item.cover.src}`);
        assert.match(artwork, /^<svg\b[^>]*\bviewBox="0 0 1200 675"/, `Cover needs a 1200×675 viewBox: ${item.cover.src}`);
        assert.doesNotMatch(artwork, /<(?:script|foreignObject|image)\b/i, `Cover must be self-contained and inert: ${item.cover.src}`);
      }
      assert.ok(item.image && typeof item.image === 'object', `${item.slug} needs an article image`);
      for (const key of ['alt', 'caption']) {
        assert.ok(typeof item.image[key] === 'string' && item.image[key].trim(), `${item.slug} image needs ${key}`);
      }
      for (const image of [item.image, item.image.mobile]) {
        assert.ok(image && typeof image.src === 'string', `${item.slug} needs desktop and mobile images`);
        assert.match(image.src, /^article-images\/[a-z0-9-]+\.png$/, 'Article image paths must be local PNG assets');
        const bytes = readFileSync(insideRepository(`landing/${image.src}`));
        assert.ok(bytes.subarray(0, 8).equals(Buffer.from([137, 80, 78, 71, 13, 10, 26, 10])) && bytes.length >= 24, `Invalid PNG: ${image.src}`);
        assert.equal(image.width, bytes.readUInt32BE(16), `Wrong image width: ${image.src}`);
        assert.equal(image.height, bytes.readUInt32BE(20), `Wrong image height: ${image.src}`);
        assert.ok(image.width * image.height >= 50_000, `Article image is too small: ${image.src}`);
      }
    }
  }
  return manifest;
}

export function stagingDestination(output) {
  assert.ok(typeof output === 'string' && output.trim(), 'A staging output directory is required');
  const requested = resolve(output);
  let existing = requested;
  while (!existsSync(existing)) existing = dirname(existing);
  const destination = resolve(realpathSync(existing), relative(existing, requested));
  const realRepository = realpathSync(repoRoot);
  const realLanding = realpathSync(landingRoot);
  const relativeRepository = relative(destination, realRepository);
  const containsRepository = relativeRepository === '' || (!relativeRepository.startsWith(`..${sep}`) && relativeRepository !== '..' && !isAbsolute(relativeRepository));
  assert.ok(!containsRepository, 'Staging output must not be the repository or one of its ancestors');
  assert.ok(destination !== realLanding && !destination.startsWith(`${realLanding}${sep}`), 'Build into a staging directory outside landing sources');
  if (existsSync(destination)) assert.ok(statSync(destination).isDirectory(), 'Staging output must be a directory');
  return destination;
}

/** Resolve source links once, rather than letting Markdown-relative paths leak into public routes. */
export function rewriteURL(href, source, route, sourceRoutes, assets = new Map(), image = false) {
  if (!href || href.startsWith('#')) return href;
  const prefix = assetPrefix(route);
  let target;
  let suffix = '';
  let parsed;
  try { parsed = new URL(href); } catch { /* A repository-relative path is expected. */ }
  if (parsed) {
    if (!['http:', 'https:', 'mailto:'].includes(parsed.protocol)) return '';
    if (image && !['http:', 'https:'].includes(parsed.protocol)) return '';
    if (parsed.origin === 'https://github.com' && parsed.pathname.startsWith('/paprikacd/paprika/blob/master/')) {
      target = decodeURIComponent(parsed.pathname.slice('/paprikacd/paprika/blob/master/'.length));
      suffix = parsed.search + parsed.hash;
    } else if (parsed.origin === 'https://raw.githubusercontent.com' && parsed.pathname.startsWith('/paprikacd/paprika/master/')) {
      target = decodeURIComponent(parsed.pathname.slice('/paprikacd/paprika/master/'.length));
      suffix = parsed.search + parsed.hash;
    } else if (parsed.origin === new URL(siteURL).origin && parsed.pathname.startsWith('/paprika/')) {
      return `${prefix}${parsed.pathname.slice('/paprika/'.length)}${parsed.search}${parsed.hash}`;
    } else {
      return href;
    }
  } else {
    if (href.startsWith('//') || /[\u0000-\u001f\u007f\\]/.test(href)) return '';
    if (href.startsWith('/paprika/')) return `${prefix}${href.slice('/paprika/'.length)}`;
    // The renderer explains these as routes on the reader's configured server.
    if (href.startsWith('/')) return '';
    const fragmentIndex = href.search(/[?#]/);
    const pathname = fragmentIndex < 0 ? href : href.slice(0, fragmentIndex);
    suffix = fragmentIndex < 0 ? '' : href.slice(fragmentIndex);
    target = relative(repoRoot, resolve(repoRoot, dirname(source), decodeURIComponent(pathname))).split(sep).join('/');
  }
  const absolute = insideRepository(target);
  if (sourceRoutes.has(target) && !image && !/^\?/.test(suffix)) {
    // Line anchors refer to source, not to a rendered section.
    if (/^#L\d+(?:-L\d+)?$/.test(suffix)) return sourceURL(target) + suffix;
    return `${prefix}${sourceRoutes.get(target)}${suffix}`;
  }
  if (image && existsSync(absolute) && statSync(absolute).isFile()) {
    assert.match(target, /\.(?:png|jpe?g|gif|webp|avif|svg)$/i, `Unsupported documentation image: ${target}`);
    assets.set(target, absolute);
    return `${prefix}content-assets/${encodePath(target)}${suffix}`;
  }
  const kind = existsSync(absolute) && statSync(absolute).isDirectory() ? 'tree' : 'blob';
  return `${repositoryURL}/${kind}/master/${encodePath(target)}${suffix}`;
}

function inlineText(tokens = []) {
  return tokens.map((token) => token.type === 'image' ? inlineText(token.children) : token.children ? inlineText(token.children) : token.content || '').join('');
}

export function renderDocument(item, sourceRoutes, assets = new Map(), markdown = readFileSync(insideRepository(item.source), 'utf8')) {
  const parser = new MarkdownIt({ html: false, linkify: false, typographer: false });
  const slugger = new GithubSlugger();
  const toc = [];
  let headingID = item.slug;
  let firstHeading = true;
  let codeCount = 0;
  let tableCount = 0;
  let mdxCounter = 0;
  const resolveImage = (rawSrc) => {
    const url = rewriteURL(rawSrc, item.source, item.route, sourceRoutes, assets, true);
    let filePath = null;
    if (url && !/^https?:\/\//i.test(rawSrc) && !rawSrc.startsWith('/')) {
      const clean = rawSrc.split(/[?#]/)[0];
      const target = relative(repoRoot, resolve(repoRoot, dirname(item.source), decodeURIComponent(clean))).split(sep).join('/');
      const candidate = insideRepository(target);
      if (existsSync(candidate) && statSync(candidate).isFile()) filePath = candidate;
    }
    return { url, filePath };
  };
  const renderInner = (snippet) => {
    if (!snippet || !snippet.trim()) return '';
    const innerTokens = parser.parse(snippet, {});
    for (let i = 0; i < innerTokens.length; i += 1) {
      const tok = innerTokens[i];
      if (tok.type === 'heading_open') {
        const label = inlineText(innerTokens[i + 1]?.children);
        tok.attrSet('id', slugger.slug(label));
        if (tok.tag === 'h1') {
          tok.tag = 'h2';
          innerTokens[i + 2].tag = 'h2';
        }
      }
    }
    return parser.renderer.render(innerTokens, parser.options, {});
  };
  registerMdxComponents(parser, {
    item,
    escapeHTML,
    resolveLink: (href) => rewriteURL(href, item.source, item.route, sourceRoutes, assets),
    resolveImage,
    renderInner,
    nextId: (prefix) => `${prefix}-${++mdxCounter}`,
  });
  const tokens = parser.parse(markdown, {});
  const contentTokens = [];
  for (let index = 0; index < tokens.length; index += 1) {
    const token = tokens[index];
    if (token.type === 'heading_open') {
      const inline = tokens[index + 1];
      const label = inlineText(inline.children);
      const id = slugger.slug(label);
      token.attrSet('id', id);
      if (token.tag === 'h1' && firstHeading) {
        headingID = id;
        firstHeading = false;
        index += 2;
        continue;
      }
      if (token.tag === 'h1') {
        token.tag = 'h2';
        tokens[index + 2].tag = 'h2';
      }
      if (['h2', 'h3'].includes(token.tag)) toc.push({ id, title: label, level: Number(token.tag.slice(1)) });
    }
    contentTokens.push(token);
  }
  const defaultLink = parser.renderer.rules.link_open || ((renderTokens, index, options, _env, renderer) => renderer.renderToken(renderTokens, index, options));
  parser.renderer.rules.link_open = (renderTokens, index, options, env, renderer) => {
    const token = renderTokens[index];
    const href = token.attrGet('href');
    if (href.startsWith('/') && !href.startsWith('/paprika/') && !href.startsWith('//')) {
      const closing = renderTokens.slice(index + 1).find((candidate) => candidate.type === 'link_close');
      closing.meta = { productRoute: href };
      return '<span class="product-route-reference">';
    }
    token.attrSet('href', rewriteURL(href, item.source, item.route, sourceRoutes, assets));
    return defaultLink(renderTokens, index, options, env, renderer);
  };
  parser.renderer.rules.link_close = (renderTokens, index, options, _env, renderer) => {
    const route = renderTokens[index].meta?.productRoute;
    return route ? ` <span class="product-route-hint">(on your Paprika server: <code>${escapeHTML(route)}</code>)</span></span>` : renderer.renderToken(renderTokens, index, options);
  };
  const defaultImage = parser.renderer.rules.image;
  parser.renderer.rules.image = (renderTokens, index, options, env, renderer) => {
    const token = renderTokens[index];
    const originalImage = token.attrGet('src');
    token.attrSet('src', rewriteURL(originalImage, item.source, item.route, sourceRoutes, assets, true));
    // Reserve intrinsic dimensions for local editorial SVGs so lazy images
    // have a real layout box, can enter the viewport and avoid content shifts.
    if (/^\.\.\/\.\.\/editorial\/[a-z0-9-]+\.svg$/.test(originalImage)) {
      const imageSource = insideRepository('landing/' + originalImage.replace('../../', ''));
      const markup = readFileSync(imageSource, 'utf8');
      const dimensions = markup.match(/<svg\b[^>]*\bwidth="(\d+)"\s+height="(\d+)"/);
      assert.ok(dimensions, 'Editorial SVG needs explicit dimensions: ' + originalImage);
      token.attrSet('width', dimensions[1]);
      token.attrSet('height', dimensions[2]);
    }
    token.attrSet('loading', 'lazy');
    token.attrSet('decoding', 'async');
    return defaultImage(renderTokens, index, options, env, renderer);
  };
  parser.renderer.rules.fence = (renderTokens, index) => {
    const token = renderTokens[index];
    const directive = token.info.trim();
    if (directive.startsWith('paprika-')) {
      assert.equal(item.kind, 'blog', 'Interactive editorial directives are only allowed in blog articles');
      assert.equal(token.content.trim(), '', 'Editorial directives must not contain arbitrary HTML or content');
      if (/^paprika-dashboard (release|prometheus|layout|testing|mcp)$/.test(directive)) {
        return renderDashboardDemo(directive.split(' ')[1], assetPrefix(item.route)) + '\n';
      }
      if (/^paprika-gallery (charts|kubernetes-fleet|performance-workbench|distributed-systems)$/.test(directive)) {
        return renderGalleryPreview(directive.split(' ')[1], assetPrefix(item.route)) + '\n';
      }
      throw new Error('Unknown editorial directive in ' + item.slug + ': ' + directive);
    }
    const language = directive.split(/\s+/)[0].replace(/[^a-zA-Z0-9_+-]/g, '');
    const label = language === 'mermaid' ? 'Diagram source' : language || 'Text';
    codeCount += 1;
    return `<div class="code-block" data-code-block><div class="code-toolbar"><span class="code-language">${escapeHTML(label)}</span></div><pre tabindex="0" aria-label="${escapeHTML(label)} code example ${codeCount}"><code${language ? ` class="language-${escapeHTML(language)}"` : ''}>${escapeHTML(token.content)}</code></pre></div>\n`;
  };
  parser.renderer.rules.table_open = () => {
    tableCount += 1;
    return `<div class="table-scroll" role="region" aria-label="Table ${tableCount}, scroll horizontally if needed" tabindex="0"><table>\n`;
  };
  parser.renderer.rules.table_close = () => '</table></div>\n';
  const html = parser.renderer.render(contentTokens, parser.options, {});
  const text = tokens.filter((token) => ['inline', 'fence', 'code_block', 'paprika_mdx_component'].includes(token.type))
    .map((token) => token.children ? inlineText(token.children) : token.content).join(' ').replace(/\s+/g, ' ').trim();
  return { html, toc, headingID, text, readingMinutes: Math.max(1, Math.ceil(text.split(/\s+/).length / 220)) };
}

function breadcrumbHTML(items, prefix) {
  return `<nav class="breadcrumbs" aria-label="Breadcrumb"><ol>${items.map((item, index) => `<li>${index < items.length - 1 ? `<a href="${escapeHTML(`${prefix}${item.route}`)}">${escapeHTML(item.name)}</a>` : `<span aria-current="page">${escapeHTML(item.name)}</span>`}${index < items.length - 1 ? '<span aria-hidden="true">/</span>' : ''}</li>`).join('')}</ol></nav>`;
}

function header(prefix, active) {
  const navItems = [
    ['Product', `${prefix}#deployment`, 'product'],
    ['Docs', `${prefix}docs/`, 'docs'],
    ['Dashboards', `${prefix}#dashboards`, 'dashboards'],
    ['Charts', `${prefix}charts/#charts`, 'charts'],
    ['Blog', `${prefix}blog/`, 'blog'],
    ['Get started', `${prefix}docs/getting-started/`, 'start'],
  ];
  const links = navItems.map(([label, href, section]) => `<a href="${href}"${active === section ? ' aria-current="page"' : ''}>${label}</a>`).join('');
  return `<a href="#main-content" class="skip-link">Skip to main content</a>
<header class="masthead nav"><div class="masthead-inner shell"><a href="${prefix}" class="wordmark" aria-label="Paprika home"><img src="${prefix}paprika-mark.png" width="35" height="35" alt=""/><span>Paprika</span></a><nav class="nav-links" aria-label="Main navigation">${links}<details class="mobile-menu"><summary>Menu</summary><div class="mobile-menu-links">${links}</div></details><a href="${repositoryURL}" class="nav-action">GitHub <span aria-hidden="true">↗</span></a></nav></div></header>`;
}

function editorialEyebrow(prefix, label) {
  return `<div class="editorial-eyebrow"><img src="${prefix}paprika-mark.png" alt="" width="24" height="24"/><span>${escapeHTML(label)}</span></div>`;
}

function footer(prefix) {
  return `<footer class="content-footer"><div class="shell"><a href="${prefix}" class="footer-brand"><img src="${prefix}paprika-mark.png" alt="" width="34" height="34"/><span>Paprika</span></a><p>Open source Kubernetes delivery and observability.</p><nav aria-label="Footer"><a href="${prefix}kubernetes/">Kubernetes</a><a href="${prefix}compare/">Compare</a><a href="${prefix}tools/">Tools</a><a href="${prefix}examples/">Examples</a><a href="${prefix}docs/">Documentation</a><a href="${prefix}blog/">Engineering blog</a><a href="${prefix}feed.xml">RSS feed</a><a href="${repositoryURL}">GitHub</a><a href="${repositoryURL}/blob/master/LICENSE">Apache 2.0</a></nav></div></footer>`;
}

function page({ route, title, description, active, body, article, listing, breadcrumbs, noindex = false, fileRoute = false, extraHead = '' }) {
  const prefix = fileRoute ? './' : assetPrefix(route);
  const canonical = publicURL(route);
  const structured = pageStructuredData({ route, title, description, article, listing, breadcrumbs });
  const preview = article?.image ? publicURL(article.image.src) : socialImage;
  const previewAlt = article?.image?.alt || 'Paprika console showing synthetic application data';
  return `<!DOCTYPE html>
<html lang="en"><head>
<meta charset="utf-8"/>
<meta name="viewport" content="width=device-width, initial-scale=1"/>
<title>${escapeHTML(title)}</title>
<meta name="description" content="${escapeHTML(description)}"/>
${noindex ? '<meta name="robots" content="noindex"/>' : ''}
<link rel="canonical" href="${canonical}"/>
<link rel="icon" type="image/png" href="${prefix}paprika-mark.png"/>
<meta name="theme-color" content="#1d2d3d"/>
<meta property="og:site_name" content="Paprika"/>
<meta property="og:type" content="${active === 'blog' && route !== 'blog/' ? 'article' : 'website'}"/>
<meta property="og:title" content="${escapeHTML(title)}"/>
<meta property="og:description" content="${escapeHTML(description)}"/>
<meta property="og:url" content="${canonical}"/>
<meta property="og:image" content="${preview}"/>
<meta property="og:image:alt" content="${escapeHTML(previewAlt)}"/>
${article?.image ? `<meta property="og:image:width" content="${article.image.width}"/><meta property="og:image:height" content="${article.image.height}"/><meta property="og:image:type" content="image/png"/>` : ''}
${article?.date ? `<meta property="article:published_time" content="${article.date}"/>` : ''}
<meta name="twitter:card" content="summary_large_image"/>
<meta name="twitter:title" content="${escapeHTML(title)}"/>
<meta name="twitter:description" content="${escapeHTML(description)}"/>
<meta name="twitter:image" content="${preview}"/>
<meta name="twitter:image:alt" content="${escapeHTML(previewAlt)}"/>
<link rel="alternate" type="application/rss+xml" title="Paprika engineering blog" href="${prefix}feed.xml"/>
<link rel="preconnect" href="https://fonts.googleapis.com"/>
<link rel="preconnect" href="https://fonts.gstatic.com" crossorigin/>
<link href="https://fonts.googleapis.com/css2?family=Barlow:wght@400;500;600;700&amp;family=Barlow+Condensed:wght@400;500;600;700&amp;display=swap" rel="stylesheet"/>
<link rel="stylesheet" href="${prefix}site.css?v=public-content-1"/>
<link rel="stylesheet" href="${prefix}content.css?v=mdx-components-1"/>
${article?.kind === 'blog' ? `<link rel="stylesheet" href="${prefix}article-demos.css?v=editorial-lab-1"/>` : ''}
<script type="application/ld+json">${jsonScript(structured)}</script>
<script src="${prefix}content.js?v=mdx-components-1" defer></script>
${article?.kind === 'blog' ? `<script src="${prefix}article-demos.js?v=editorial-lab-1" type="module"></script>` : ''}
${extraHead}
</head><body class="content-page">
${header(prefix, active)}
${body}
${footer(prefix)}
</body></html>\n`;
}

function articleSidebar(docs, current, prefix) {
  const sections = [...new Set(docs.map((item) => item.section))];
  return `<aside class="docs-sidebar"><nav aria-label="Documentation">${sections.map((section) => `<section><h2>${escapeHTML(section)}</h2><ul>${docs.filter((item) => item.section === section).map((item) => `<li><a href="${prefix}${item.route}"${item.slug === current.slug ? ' aria-current="page"' : ''}>${escapeHTML(item.title)}</a></li>`).join('')}</ul></section>`).join('')}</nav></aside>`;
}

function compareSidebar(comparisons, current, prefix) {
  return `<aside class="docs-sidebar"><nav aria-label="Comparisons"><section><h2>Comparisons</h2><ul>${comparisons.map((item) => `<li><a href="${prefix}${item.route}"${item.slug === current.slug ? ' aria-current="page"' : ''}>${escapeHTML(item.title)}</a></li>`).join('')}</ul></section><section><h2>Related resources</h2><ul><li><a href="${prefix}kubernetes/">Kubernetes pillar hub</a></li><li><a href="${prefix}tools/">Interactive delivery tools</a></li><li><a href="${prefix}examples/">Runnable Kind examples</a></li><li><a href="${prefix}docs/gitops-interoperability/">GitOps coexistence guide</a></li><li><a href="${prefix}docs/production-credibility/">Verification &amp; maturity</a></li></ul></section></nav></aside>`;
}

function articlePage(item, document, manifest) {
  const prefix = assetPrefix(item.route);
  const blog = item.kind === 'blog';
  const compare = item.kind === 'compare';
  const groupLabel = blog ? 'Blog' : compare ? 'Compare' : 'Docs';
  const breadcrumbs = [{ name: 'Paprika', route: '' }, { name: groupLabel, route: `${item.kind}/` }, { name: item.title, route: item.route }];
  const list = blog ? manifest.posts : compare ? manifest.comparisons : manifest.docs.filter((doc) => doc.section === item.section);
  const index = list.indexOf(item);
  const previous = list[index - 1];
  const next = list[index + 1];
  const { image } = item;
  const editorialCover = blog ? `<figure class="editorial-cover"><img src="${prefix}${item.cover.src}" alt="${escapeHTML(item.cover.alt)}" width="1200" height="675" decoding="async" fetchpriority="high"/><figcaption>${escapeHTML(item.cover.caption)}</figcaption></figure>` : '';
  const figure = `<figure class="article-figure"><picture><source media="(max-width: 600px)" srcset="${prefix}${image.mobile.src}" width="${image.mobile.width}" height="${image.mobile.height}"/><img src="${prefix}${image.src}" alt="${escapeHTML(image.alt)}" width="${image.width}" height="${image.height}" decoding="async"/></picture><figcaption><span>${escapeHTML(image.caption)}</span> <a href="${prefix}${image.src}">Open full-size diagram</a></figcaption></figure>`;
  const illustratedBody = document.html.startsWith('<p>') && document.html.includes('</p>')
    ? document.html.replace('</p>', () => `</p>${figure}`) : figure + document.html;
  const toc = `<aside class="article-toc"><details><summary>On this page</summary><nav aria-label="On this page"><ol>${document.toc.map((heading) => `<li class="toc-level-${heading.level}"><a href="#${escapeHTML(heading.id)}">${escapeHTML(heading.title)}</a></li>`).join('')}</ol></nav></details></aside>`;
  const sidebar = blog ? '' : compare ? compareSidebar(manifest.comparisons, item, prefix) : articleSidebar(manifest.docs, item, prefix);
  const eyebrow = blog ? 'Paprika / Engineering' : compare ? 'Paprika / Comparisons' : 'Paprika / Guides';
  const unit = blog ? 'article' : compare ? 'comparison' : 'guide';
  const allLabel = blog ? 'engineering articles' : compare ? 'comparisons' : 'documentation';
  const fallbackHref = blog ? 'docs/' : compare ? 'kubernetes/' : 'blog/';
  const fallbackLabel = blog ? 'Read the documentation' : compare ? 'Explore Kubernetes hub' : 'Read the engineering blog';
  const body = `<div class="shell article-breadcrumbs">${breadcrumbHTML(breadcrumbs, prefix)}</div>
<div class="article-layout${blog ? ' article-layout--blog' : ''} shell">
${sidebar}
${toc}
<main id="main-content" class="article-main" tabindex="-1"><article>
<header class="article-header">${editorialEyebrow(prefix, eyebrow)}<h1 id="${escapeHTML(document.headingID)}">${escapeHTML(item.title)}</h1><p class="article-description">${escapeHTML(item.description)}</p><div class="article-meta"><span>${blog ? 'By' : 'Maintained by'} <a rel="author" href="${repositoryURL}">Paprika maintainers</a></span><span class="article-section">${escapeHTML(blog ? item.category : item.section)}</span>${blog ? `<time datetime="${item.date}">${dateLabel(item.date)}</time><span>${document.readingMinutes} min read</span>` : ''}<a href="${sourceURL(item.source)}">View source on GitHub <span aria-hidden="true">↗</span></a></div></header>
${editorialCover}
<div class="prose">${illustratedBody}</div>
</article>
<nav class="article-next" aria-label="More ${allLabel}">${previous ? `<a href="${prefix}${previous.route}" rel="prev"><span>Previous ${unit}</span><strong>${escapeHTML(previous.title)}</strong></a>` : `<a href="${prefix}${item.kind}/"><span>Browse</span><strong>All ${allLabel}</strong></a>`}${next ? `<a href="${prefix}${next.route}" rel="next"><span>Next ${unit}</span><strong>${escapeHTML(next.title)}</strong></a>` : `<a href="${prefix}${fallbackHref}"><span>Keep exploring</span><strong>${fallbackLabel}</strong></a>`}</nav>
</main></div>`;
  return page({
    route: item.route, active: item.kind,
    title: `${item.title} · Paprika ${blog ? 'engineering' : compare ? 'comparisons' : 'docs'}`,
    description: item.description, body,
    breadcrumbs, article: item,
  });
}

function docsIndex(manifest) {
  const title = 'Paprika documentation';
  const description = 'Install Paprika, deliver applications to Kubernetes, connect telemetry, and build dashboards with practical guides and API references.';
  const sections = [...new Set(manifest.docs.map((item) => item.section))];
  const breadcrumbs = [{ name: 'Paprika', route: '' }, { name: 'Documentation', route: 'docs/' }];
  const body = `<main id="main-content" tabindex="-1"><header class="content-hero shell">${breadcrumbHTML(breadcrumbs, '../')}${editorialEyebrow('../', 'Paprika / Documentation')}<h1>Paprika documentation</h1><p>${description}</p><a class="btn" href="./getting-started/">Deploy your first Application</a></header>
<div class="content-index shell">
<section class="docs-search" aria-label="Find documentation" data-docs-search hidden><form role="search"><label for="docs-query">Search documentation</label><div class="search-field"><input id="docs-query" name="q" type="search" placeholder="Try promotion, Prometheus, or MCP" autocomplete="off" enterkeyhint="search"/><button type="button" data-search-clear hidden aria-label="Clear search">Clear</button></div></form><p class="search-status" role="status" aria-live="polite" aria-atomic="true"></p><div class="search-results" hidden></div></section>
<div class="docs-directory">${sections.map((section) => `<section class="doc-group" aria-labelledby="group-${section.toLowerCase()}"><div class="doc-group-heading"><h2 id="group-${section.toLowerCase()}">${escapeHTML(section)}</h2><p>${escapeHTML(sectionDescriptions[section] || '')}</p></div><ul class="doc-list">${manifest.docs.filter((item) => item.section === section).map((item) => `<li><a class="doc-link" href="./${item.slug}/"><h3>${escapeHTML(item.title)}</h3><p>${escapeHTML(item.description)}</p><span aria-hidden="true">↗</span></a></li>`).join('')}</ul></section>`).join('')}</div>
<noscript><p class="search-note">Browse the guides above. Search is available when JavaScript is enabled.</p></noscript>
</div></main>`;
  return page({ route: 'docs/', active: 'docs', title, description, body, breadcrumbs, listing: manifest.docs });
}

function dashboardPosts(manifest) {
  return manifest.posts.filter((post) => post.category === 'Dashboarding')
    .sort((left, right) => right.date.localeCompare(left.date));
}

function blogIndex(manifest, rendered) {
  const title = 'Kubernetes, observability and dashboarding articles · Paprika engineering';
  const breadcrumbs = [{ name: 'Paprika', route: '' }, { name: 'Engineering blog', route: 'blog/' }];
  const description = 'Practical guides for Kubernetes release dashboards, Prometheus queries, dashboard UX, MCP authoring and deployment operations.';
  const topicCards = dashboardPosts(manifest).slice(0, 3).map((post) => `<li>
    <a class="topic-article" href="./${post.slug}/" aria-label="Read ${escapeHTML(post.title)}">
      <img src="../${post.cover.src}" alt="" width="1200" height="675" loading="lazy" decoding="async"/>
      <span class="topic-article-content"><small>Dashboarding · ${rendered.get(post.source).readingMinutes} min</small><strong>${escapeHTML(post.title)}</strong></span>
    </a>
  </li>`).join('');
  const cards = [...manifest.posts].sort((left, right) => right.date.localeCompare(left.date)).map((post) => {
    const route = `./${post.slug}/`;
    return `<li><article class="post-card">
      <a class="post-cover" href="${route}" aria-label="Read ${escapeHTML(post.title)}"><img src="../${post.cover.src}" alt="" width="1200" height="675" loading="lazy" decoding="async"/></a>
      <div class="post-card-body">
        <div class="post-meta"><span>${escapeHTML(post.category)}</span><time datetime="${post.date}">${dateLabel(post.date)}</time><span>${rendered.get(post.source).readingMinutes} min read</span></div>
        <div class="post-copy"><h2><a href="${route}">${escapeHTML(post.title)}</a></h2><p>${escapeHTML(post.description)}</p><a class="link-arrow" href="${route}" aria-label="Read ${escapeHTML(post.title)}">Read article</a></div>
      </div>
    </article></li>`;
  }).join('');
  const body = `<main id="main-content" tabindex="-1">
    <header class="content-hero shell">${breadcrumbHTML(breadcrumbs, '../')}${editorialEyebrow('../', 'Paprika / Engineering journal')}<h1>Engineering notes on Kubernetes and observability.</h1><p>${description}</p><a href="../feed.xml" class="link-arrow">Subscribe with RSS</a></header>
    <div class="content-index shell">
      <section class="blog-topic-hub" aria-labelledby="dashboarding-topic-title">
        <div class="blog-topic-heading"><div><span class="topic-kicker">Featured subject / Dashboarding</span><h2 id="dashboarding-topic-title">From query to dashboard.</h2>
        <p>How to select signals, build reliable PromQL, arrange readable panels and verify the result in a real browser.</p></div>
        <a href="../charts/#charts" class="link-arrow">Explore chart gallery</a></div>
        <ol class="topic-article-list">${topicCards}</ol>
      </section>
      <section aria-labelledby="all-engineering-title"><h2 id="all-engineering-title" class="blog-index-heading">All engineering articles</h2><ol class="post-list">${cards}</ol></section>
      <section class="blog-next"><h2>Put it into practice.</h2><p>Articles link to maintained implementation and guides. Explore synthetic dashboard examples, then bind their queries to real data sources.</p><a href="../docs/dashboards/" class="btn">Read dashboards guide</a></section>
    </div></main>`;
  return page({ route: 'blog/', active: 'blog', title, description, body, breadcrumbs, listing: [...manifest.posts].sort((left, right) => right.date.localeCompare(left.date)) });
}

function compareIndex(manifest) {
  const title = 'Compare Kubernetes CD tools · Paprika comparisons';
  const description = 'Evidence-backed comparisons of Paprika against Argo CD, Flux CD, Argo Rollouts, and Flagger, plus independent Argo CD vs Flux and Kubernetes CD landscape guides.';
  const breadcrumbs = [{ name: 'Paprika', route: '' }, { name: 'Compare', route: 'compare/' }];
  const direct = manifest.comparisons.filter((item) => ['argocd', 'fluxcd', 'argo-rollouts', 'flagger'].includes(item.slug));
  const landscape = manifest.comparisons.filter((item) => !['argocd', 'fluxcd', 'argo-rollouts', 'flagger'].includes(item.slug));
  const renderList = (entries) => entries.map((item) => `<li><a class="doc-link" href="./${item.slug}/"><h3>${escapeHTML(item.title)}</h3><p>${escapeHTML(item.description)}</p><span aria-hidden="true">↗</span></a></li>`).join('');
  const body = `<main id="main-content" tabindex="-1">
<header class="content-hero shell">${breadcrumbHTML(breadcrumbs, '../')}${editorialEyebrow('../', 'Paprika / Comparisons')}<h1>Compare Kubernetes continuous delivery tools.</h1><p>${description}</p><div class="hero-actions"><a class="btn" href="../docs/gitops-interoperability/">Read GitOps coexistence guide</a><a class="link-arrow" href="../docs/production-credibility/">Verify maturity &amp; CI gates</a></div></header>
<div class="content-index shell">
<div class="tools-privacy-note"><strong>Evaluation standard:</strong> Every Paprika capability claim links to maintained source files and automated CI verification. Paprika is an early-stage <code>0.x</code> platform; mature CNCF projects like Argo CD and Flux CD remain safer defaults when proven production track record matters most.</div>
<div class="docs-directory">
  <section class="doc-group" aria-labelledby="compare-direct-heading"><div class="doc-group-heading"><h2 id="compare-direct-heading">Paprika vs GitOps &amp; rollout tools</h2><p>Head-to-head capability matrices separating verified features from experimental or unsupported items, with safe coexistence boundaries.</p></div><ul class="doc-list">${renderList(direct)}</ul></section>
  <section class="doc-group" aria-labelledby="compare-landscape-heading"><div class="doc-group-heading"><h2 id="compare-landscape-heading">Independent CD landscape guides</h2><p>Objective architectural comparisons and Kind evaluation frameworks independent of Paprika adoption.</p></div><ul class="doc-list">${renderList(landscape)}</ul></section>
</div>
<div class="hub-cta-strip"><strong>Test your rollout assumptions locally:</strong><a class="btn" href="../tools/">Open interactive K8s tools</a><a class="link-arrow" href="../examples/">Clone runnable Kind examples</a><a class="link-arrow" href="../kubernetes/">Browse Kubernetes pillar hub</a></div>
</div></main>`;
  return page({
    route: 'compare/', active: 'compare', title, description, body, breadcrumbs,
    listing: manifest.comparisons,
    extraHead: '<link rel="stylesheet" href="../k8s-tools.css?v=seo-tools-1"/>',
  });
}

function kubernetesHub() {
  const title = 'Kubernetes delivery, GitOps, rollouts and observability · Paprika';
  const description = 'Architecture pillar hub for Kubernetes deployment strategies, GitOps reconciliation, GitHub Actions CI/CD, Istio canary rollouts, observability dashboards, multi-cluster operations, and CD tool comparisons.';
  const breadcrumbs = [{ name: 'Paprika', route: '' }, { name: 'Kubernetes', route: 'kubernetes/' }];
  const clusters = [
    {
      eyebrow: 'Cluster 01 / Deployments',
      heading: 'Kubernetes deployment strategies',
      summary: 'Choose between RollingUpdate, Blue-Green, and Canary rollouts, size surge capacity against PDBs, and diagnose stuck rollouts.',
      links: [
        ['../docs/deploying-an-app/', 'Deploying an application end-to-end'],
        ['../docs/onboarding-a-new-app/', 'Onboarding a new app (golden-path checklist)'],
        ['../docs/rollout-strategies/', 'Deployment strategies & deterministic rollbacks'],
        ['../docs/rollbacks/', 'Rollbacks & release recovery guide'],
        ['../blog/kubernetes-deployment-strategies/', 'RollingUpdate, Blue-Green, and Canary strategies'],
        ['../tools/', 'Deployment YAML generator & surge calculator'],
      ],
    },
    {
      eyebrow: 'Cluster 02 / GitOps',
      heading: 'GitOps reconciliation and drift',
      summary: 'Separate workload health from desired-state drift, guard opt-in pruning, and partition ownership cleanly alongside Argo CD or Flux.',
      links: [
        ['../blog/gitops-for-kubernetes-practical-guide/', 'Practical GitOps for Kubernetes: desired state & security'],
        ['../blog/kubernetes-health-vs-drift/', 'Kubernetes health and drift answer different questions'],
        ['../blog/the-case-for-monolith-platform-orchestration/', 'The case for monolith platform orchestration'],
        ['../blog/kubernetes-drift-detection-and-safe-opt-in-pruning/', 'GitOps drift detection and safe opt-in pruning'],
        ['../docs/drift-and-prune/', 'Inspect Kubernetes drift and opt-in pruning'],
        ['../docs/gitops-interoperability/', 'Coexist safely with Argo CD and Flux'],
      ],
    },
    {
      eyebrow: 'Cluster 03 / CI/CD',
      heading: 'CI/CD and environment promotion',
      summary: 'Build immutable OCI digests in GitHub Actions and promote pinned Git commits across dev, staging, and production with explicit gates.',
      links: [
        ['../blog/kubernetes-cicd-github-actions/', 'Kubernetes CI/CD with SHA-pinned GitHub Actions'],
        ['../blog/promoting-pinned-revisions/', 'Promote tested Git revisions across environments'],
        ['../blog/isolated-kubernetes-sandboxes-for-ci-and-ai-agents/', 'Isolated Kubernetes sandboxes for untrusted CI & AI agents'],
        ['../docs/pipelines/', 'Configure Job-backed delivery Pipelines'],
        ['../docs/environment-promotion/', 'Environment promotion gates and approvals'],
      ],
    },
    {
      eyebrow: 'Cluster 04 / Progressive delivery',
      heading: 'Canary rollouts and traffic routing',
      summary: 'Route weighted Istio VirtualService and Gateway API traffic with Prometheus analysis that refuses to treat missing metrics as healthy.',
      links: [
        ['../blog/kubernetes-canary-deployments-istio/', 'Canary deployments with Istio and Gateway API'],
        ['../blog/canary-rollback-automation-gateway-api-istio-prometheus/', 'Automated canary rollbacks with Gateway API & fail-closed metrics'],
        ['../docs/canary/', 'Configure canary steps, intervals, and analysis'],
        ['../docs/analysis-templates/', 'Reusable HTTP & Prometheus AnalysisTemplates'],
        ['../docs/approval-gates/', 'Approval gates & stage promotion controls'],
        ['../compare/argo-rollouts/', 'Paprika vs Argo Rollouts'],
        ['../compare/flagger/', 'Paprika vs Flagger'],
      ],
    },
    {
      eyebrow: 'Cluster 05 / Observability',
      heading: 'Release observability and dashboards',
      summary: 'Bind release signals, Prometheus PromQL, correlated Loki logs, Pyroscope profiles, and OpenCost allocations in verified dashboards.',
      links: [
        ['../docs/monitoring-an-app/', 'Monitoring an application end-to-end'],
        ['../docs/linking-dashboards/', 'Linking dashboards to applications (covers rules)'],
        ['../docs/building-dashboards/', 'Building & authoring dashboards guide'],
        ['../docs/charts-reference/', 'Charts & visualization reference (36 chart types)'],
        ['../docs/stream-and-flight-recorder/', 'Paprika Stream & Flight Recorder guide'],
        ['../docs/incident-triage-workflow/', 'Unified incident triage workflow (TTD & TTR)'],
        ['../docs/health-checks/', 'Health checks & CEL probes guide'],
      ],
    },
    {
      eyebrow: 'Cluster 06 / Multi-cluster',
      heading: 'Multi-cluster and platform operations',
      summary: 'Isolate failure domains across staging and production rings, enforce AppProject tenancy quotas, and verify release provenance.',
      links: [
        ['../blog/multi-cluster-kubernetes-deployments/', 'Multi-cluster topologies, rings, and failure isolation'],
        ['../blog/multi-cluster-ring-promotions-without-blast-radius-contagion/', 'Multi-cluster ring promotions without fleet contagion'],
        ['../blog/single-binary-modular-monolith-vs-helm-operator-sprawl/', 'One binary, six deployments vs. operator sprawl'],
        ['../blog/kubernetes-platform-engineering-metrics-dora-ttd-ttr/', 'Measuring platform ROI: DORA, TTD, TTT, TTR & hops'],
        ['../docs/architecture-overview/', 'Control plane architecture & six modular roles'],
        ['../docs/self-healing/', 'Self-healing & thresholded health recovery'],
        ['../docs/disaster-recovery/', 'Disaster recovery & Velero CRD backups'],
        ['../docs/multi-cluster/', 'Direct and satellite multi-cluster delivery'],
      ],
    },
    {
      eyebrow: 'Cluster 07 / Comparisons',
      heading: 'Argo CD, Flux, and CD tool evaluations',
      summary: 'Independent architecture comparisons and objective decision frameworks covering CNCF GitOps tools and Paprika tradeoffs.',
      links: [
        ['../compare/argocd/', 'Paprika vs Argo CD'],
        ['../docs/migrating-from-argocd/', 'Migrating from Argo CD & Argo Rollouts runbook'],
        ['../blog/migrating-from-argocd-argo-rollouts-grafana-to-paprika/', 'Zero-downtime migration from Argo CD + Rollouts + Grafana'],
        ['../compare/fluxcd/', 'Paprika vs Flux CD'],
        ['../compare/kubernetes-cd-tools/', 'Open-source Kubernetes CD tools compared'],
        ['../docs/authentication-setup/', 'Authentication & RBAC setup guide (OIDC & CLI)'],
        ['../docs/mcp-guide/', 'MCP server & AI agent guide (/mcp & /observe/mcp)'],
      ],
    },
  ];
  const cards = clusters.map((cluster) => `<article class="pillar-card"><span class="pillar-eyebrow">${escapeHTML(cluster.eyebrow)}</span><h2>${escapeHTML(cluster.heading)}</h2><p>${escapeHTML(cluster.summary)}</p><ul>${cluster.links.map(([href, label]) => `<li><a href="${href}">${escapeHTML(label)}</a></li>`).join('')}</ul></article>`).join('');
  const body = `<main id="main-content" tabindex="-1">
<header class="content-hero shell">${breadcrumbHTML(breadcrumbs, '../')}${editorialEyebrow('../', 'Paprika / Kubernetes hub')}<h1>Kubernetes delivery, GitOps, rollouts and observability.</h1><p>${description}</p><div class="hero-actions"><a class="btn" href="../tools/">Launch interactive K8s tools</a><a class="link-arrow" href="../compare/">Compare CD tools</a><a class="link-arrow" href="../examples/">Run Kind examples</a></div></header>
<div class="content-index shell">
<div class="pillar-grid">${cards}</div>
<div class="hub-cta-strip"><strong>Ready to evaluate on a non-production cluster?</strong><a class="btn" href="../docs/getting-started/">Deploy your first Application</a><a class="link-arrow" href="../docs/growth-measurement/">Review site measurement &amp; privacy rules</a></div>
</div></main>`;
  return page({
    route: 'kubernetes/', active: 'kubernetes', title, description, body, breadcrumbs,
    extraHead: '<link rel="stylesheet" href="../k8s-tools.css?v=seo-tools-1"/>',
  });
}

function toolsPage() {
  const title = 'Interactive Kubernetes delivery tools · Paprika';
  const description = 'Run strictly client-side Kubernetes engineering tools in your browser: Deployment YAML generator, canary rollout simulator, desired-vs-observed manifest diff, and rollout surge capacity calculator.';
  const breadcrumbs = [{ name: 'Paprika', route: '' }, { name: 'Tools', route: 'tools/' }];
  const defaultYaml = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: orders-api
  namespace: prod
  labels:
    app.kubernetes.io/name: orders-api
spec:
  replicas: 3
  strategy:
    type: RollingUpdate
    rollingUpdate:
      maxSurge: 1
      maxUnavailable: 0
  selector:
    matchLabels:
      app.kubernetes.io/name: orders-api
  template:
    metadata:
      labels:
        app.kubernetes.io/name: orders-api
    spec:
      securityContext:
        runAsNonRoot: true
        seccompProfile:
          type: RuntimeDefault
      containers:
        - name: app
          image: ghcr.io/example/orders-api:1.14.2
          ports:
            - name: http
              containerPort: 8080
          resources:
            requests:
              cpu: "250m"
              memory: "256Mi"
            limits:
              cpu: "1"
              memory: "512Mi"`;
  const defaultDesired = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: checkout-api
  namespace: prod
spec:
  replicas: 4
  template:
    spec:
      containers:
        - name: api
          image: ghcr.io/example/checkout-api:2.4.1
          resources:
            requests:
              cpu: 250m
              memory: 256Mi`;
  const defaultObserved = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: checkout-api
  namespace: prod
spec:
  replicas: 2
  template:
    spec:
      containers:
        - name: api
          image: ghcr.io/example/checkout-api:2.4.0
          resources:
            requests:
              cpu: 250m
              memory: 512Mi`;
  const body = `<main id="main-content" tabindex="-1">
<header class="content-hero shell">${breadcrumbHTML(breadcrumbs, '../')}${editorialEyebrow('../', 'Paprika / Interactive tools')}<h1>Interactive Kubernetes delivery tools.</h1><p>${description}</p><div class="hero-actions"><a class="btn" href="../examples/">Clone runnable Kind examples</a><a class="link-arrow" href="../kubernetes/">Kubernetes delivery hub</a></div></header>
<div class="content-index shell">
<div class="tools-privacy-note"><strong>Strictly client-side execution:</strong> All manifest generation, canary simulations, YAML diffs, and surge calculations run locally inside your browser. Pasted manifests and parameters are never transmitted over the network or attached to analytics events.</div>
<section class="tools-workbench" data-k8s-tools aria-label="Interactive Kubernetes tools workbench">
<div class="tools-tablist" role="tablist" aria-label="Choose a Kubernetes tool">
  <button type="button" class="tools-tab is-active" role="tab" id="tool-tab-yaml" aria-controls="tool-panel-yaml" aria-selected="true" data-tool-tab="yaml">Deployment YAML Generator</button>
  <button type="button" class="tools-tab" role="tab" id="tool-tab-canary" aria-controls="tool-panel-canary" aria-selected="false" data-tool-tab="canary">Canary Rollout Simulator</button>
  <button type="button" class="tools-tab" role="tab" id="tool-tab-diff" aria-controls="tool-panel-diff" aria-selected="false" data-tool-tab="diff">Manifest Diff &amp; Risk Classifier</button>
  <button type="button" class="tools-tab" role="tab" id="tool-tab-capacity" aria-controls="tool-panel-capacity" aria-selected="false" data-tool-tab="capacity">Surge &amp; PDB Calculator</button>
</div>
<div class="tools-panel" role="tabpanel" id="tool-panel-yaml" aria-labelledby="tool-tab-yaml" data-tool-panel="yaml">
  <h2>Hardened Deployment &amp; PDB YAML generator</h2>
  <p>Generate a non-root, read-only-root-filesystem Deployment with startup/readiness/liveness probes, resource requests, and an optional PodDisruptionBudget.</p>
  <form id="tool-yaml-form">
    <div class="tools-grid">
      <label class="tools-field" for="yaml-name">Workload name<input id="yaml-name" name="name" value="orders-api"/></label>
      <label class="tools-field" for="yaml-namespace">Namespace<input id="yaml-namespace" name="namespace" value="prod"/></label>
      <label class="tools-field" for="yaml-image">Pinned container image<input id="yaml-image" name="image" value="ghcr.io/example/orders-api:1.14.2"/></label>
      <label class="tools-field" for="yaml-replicas">Replicas<input id="yaml-replicas" name="replicas" type="number" min="1" max="200" value="3"/></label>
      <label class="tools-field" for="yaml-port">Container port<input id="yaml-port" name="port" type="number" min="1" max="65535" value="8080"/></label>
      <label class="tools-field" for="yaml-strategy">Rollout strategy<select id="yaml-strategy" name="strategy"><option value="RollingUpdate" selected>RollingUpdate</option><option value="Recreate">Recreate</option></select></label>
      <label class="tools-field" for="yaml-max-surge">maxSurge<input id="yaml-max-surge" name="maxSurge" value="1"/></label>
      <label class="tools-field" for="yaml-max-unavail">maxUnavailable<input id="yaml-max-unavail" name="maxUnavailable" value="0"/></label>
      <label class="tools-field" for="yaml-cpu-req">CPU request<input id="yaml-cpu-req" name="cpuReq" value="250m"/></label>
      <label class="tools-field" for="yaml-mem-req">Memory request<input id="yaml-mem-req" name="memReq" value="256Mi"/></label>
      <label class="tools-field" for="yaml-cpu-lim">CPU limit<input id="yaml-cpu-lim" name="cpuLim" value="1"/></label>
      <label class="tools-field" for="yaml-mem-lim">Memory limit<input id="yaml-mem-lim" name="memLim" value="512Mi"/></label>
      <label class="tools-field-check" for="yaml-pdb"><input id="yaml-pdb" name="includePDB" type="checkbox" checked/> Include PodDisruptionBudget</label>
    </div>
    <div class="tools-actions"><button type="submit" class="btn">Validate manifest</button><button type="button" id="tool-yaml-copy" class="link-arrow">Copy YAML</button></div>
  </form>
  <div id="tool-yaml-warnings" aria-live="polite"></div>
  <div class="tools-output"><pre><code id="tool-yaml-output">${escapeHTML(defaultYaml)}</code></pre></div>
</div>
<div class="tools-panel" role="tabpanel" id="tool-panel-canary" aria-labelledby="tool-tab-canary" data-tool-panel="canary" hidden>
  <h2>Canary traffic step &amp; rollback simulator</h2>
  <p>Model weighted canary progression, error-rate breach aborts, and zero-traffic fail-closed guardrails before applying an Istio or Gateway API Stage.</p>
  <form id="tool-canary-form">
    <div class="tools-grid">
      <label class="tools-field" for="canary-weights">Traffic steps (% comma-separated)<input id="canary-weights" name="weights" value="10, 25, 50, 100"/></label>
      <label class="tools-field" for="canary-threshold">Max 5xx error threshold (%)<input id="canary-threshold" name="errorThresholdPct" type="number" step="0.1" min="0.1" value="1.0"/></label>
      <label class="tools-field" for="canary-baseline">Baseline error rate (%)<input id="canary-baseline" name="baselineErrorPct" type="number" step="0.1" min="0" value="0.2"/></label>
      <label class="tools-field" for="canary-inject-step">Inject fault at step (0 = none)<input id="canary-inject-step" name="injectErrorAtStep" type="number" min="0" max="10" value="2"/></label>
      <label class="tools-field" for="canary-inject-pct">Fault error rate (%)<input id="canary-inject-pct" name="injectedErrorPct" type="number" step="0.1" min="0" value="3.5"/></label>
      <label class="tools-field" for="canary-rps">Observed canary traffic (RPS)<input id="canary-rps" name="canaryRps" type="number" min="0" value="60"/></label>
    </div>
    <div class="tools-actions"><button type="submit" class="btn">Run canary simulation</button></div>
  </form>
  <div id="tool-canary-output" class="tools-output" aria-live="polite"></div>
</div>
<div class="tools-panel" role="tabpanel" id="tool-panel-diff" aria-labelledby="tool-tab-diff" data-tool-panel="diff" hidden>
  <h2>Desired vs observed Kubernetes manifest diff</h2>
  <p>Compare desired Git manifests against live cluster objects and classify drift across HIGH (image, security, RBAC), MEDIUM (replicas, resources, probes), and LOW risk fields.</p>
  <form id="tool-diff-form">
    <div class="tools-grid">
      <label class="tools-field" for="diff-desired">Desired manifest (Git YAML or JSON)<textarea id="diff-desired" name="desired">${escapeHTML(defaultDesired)}</textarea></label>
      <label class="tools-field" for="diff-observed">Observed manifest (live cluster YAML or JSON)<textarea id="diff-observed" name="observed">${escapeHTML(defaultObserved)}</textarea></label>
    </div>
    <div class="tools-actions"><button type="submit" class="btn">Classify drift</button></div>
  </form>
  <div id="tool-diff-output" class="tools-output" aria-live="polite"></div>
</div>
<div class="tools-panel" role="tabpanel" id="tool-panel-capacity" aria-labelledby="tool-tab-capacity" data-tool-panel="capacity" hidden>
  <h2>Rollout surge capacity &amp; PDB safety calculator</h2>
  <p>Calculate peak surge CPU/memory requests during RollingUpdate and catch PodDisruptionBudget configurations that deadlock voluntary node drains.</p>
  <form id="tool-capacity-form">
    <div class="tools-grid">
      <label class="tools-field" for="cap-replicas">Steady replicas<input id="cap-replicas" name="replicas" type="number" min="1" value="6"/></label>
      <label class="tools-field" for="cap-cpu">CPU request per pod<input id="cap-cpu" name="cpuReq" value="500m"/></label>
      <label class="tools-field" for="cap-mem">Memory request per pod<input id="cap-mem" name="memReq" value="512Mi"/></label>
      <label class="tools-field" for="cap-surge">maxSurge<input id="cap-surge" name="maxSurge" value="25%"/></label>
      <label class="tools-field" for="cap-unavail">maxUnavailable<input id="cap-unavail" name="maxUnavailable" value="0"/></label>
      <label class="tools-field" for="cap-pdb">PDB minAvailable<input id="cap-pdb" name="pdbMinAvailable" value="5"/></label>
    </div>
    <div class="tools-actions"><button type="submit" class="btn">Calculate rollout capacity</button></div>
  </form>
  <div id="tool-capacity-output" class="tools-output" aria-live="polite"></div>
</div>
</section>
<noscript><p class="search-note">Interactive calculations run strictly inside your browser when JavaScript is enabled. The starter Deployment manifest above remains readable without JavaScript.</p></noscript>
<div class="hub-cta-strip"><strong>Continue with guides and code:</strong><a class="link-arrow" href="../blog/kubernetes-deployment-strategies/">Deployment strategies guide</a><a class="link-arrow" href="../blog/kubernetes-canary-deployments-istio/">Istio canary guide</a><a class="link-arrow" href="../compare/">Compare CD tools</a></div>
</div></main>`;
  return page({
    route: 'tools/', active: 'tools', title, description, body, breadcrumbs,
    extraHead: '<link rel="stylesheet" href="../k8s-tools.css?v=seo-tools-1"/>\n<script type="module" src="../k8s-tools.js?v=seo-tools-1"></script>',
  });
}

function examplesPage() {
  const title = 'Runnable Kubernetes GitOps and canary examples · Paprika';
  const description = 'Clone and run four pinned-version Kubernetes examples on Kind: GitOps drift detection, Istio canary rollback, GitHub Actions release promotion, and multi-cluster stage recovery.';
  const breadcrumbs = [{ name: 'Paprika', route: '' }, { name: 'Examples', route: 'examples/' }];
  const examples = [
    {
      num: '01 / Kind GitOps & Drift',
      title: 'GitOps drift detection without auto-prune surprises',
      summary: 'Applies an Application manifest with opt-in pruning disabled, mutates live replicas to prove health and sync remain distinct, and previews prune candidates safely.',
      command: 'kubectl apply -f demo/paprika-examples/01-kind-gitops-drift/application.yaml',
      source: 'demo/paprika-examples/01-kind-gitops-drift/application.yaml',
      guide: '../docs/drift-and-prune/',
      guideLabel: 'Drift & prune guide',
    },
    {
      num: '02 / Canary & Rollback',
      title: 'Istio weighted canary with Prometheus error gate',
      summary: 'Steps traffic 10% → 25% → 50% → 100% with an analysis gate requiring observed canary traffic before promoting, aborting back to 0% canary on error spikes.',
      command: 'kubectl apply -f demo/paprika-examples/02-canary-istio-rollback/stage-canary.yaml',
      source: 'demo/paprika-examples/02-canary-istio-rollback/stage-canary.yaml',
      guide: '../docs/canary/',
      guideLabel: 'Canary rollout guide',
    },
    {
      num: '03 / GitHub Actions CI/CD',
      title: 'SHA-pinned GitHub Actions to immutable digest promotion',
      summary: 'Builds a digest-pinned OCI image via OIDC, writes the immutable reference cleanly, and verifies rollout health without running blind kubectl apply in CI.',
      command: 'cat demo/paprika-examples/03-github-actions-promote/workflow.yaml',
      source: 'demo/paprika-examples/03-github-actions-promote/workflow.yaml',
      guide: '../blog/kubernetes-cicd-github-actions/',
      guideLabel: 'GitHub Actions CI/CD guide',
    },
    {
      num: '04 / Multi-Cluster Rings',
      title: 'Ring-based staging to production recovery',
      summary: 'Isolates staging ring 1 from regional production clusters in ring 2, keeping accepted production releases intact while a failed candidate halts promotion.',
      command: 'kubectl apply -f demo/paprika-examples/04-multi-cluster-recovery/stages.yaml',
      source: 'demo/paprika-examples/04-multi-cluster-recovery/stages.yaml',
      guide: '../docs/multi-cluster/',
      guideLabel: 'Multi-cluster guide',
    },
  ];
  const cards = examples.map((ex) => `<article class="pillar-card"><span class="pillar-eyebrow">${escapeHTML(ex.num)}</span><h2>${escapeHTML(ex.title)}</h2><p>${escapeHTML(ex.summary)}</p><pre class="example-command"><code>${escapeHTML(ex.command)}</code></pre><ul><li><a href="${sourceURL(ex.source)}">Inspect YAML on GitHub ↗</a></li><li><a href="${ex.guide}">${escapeHTML(ex.guideLabel)}</a></li></ul></article>`).join('');
  const body = `<main id="main-content" tabindex="-1">
<header class="content-hero shell">${breadcrumbHTML(breadcrumbs, '../')}${editorialEyebrow('../', 'Paprika / Runnable examples')}<h1>Runnable Kubernetes GitOps and rollout examples.</h1><p>${description}</p><div class="hero-actions"><a class="btn" href="${sourceURL('demo/paprika-examples/README.md')}">Open demo/paprika-examples on GitHub ↗</a><a class="link-arrow" href="../tools/">Try browser tools</a></div></header>
<div class="content-index shell">
<div class="tools-privacy-note"><strong>CI-validated manifests:</strong> Every example below uses pinned versions (no <code>:latest</code> tags) and is checked automatically by <code>node demo/paprika-examples/verify-examples.mjs</code> (<a href="${sourceURL('demo/paprika-examples/verify-examples.mjs')}">view verifier ↗</a>). Evaluate on a local Kind or non-production cluster.</div>
<div class="pillar-grid">${cards}</div>
<div class="hub-cta-strip"><strong>Explore live synthetic dashboards too:</strong><a class="btn" href="../demo/dashboard/insights/?example=1&amp;dashboard=example-paprika-control-plane">Launch Insights Demo Explorer</a><a class="link-arrow" href="../charts/#charts">Browse 36 chart types</a><a class="link-arrow" href="../compare/">Compare CD tools</a></div>
</div></main>`;
  return page({
    route: 'examples/', active: 'examples', title, description, body, breadcrumbs,
    extraHead: '<link rel="stylesheet" href="../k8s-tools.css?v=seo-tools-1"/>',
  });
}

function notFoundPage() {
  const body = `<main id="main-content" class="content-hero shell" tabindex="-1"><h1>That page isn’t here.</h1><p>The link may have moved. Browse the documentation, read the engineering blog, or return to Paprika.</p><div class="hero-actions"><a href="/paprika/docs/" class="btn">Browse documentation</a><a href="/paprika/" class="link-arrow">Paprika home</a></div></main>`;
  // A Pages 404 is served at the requested URL, so all resource URLs must be absolute from the host root.
  return page({ route: '404.html', fileRoute: true, title: 'Page not found · Paprika', description: 'Find Paprika documentation, engineering articles, and Kubernetes delivery resources.', active: '', noindex: true, body }).replaceAll('href="./', 'href="/paprika/').replaceAll('src="./', 'src="/paprika/');
}

function rss(manifest) {
  return `<?xml version="1.0" encoding="UTF-8"?>\n<rss version="2.0" xmlns:atom="http://www.w3.org/2005/Atom" xmlns:dc="http://purl.org/dc/elements/1.1/"><channel><title>Paprika engineering blog</title><link>${siteURL}blog/</link><description>Engineering notes on Kubernetes delivery, observability and dashboard design.</description><language>en</language><atom:link href="${siteURL}feed.xml" rel="self" type="application/rss+xml"/>${[...manifest.posts].sort((left, right) => right.date.localeCompare(left.date)).map((post) => `<item><title>${escapeXML(post.title)}</title><link>${publicURL(post.route)}</link><guid isPermaLink="true">${publicURL(post.route)}</guid><description>${escapeXML(post.description)}</description><category>${escapeXML(post.category)}</category><dc:date>${post.date}</dc:date></item>`).join('')}</channel></rss>\n`;
}

const articleLinks = (posts) => `<p class="pl-links">${posts.map((post) => `<a class="pl-doc" href="./${post.route}">${escapeHTML(post.title)}</a>`).join('')}</p>`;
const featuredPosts = (manifest) => articleLinks([...manifest.posts].sort((left, right) => right.date.localeCompare(left.date)).slice(0, 3));
const dashboardArticles = (manifest) => articleLinks(dashboardPosts(manifest).slice(0, 3));

/** Fill a hand-written page: its JSON-LD from its own title and description, and each <!-- name:start --><!-- name:end --> part. */
function fillPage(path, route, parts) {
  if (!existsSync(path)) return;
  const content = readFileSync(path, 'utf8');
  const decode = new MarkdownIt().utils.unescapeAll;
  const title = decode(content.match(/<title>([^<]+)<\/title>/)?.[1] || '');
  const description = decode(content.match(/<meta name="description" content="([^"]+)"/)?.[1] || '');
  assert.ok(title && description, `${route || 'Homepage'} metadata is required for structured data`);
  const structured = jsonScript(pageStructuredData({ route, title, description }));
  const marker = /<!-- structured-data:start -->[\s\S]*?<!-- structured-data:end -->/g;
  assert.equal([...content.matchAll(marker)].length, 1, `${route || 'Homepage'} needs one structured-data placeholder`);
  const all = { 'structured-data': () => `<script type="application/ld+json">${structured}</script>`, ...parts };
  writeFileSync(path, Object.entries(all).reduce((html, [name, render]) => html.replace(
    new RegExp(`<!-- ${name}:start -->[\\s\\S]*?<!-- ${name}:end -->`),
    () => `<!-- ${name}:start -->\n${render()}\n<!-- ${name}:end -->`,
  ), content));
}

export function buildContent(output) {
  const destination = stagingDestination(output);
  const manifest = readManifest();
  const analytics = readAnalyticsConfig();
  const items = [...manifest.docs, ...manifest.posts, ...manifest.comparisons];
  const sourceRoutes = new Map(items.map((item) => [item.source, item.route]));
  const assets = new Map();
  const rendered = new Map(items.map((item) => [item.source, renderDocument(item, sourceRoutes, assets)]));
  mkdirSync(destination, { recursive: true });
  for (const directory of ['docs', 'blog', 'compare', 'kubernetes', 'tools', 'examples', 'content-assets', 'editorial']) {
    rmSync(join(destination, directory), { recursive: true, force: true });
  }
  const articleImages = new Set(items.flatMap(item => [item.image.src, item.image.mobile.src]));
  for (const source of articleImages) {
    const target = join(destination, source);
    mkdirSync(dirname(target), { recursive: true });
    copyFileSync(join(landingRoot, source), target);
  }
  for (const post of manifest.posts) {
    const target = join(destination, post.cover.src);
    mkdirSync(dirname(target), { recursive: true });
    copyFileSync(join(landingRoot, post.cover.src), target);
  }
  copyFileSync(join(landingRoot, 'k8s-tools.css'), join(destination, 'k8s-tools.css'));
  copyFileSync(join(landingRoot, 'k8s-tools.js'), join(destination, 'k8s-tools.js'));
  const writePage = (route, html) => {
    const path = join(destination, route, 'index.html');
    mkdirSync(dirname(path), { recursive: true });
    writeFileSync(path, html);
  };
  for (const item of items) writePage(item.route, articlePage(item, rendered.get(item.source), manifest));
  writePage('docs/', docsIndex(manifest));
  writePage('blog/', blogIndex(manifest, rendered));
  writePage('compare/', compareIndex(manifest));
  writePage('kubernetes/', kubernetesHub());
  writePage('tools/', toolsPage());
  writePage('examples/', examplesPage());
  for (const [source, absolute] of assets) {
    const target = join(destination, 'content-assets', source);
    mkdirSync(dirname(target), { recursive: true });
    copyFileSync(absolute, target);
  }
  writeFileSync(join(destination, '404.html'), notFoundPage());
  writeFileSync(join(destination, 'feed.xml'), rss(manifest));
  writeFileSync(join(destination, 'robots.txt'), `User-agent: *\nAllow: /\nSitemap: ${siteURL}sitemap.xml\n`);
  writeFileSync(join(destination, 'search-index.json'), JSON.stringify(manifest.docs.map((item) => ({ title: item.title, description: item.description, section: item.section, href: item.route, text: rendered.get(item.source).text }))) + '\n');
  const routes = ['', 'insights.html', 'tour.html', 'charts/', 'kubernetes/', 'compare/', 'tools/', 'examples/', 'docs/', 'blog/', ...items.map((item) => item.route)];
  writeFileSync(join(destination, 'sitemap.xml'), `<?xml version="1.0" encoding="UTF-8"?>\n<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">${routes.map((route) => `<url><loc>${publicURL(route)}</loc></url>`).join('')}</urlset>\n`);
  fillPage(join(destination, 'index.html'), '', { 'chart-wall': renderWall, 'featured-posts': () => featuredPosts(manifest) });
  fillPage(join(destination, 'insights.html'), 'insights.html', {
    'dashboard-articles': () => dashboardArticles(manifest),
  });
  const gaConfig = readGAConfig();
  for (const route of [...routes, '404.html']) {
    const path = join(destination, route.endsWith('.html') ? route : `${route}index.html`);
    if (existsSync(path)) writeFileSync(path, instrumentPage(readFileSync(path, 'utf8'), route, analytics, gaConfig));
  }
  if (analytics.siteId || gaConfig.enabled) {
    copyFileSync(join(landingRoot, 'cookie-banner.css'), join(destination, 'cookie-banner.css'));
    copyFileSync(join(landingRoot, 'google-analytics.js'), join(destination, 'google-analytics.js'));
    writeFileSync(join(destination, 'analytics-config.js'), renderAnalyticsConfigScript(gaConfig, Boolean(analytics.siteId)));
  }
  if (analytics.siteId) copyFileSync(join(landingRoot, 'analytics.js'), join(destination, 'analytics.js'));
  console.log(analytics.siteId ? 'Flaggr analytics configured with a public site identifier (gated behind unified cookie consent).' : 'Flaggr analytics disabled: register the site through Flaggr MCP and set content/analytics.json.');
  console.log(gaConfig.enabled ? `Google Analytics 4 configured (${gaConfig.gaMeasurementId}, gated behind unified cookie consent).` : 'Google Analytics 4 disabled: set GA_MEASUREMENT_ID repository variable to activate.');
  console.log(`Built ${manifest.docs.length} documentation pages, ${manifest.posts.length} articles, ${manifest.comparisons.length} comparisons, hubs, robots.txt, RSS, search and ${routes.length} sitemap URLs.`);
}

export function selfTest() {
  const sources = new Map([['docs/getting-started.md', 'docs/getting-started/'], ['docs/guides/pipelines.md', 'docs/pipelines/']]);
  const item = { source: 'docs/guides/pipelines.md', slug: 'pipelines', route: 'docs/pipelines/' };
  assert.equal(rewriteURL('../getting-started.md#install-the-cli', item.source, item.route, sources), '../../docs/getting-started/#install-the-cli');
  assert.equal(rewriteURL(`${repositoryURL}/blob/master/docs/getting-started.md#install-the-cli`, item.source, item.route, sources), '../../docs/getting-started/#install-the-cli');
  assert.equal(rewriteURL('../getting-started.md#L10', item.source, item.route, sources), `${repositoryURL}/blob/master/docs/getting-started.md#L10`);
  assert.equal(rewriteURL('../../charts/chart/values.yaml', item.source, item.route, sources), `${repositoryURL}/blob/master/charts/chart/values.yaml`);
  assert.equal(rewriteURL('javascript:alert(1)', item.source, item.route, sources), '');
  assert.equal(rewriteURL('data:text/html,bad', item.source, item.route, sources), '');
  assert.equal(rewriteURL('/dashboard/insights/', item.source, item.route, sources), '');
  assert.throws(() => rewriteURL('../../../../outside.md', item.source, item.route, sources), /escapes the repository/);
  assert.throws(() => stagingDestination('/'), /repository or one of its ancestors/);
  assert.throws(() => stagingDestination(repoRoot), /repository or one of its ancestors/);
  assert.throws(() => stagingDestination(resolve(repoRoot, '..')), /repository or one of its ancestors/);
  assert.throws(() => stagingDestination(landingRoot), /outside landing sources/);
  const entry = { slug: 'start', title: 'Start', description: 'Start with a test cluster', section: 'Start', source: 'docs/getting-started.md', image: readManifest().docs[0].image };
  assert.throws(() => validateManifest({ docs: [entry, { ...entry, source: 'docs/cli.md' }], posts: [] }), /Duplicate route/);
  const document = renderDocument(item, sources, new Map(), '# Source title\n\n## Repeat `code`\n\n## Repeat `code`\n\n<script>alert(1)</script>\n\n[Bad](javascript:alert(1))\n\n```html\n<img src=x onerror=alert(1)>\n```\n\n| A | B |\n| - | - |\n| 1 | 2 |\n');
  assert.equal(document.headingID, 'source-title');
  assert.deepEqual(document.toc.map((heading) => heading.id), ['repeat-code', 'repeat-code-1']);
  assert.ok(!document.html.includes('<h1'));
  assert.ok(!document.html.includes('<script>'));
  assert.ok(!document.html.includes('href="javascript:'));
  assert.ok(document.html.includes('&lt;img src=x onerror=alert(1)&gt;'));
  assert.ok(document.html.includes('class="table-scroll"'));
  const productLink = renderDocument(item, sources, new Map(), '# Test\n\n[Open Insights](/dashboard/insights/)');
  assert.ok(productLink.html.includes('on your Paprika server:'));
  assert.ok(!productLink.html.includes('href="/dashboard/'));
  assert.equal(escapeHTML('"<&>'), '&quot;&lt;&amp;&gt;');
  const inactive = { provider: 'flaggr', siteId: null, projectId: null, serviceId: null };
  const configured = { ...inactive, siteId: 'site_test_fixture_0001' };
  assert.deepEqual(validateAnalyticsConfig(inactive), inactive);
  assert.throws(() => validateAnalyticsConfig({ ...inactive, siteId: 'mcp_do_not_publish_a_credential' }), /public site_/);
  assert.throws(() => validateAnalyticsConfig({ ...inactive, siteId: 'site_bad"><script>' }), /public site_/);
  const html = '<html><head></head><body><a href="../docs/getting-started/">Start</a><a href="#heading">Contents</a></body></html>';
  const tagged = instrumentPage(html, 'blog/', configured, readGAConfig('G-TEST1234'));
  assert.equal((tagged.match(/id="paprika-analytics"/g) || []).length, 1);
  assert.ok(tagged.includes('src="../analytics.js?v=flaggr-2"'));
  assert.ok(tagged.includes('href="../cookie-banner.css?v=consent-1"'));
  assert.ok(tagged.includes('src="../google-analytics.js?v=consent-1"'));
  assert.ok(tagged.includes('data-analytics-event="get_started"'));
  assert.ok(tagged.includes('<a href="#heading">'));
  assert.ok(!annotateAnalyticsLinks('<a href="https://github.com/paprikacd/paprika/releases/download/v0.4.7/checksums.txt">Checksums</a>', '').includes('cli_download'));
  assert.equal(instrumentPage(tagged, 'blog/', configured, readGAConfig('G-TEST1234')), tagged, 'Rebuilding must not duplicate analytics');
  assert.ok(!instrumentPage(tagged, 'blog/', inactive).includes('id="paprika-analytics"'), 'Disabling must remove an older configured loader');
  assert.throws(() => readGAConfig('not-a-ga-id'), /GA4 measurement ID/);
  console.log('Passed content builder checks: Markdown safety, GitHub anchors, source links, traversal, fenced code and tables.');
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  if (process.argv[2] === '--self-test') selfTest();
  else if (process.argv[2] === '--validate-output') console.log(stagingDestination(process.argv[3]));
  else if (process.argv[2]) buildContent(process.argv[2]);
  else throw new Error('Usage: node landing/build-content.mjs <staging-output-directory> | --validate-output <directory> | --self-test');
}
