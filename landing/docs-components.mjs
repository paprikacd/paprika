/** Safe, whitelisted MDX-style documentation components for Paprika guides. */
import assert from 'node:assert/strict';
import { existsSync, readFileSync, statSync } from 'node:fs';

export const TOP_LEVEL_COMPONENTS = new Set([
  'Callout',
  'Note',
  'Tip',
  'Warning',
  'Caution',
  'Important',
  'Focus',
  'Figure',
  'Screenshot',
  'Steps',
  'CardGrid',
  'Tabs',
  'Columns',
]);

const CALLOUT_ALIASES = {
  Note: 'note',
  Tip: 'tip',
  Warning: 'warning',
  Caution: 'caution',
  Important: 'important',
};

const CALLOUT_META = {
  note: {
    label: 'Note',
    icon: '<svg viewBox="0 0 20 20" width="18" height="18" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="square" aria-hidden="true"><circle cx="10" cy="10" r="8"/><path d="M10 9v5"/><path d="M10 6.2h.01"/></svg>',
  },
  tip: {
    label: 'Tip',
    icon: '<svg viewBox="0 0 20 20" width="18" height="18" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="square" aria-hidden="true"><path d="M10 2.5a5 5 0 0 0-3 9v2.2h6V11.5a5 5 0 0 0-3-9Z"/><path d="M7.5 16.5h5"/></svg>',
  },
  important: {
    label: 'Important',
    icon: '<svg viewBox="0 0 20 20" width="18" height="18" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="square" aria-hidden="true"><rect x="3" y="3" width="14" height="14"/><path d="M10 6.5v4.5"/><path d="M10 13.8h.01"/></svg>',
  },
  warning: {
    label: 'Warning',
    icon: '<svg viewBox="0 0 20 20" width="18" height="18" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="square" aria-hidden="true"><path d="M10 2.8 18 17H2L10 2.8Z"/><path d="M10 8v4"/><path d="M10 14.5h.01"/></svg>',
  },
  caution: {
    label: 'Caution',
    icon: '<svg viewBox="0 0 20 20" width="18" height="18" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="square" aria-hidden="true"><path d="M6.4 2.5h7.2L17.5 6.4v7.2l-3.9 3.9H6.4l-3.9-3.9V6.4l3.9-3.9Z"/><path d="M10 6.8v4.4"/><path d="M10 13.8h.01"/></svg>',
  },
};

const CHILD_TAG_FOR = {
  Steps: 'Step',
  CardGrid: 'Card',
  Tabs: 'Tab',
  Columns: 'Column',
};

/** Parse simple JSX-like attributes (`key="val"`, `key='val'`, or boolean `key`). */
export function parseAttributes(raw) {
  const attrs = {};
  const pattern = /([a-zA-Z][a-zA-Z0-9_-]*)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'))?/g;
  let match;
  while ((match = pattern.exec(raw)) !== null) {
    const [, name, doubleQuoted, singleQuoted] = match;
    attrs[name] = doubleQuoted ?? singleQuoted ?? 'true';
  }
  return attrs;
}

/** Read intrinsic pixel dimensions from local PNG, WebP, or SVG files. */
export function readImageDimensions(filePath) {
  if (!filePath || !existsSync(filePath) || !statSync(filePath).isFile()) return null;
  const buf = readFileSync(filePath);
  // PNG
  if (buf.length >= 24 && buf.subarray(0, 8).equals(Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]))) {
    return { width: buf.readUInt32BE(16), height: buf.readUInt32BE(20) };
  }
  // WebP
  if (buf.length >= 30 && buf.subarray(0, 4).toString('ascii') === 'RIFF' && buf.subarray(8, 12).toString('ascii') === 'WEBP') {
    const chunk = buf.subarray(12, 16).toString('ascii');
    if (chunk === 'VP8X' && buf.length >= 30) {
      const width = 1 + (buf[24] | (buf[25] << 8) | (buf[26] << 16));
      const height = 1 + (buf[27] | (buf[28] << 8) | (buf[29] << 16));
      return { width, height };
    }
    if (chunk === 'VP8L' && buf.length >= 25 && buf[20] === 0x2f) {
      const bits = buf.readUInt32LE(21);
      return { width: (bits & 0x3fff) + 1, height: ((bits >> 14) & 0x3fff) + 1 };
    }
    if (chunk === 'VP8 ' && buf.length >= 30 && buf[23] === 0x9d && buf[24] === 0x01 && buf[25] === 0x2a) {
      return { width: buf.readUInt16LE(26) & 0x3fff, height: buf.readUInt16LE(28) & 0x3fff };
    }
  }
  // SVG
  if (/\.svg$/i.test(filePath)) {
    const text = buf.toString('utf8');
    const wh = text.match(/<svg\b[^>]*\bwidth="(\d+)"[^>]*\bheight="(\d+)"/i);
    if (wh) return { width: Number(wh[1]), height: Number(wh[2]) };
    const vb = text.match(/<svg\b[^>]*\bviewBox="0\s+0\s+(\d+)\s+(\d+)"/i);
    if (vb) return { width: Number(vb[1]), height: Number(vb[2]) };
  }
  return null;
}

/**
 * Scan opening tag starting at `startLine` in `lines` (which may span lines until `>` or `/>`,
 * or complete on one line as `<Tag ...>content</Tag>`).
 * Returns `{ tag, attrs, selfClosing, inlineBody, endOpenLine }` or `null`.
 */
function parseOpeningTag(lines, startLine, allowedTags) {
  const first = lines[startLine].trim();
  const nameMatch = first.match(/^<([A-Z][A-Za-z0-9]*)(?=[\s/>]|$)/);
  if (!nameMatch || !allowedTags.has(nameMatch[1])) return null;
  const tag = nameMatch[1];
  const singleLine = first.match(new RegExp(`^<${tag}((?:\\s+[^>]*)?)>([\\s\\S]*)</${tag}>\\s*$`));
  if (singleLine && !singleLine[1].trim().endsWith('/')) {
    return {
      tag,
      attrs: parseAttributes(singleLine[1]),
      selfClosing: false,
      inlineBody: singleLine[2].trim(),
      endOpenLine: startLine,
    };
  }
  let combined = first.slice(tag.length + 1);
  let lineIndex = startLine;
  while (lineIndex < lines.length) {
    const selfClose = combined.match(/^([\s\S]*?)\/>\s*$/);
    if (selfClose) {
      return { tag, attrs: parseAttributes(selfClose[1]), selfClosing: true, inlineBody: null, endOpenLine: lineIndex };
    }
    const closeBracket = combined.match(/^([\s\S]*?)>\s*$/);
    if (closeBracket && !combined.includes('/>')) {
      return { tag, attrs: parseAttributes(closeBracket[1]), selfClosing: false, inlineBody: null, endOpenLine: lineIndex };
    }
    lineIndex += 1;
    if (lineIndex >= lines.length) break;
    combined += ' ' + lines[lineIndex].trim();
  }
  return null;
}

/** Find the matching `</Tag>` line, respecting nested same-name tags and fenced code blocks. */
function findClosingLine(lines, startLine, tag) {
  let depth = 1;
  let fenceMarker = null;
  const openRe = new RegExp(`^<${tag}(?=[\\s/>]|$)`);
  const closeRe = new RegExp(`^</${tag}\\s*>\\s*$`);
  for (let i = startLine; i < lines.length; i += 1) {
    const trimmed = lines[i].trim();
    const fence = trimmed.match(/^(`{3,}|~{3,})/);
    if (fence) {
      const marker = fence[1][0];
      if (!fenceMarker) fenceMarker = { char: marker, length: fence[1].length };
      else if (fenceMarker.char === marker && fence[1].length >= fenceMarker.length && trimmed === fence[1]) fenceMarker = null;
      continue;
    }
    if (fenceMarker) continue;
    if (closeRe.test(trimmed)) {
      depth -= 1;
      if (depth === 0) return i;
    } else if (openRe.test(trimmed) && !/\/>\s*$/.test(trimmed)) {
      depth += 1;
    }
  }
  return -1;
}

/** Extract child component items (e.g., `<Step>` inside `<Steps>`) from a container body. */
function parseChildren(body, childTag) {
  const lines = body.split('\n');
  const allowed = new Set([childTag]);
  const children = [];
  let i = 0;
  while (i < lines.length) {
    const trimmed = lines[i].trim();
    if (!trimmed) { i += 1; continue; }
    const opening = parseOpeningTag(lines, i, allowed);
    assert.ok(opening, `Expected <${childTag}> inside container, found: ${trimmed}`);
    if (opening.selfClosing || opening.inlineBody !== null) {
      children.push({ tag: opening.tag, attrs: opening.attrs, body: opening.inlineBody ?? '' });
      i = opening.endOpenLine + 1;
      continue;
    }
    const closingLine = findClosingLine(lines, opening.endOpenLine + 1, childTag);
    assert.ok(closingLine >= 0, `Unclosed <${childTag}> component`);
    children.push({
      tag: opening.tag,
      attrs: opening.attrs,
      body: lines.slice(opening.endOpenLine + 1, closingLine).join('\n').trim(),
    });
    i = closingLine + 1;
  }
  return children;
}

/** Extract a single Markdown image `![alt](src)` from a `<Figure>` body if present. */
function extractMarkdownImage(body) {
  const lines = body.split('\n');
  let found = null;
  const remaining = [];
  for (const line of lines) {
    const match = !found && line.trim().match(/^!\[([^\]]*)\]\(([^)\s]+)(?:\s+"([^"]*)")?\)$/);
    if (match) {
      found = { alt: match[1], src: match[2], title: match[3] || '' };
    } else {
      remaining.push(line);
    }
  }
  return { image: found, remainder: remaining.join('\n').trim() };
}

function stripMarkdownForSearch(value) {
  return String(value || '')
    .replace(/```[\s\S]*?```/g, ' ')
    .replace(/<\/?[A-Z][A-Za-z0-9]*[^>]*>/g, ' ')
    .replace(/!\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/\[([^\]]+)\]\([^)]*\)/g, '$1')
    .replace(/[`*_>#]/g, ' ')
    .replace(/\s+/g, ' ')
    .trim();
}

/** Register the `paprika_mdx` Markdown-it block rule for whitelisted MDX components. */
export function registerMdxComponents(parser, context) {
  parser.block.ruler.before('html_block', 'paprika_mdx', (state, startLine, endLine, silent) => {
    const pos = state.bMarks[startLine] + state.tShift[startLine];
    const max = state.eMarks[startLine];
    const lineText = state.src.slice(pos, max).trim();
    const match = lineText.match(/^<([A-Z][A-Za-z0-9]*)(?=[\s/>]|$)/);
    if (!match || !TOP_LEVEL_COMPONENTS.has(match[1])) return false;

    const lines = [];
    for (let line = startLine; line < endLine; line += 1) {
      lines.push(state.src.slice(state.bMarks[line] + state.tShift[line], state.eMarks[line]));
    }
    const opening = parseOpeningTag(lines, 0, TOP_LEVEL_COMPONENTS);
    if (!opening) return false;

    let nextLine;
    let body = '';
    if (opening.selfClosing || opening.inlineBody !== null) {
      body = opening.inlineBody ?? '';
      nextLine = startLine + opening.endOpenLine + 1;
    } else {
      const closingOffset = findClosingLine(lines, opening.endOpenLine + 1, opening.tag);
      if (closingOffset < 0) {
        throw new Error(`Unclosed <${opening.tag}> MDX component in ${context.item.source}`);
      }
      body = lines.slice(opening.endOpenLine + 1, closingOffset).join('\n').trim();
      nextLine = startLine + closingOffset + 1;
    }

    if (silent) return true;

    const token = state.push('paprika_mdx_component', '', 0);
    token.block = true;
    token.map = [startLine, nextLine];
    token.meta = { tag: opening.tag, attrs: opening.attrs, body };
    token.content = [
      opening.attrs.eyebrow,
      opening.attrs.title,
      opening.attrs.caption,
      opening.attrs.alt,
      stripMarkdownForSearch(body),
    ].filter(Boolean).join(' ');
    state.line = nextLine;
    return true;
  });

  parser.renderer.rules.paprika_mdx_component = (tokens, index) => {
    const { tag, attrs, body } = tokens[index].meta;
    return renderMdxComponent(tag, attrs, body, context);
  };
}

/** Render a single whitelisted MDX component into semantic, zero-JS-safe HTML. */
export function renderMdxComponent(tag, attrs, body, context) {
  const { escapeHTML, resolveLink, resolveImage, renderInner, nextId } = context;

  // 1. Admonitions / Callouts
  if (tag === 'Callout' || CALLOUT_ALIASES[tag]) {
    const rawType = (CALLOUT_ALIASES[tag] || attrs.type || 'note').toLowerCase();
    const meta = CALLOUT_META[rawType];
    assert.ok(meta, `Unsupported Callout type "${rawType}" in ${context.item.source}`);
    const title = attrs.title ? escapeHTML(attrs.title) : '';
    const inner = renderInner(body);
    return `<aside class="mdx-callout mdx-callout--${rawType}" aria-label="${escapeHTML(attrs.title || meta.label)}">` +
      `<div class="mdx-callout-head"><span class="mdx-callout-icon">${meta.icon}</span>` +
      `<span class="mdx-callout-kind">${escapeHTML(meta.label)}</span>` +
      (title ? `<strong class="mdx-callout-title">${title}</strong>` : '') +
      `</div><div class="mdx-callout-body">${inner}</div></aside>\n`;
  }

  // 2. Focus spotlight / Live Demo Explorer banner
  if (tag === 'Focus') {
    const variant = ['steel', 'navy', 'demo'].includes(attrs.variant) ? attrs.variant : (attrs.href && attrs.href.includes('/demo/') ? 'demo' : 'steel');
    const eyebrow = attrs.eyebrow ? `<span class="mdx-focus-eyebrow">${escapeHTML(attrs.eyebrow)}</span>` : '';
    const badge = attrs.badge ? `<span class="mdx-badge mdx-badge--${variant}">${escapeHTML(attrs.badge)}</span>` : '';
    const title = attrs.title ? `<p class="mdx-focus-title">${escapeHTML(attrs.title)}</p>` : '';
    const inner = body ? `<div class="mdx-focus-body">${renderInner(body)}</div>` : '';
    let action = '';
    if (attrs.href) {
      const href = resolveLink(attrs.href);
      assert.ok(href, `Unsafe or invalid Focus href in ${context.item.source}: ${attrs.href}`);
      const label = attrs.cta || (attrs.href.includes('/demo/') ? 'Open in Demo Explorer' : 'Explore');
      action = `<div class="mdx-focus-actions"><a class="mdx-focus-cta" href="${escapeHTML(href)}">${escapeHTML(label)} <span aria-hidden="true">↗</span></a></div>`;
    }
    return `<section class="mdx-focus mdx-focus--${variant}" aria-label="${escapeHTML(attrs.title || attrs.eyebrow || 'Focus')}">` +
      ((eyebrow || badge) ? `<div class="mdx-focus-meta">${eyebrow}${badge}</div>` : '') +
      `${title}${inner}${action}</section>\n`;
  }

  // 3. Framed Product Screenshot / Figure
  if (tag === 'Figure' || tag === 'Screenshot') {
    const { image, remainder } = extractMarkdownImage(body);
    const rawSrc = attrs.src || image?.src;
    assert.ok(rawSrc, `<${tag}> requires a src attribute or a Markdown image in ${context.item.source}`);
    const alt = attrs.alt || image?.alt || attrs.title || '';
    assert.ok(alt.trim(), `<${tag}> requires descriptive alt text in ${context.item.source}`);
    const { url: resolvedSrc, filePath } = resolveImage(rawSrc);
    assert.ok(resolvedSrc, `Unsafe or invalid <${tag}> src in ${context.item.source}: ${rawSrc}`);
    const dims = readImageDimensions(filePath);
    const dimAttrs = dims ? ` width="${dims.width}" height="${dims.height}"` : '';
    const barTitle = attrs.title || image?.title || '';
    const badge = attrs.badge || '';
    const headerBar = (barTitle || badge)
      ? `<div class="mdx-figure-bar"><span class="mdx-figure-title">${escapeHTML(barTitle || 'Paprika Insights')}</span>` +
        (badge ? `<span class="mdx-figure-badge">${escapeHTML(badge)}</span>` : '') +
        `</div>`
      : '';
    const captionText = attrs.caption || remainder;
    const captionHtml = captionText ? `<span class="mdx-figure-caption-text">${escapeHTML(captionText)}</span>` : '';
    let demoAction = '';
    if (attrs.href) {
      const href = resolveLink(attrs.href);
      assert.ok(href, `Unsafe or invalid <${tag}> href in ${context.item.source}: ${attrs.href}`);
      const cta = attrs.cta || (attrs.href.includes('/demo/') ? 'Open in Demo Explorer' : 'Open');
      demoAction = `<a class="mdx-figure-demo" href="${escapeHTML(href)}">${escapeHTML(cta)} <span aria-hidden="true">↗</span></a>`;
    }
    const fullSize = `<a class="mdx-figure-full" href="${escapeHTML(resolvedSrc)}">Full size</a>`;
    return `<figure class="mdx-figure">${headerBar}` +
      `<div class="mdx-figure-frame"><a class="mdx-figure-zoom" href="${escapeHTML(resolvedSrc)}" data-mdx-zoom aria-label="View full-size screenshot: ${escapeHTML(alt)}">` +
      `<img src="${escapeHTML(resolvedSrc)}" alt="${escapeHTML(alt)}"${dimAttrs} loading="lazy" decoding="async"/></a></div>` +
      `<figcaption class="mdx-figure-caption">${captionHtml}<span class="mdx-figure-links">${demoAction}${fullSize}</span></figcaption></figure>\n`;
  }

  // 4. Numbered Steps
  if (tag === 'Steps') {
    const steps = parseChildren(body, CHILD_TAG_FOR.Steps);
    assert.ok(steps.length > 0, `<Steps> needs at least one <Step> in ${context.item.source}`);
    const items = steps.map((step, i) => {
      const num = String(i + 1).padStart(2, '0');
      const title = step.attrs.title ? `<p class="mdx-step-title">${escapeHTML(step.attrs.title)}</p>` : '';
      return `<li class="mdx-step"><span class="mdx-step-num" aria-hidden="true">${num}</span><div class="mdx-step-body">${title}${renderInner(step.body)}</div></li>`;
    }).join('');
    return `<ol class="mdx-steps">${items}</ol>\n`;
  }

  // 5. CardGrid + Card
  if (tag === 'CardGrid') {
    const cols = attrs.cols === '3' ? '3' : '2';
    const cards = parseChildren(body, CHILD_TAG_FOR.CardGrid);
    assert.ok(cards.length > 0, `<CardGrid> needs at least one <Card> in ${context.item.source}`);
    const rendered = cards.map((card) => {
      const eyebrow = card.attrs.eyebrow ? `<span class="mdx-card-eyebrow">${escapeHTML(card.attrs.eyebrow)}</span>` : '';
      const badge = card.attrs.badge ? `<span class="mdx-card-badge">${escapeHTML(card.attrs.badge)}</span>` : '';
      const title = card.attrs.title ? `<p class="mdx-card-title">${escapeHTML(card.attrs.title)}</p>` : '';
      const inner = card.body ? `<div class="mdx-card-body">${renderInner(card.body)}</div>` : '';
      let footer = '';
      if (card.attrs.href) {
        const href = resolveLink(card.attrs.href);
        assert.ok(href, `Unsafe or invalid <Card> href in ${context.item.source}: ${card.attrs.href}`);
        const cta = card.attrs.cta || (card.attrs.href.includes('/demo/') ? 'Open in Demo Explorer' : 'Read guide');
        footer = `<div class="mdx-card-footer"><a class="mdx-card-link" href="${escapeHTML(href)}">${escapeHTML(cta)} <span aria-hidden="true">↗</span></a></div>`;
      }
      return `<article class="mdx-card${card.attrs.href ? ' mdx-card--linked' : ''}">` +
        ((eyebrow || badge) ? `<div class="mdx-card-meta">${eyebrow}${badge}</div>` : '') +
        `${title}${inner}${footer}</article>`;
    }).join('');
    return `<div class="mdx-card-grid mdx-card-grid--${cols}">${rendered}</div>\n`;
  }

  // 6. Accessible Tabs (stacked fallback without JS; progressive tablist with JS)
  if (tag === 'Tabs') {
    const tabs = parseChildren(body, CHILD_TAG_FOR.Tabs);
    assert.ok(tabs.length > 0, `<Tabs> needs at least one <Tab> in ${context.item.source}`);
    const groupId = nextId('mdx-tabs');
    const groupLabel = attrs.label || 'Configuration options';
    const buttons = tabs.map((tab, i) => {
      const label = tab.attrs.label || `Option ${i + 1}`;
      const tabId = `${groupId}-tab-${i + 1}`;
      const panelId = `${groupId}-panel-${i + 1}`;
      return `<button type="button" class="mdx-tab-btn" role="tab" id="${tabId}" aria-controls="${panelId}" aria-selected="${i === 0 ? 'true' : 'false'}" tabindex="${i === 0 ? '0' : '-1'}" data-mdx-tab-index="${i}">${escapeHTML(label)}</button>`;
    }).join('');
    const panels = tabs.map((tab, i) => {
      const label = tab.attrs.label || `Option ${i + 1}`;
      const tabId = `${groupId}-tab-${i + 1}`;
      const panelId = `${groupId}-panel-${i + 1}`;
      return `<section class="mdx-tab-panel" role="tabpanel" id="${panelId}" aria-labelledby="${tabId}" data-mdx-tab-panel="${i}">` +
        `<p class="mdx-tab-heading">${escapeHTML(label)}</p>` +
        `<div class="mdx-tab-content">${renderInner(tab.body)}</div></section>`;
    }).join('');
    return `<div class="mdx-tabs" data-mdx-tabs><div class="mdx-tab-list" role="tablist" aria-label="${escapeHTML(groupLabel)}" hidden>${buttons}</div>${panels}</div>\n`;
  }

  // 7. Columns comparison grid
  if (tag === 'Columns') {
    const cols = attrs.cols === '3' ? '3' : '2';
    const items = parseChildren(body, CHILD_TAG_FOR.Columns);
    assert.ok(items.length > 0, `<Columns> needs at least one <Column> in ${context.item.source}`);
    const rendered = items.map((col) => {
      const title = col.attrs.title ? `<p class="mdx-column-title">${escapeHTML(col.attrs.title)}</p>` : '';
      return `<div class="mdx-column">${title}${renderInner(col.body)}</div>`;
    }).join('');
    return `<div class="mdx-columns mdx-columns--${cols}">${rendered}</div>\n`;
  }

  throw new Error(`Unsupported MDX component <${tag}> in ${context.item.source}`);
}
