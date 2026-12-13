const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');

const context = { module: { exports: {} } };
vm.runInNewContext(fs.readFileSync(require('node:path').join(__dirname, '../landing/google-analytics.js'), 'utf8'), context);
const { KEY, allowedPath, eligible, boot } = context.module.exports;

const config = {
  enabled: true,
  origin: 'https://site.example',
  gaMeasurementId: 'G-TEST1234',
  gaPrivacyReviewed: true,
  flaggrEnabled: true,
};

function fixture(options = {}) {
  const elements = [];
  const winListeners = new Map();
  const dispatched = [];
  function element(tag) {
    const e = {
      tag,
      hidden: false,
      disabled: false,
      listeners: {},
      children: [],
      attributes: {},
      setAttribute(k, v) { this.attributes[k] = v; },
      append(...nodes) { this.children.push(...nodes); },
      addEventListener(name, fn) { this.listeners[name] = fn; },
      querySelector() { return null; },
      focus() { this.focused = true; },
      click() { if (this.listeners.click) this.listeners.click(); },
    };
    elements.push(e);
    return e;
  }
  const footerNav = element('nav');
  const doc = {
    title: 'Paprika docs',
    createElement: element,
    getElementById(id) { return elements.find((e) => e.id === id); },
    querySelector(sel) { return sel === 'footer nav' ? footerNav : null; },
    body: element('body'),
    head: element('head'),
    addEventListener() {},
  };
  const saved = new Map(options.saved ? [[KEY, options.saved]] : []);
  const storage = {
    getItem: (k) => saved.get(k) ?? null,
    setItem: (k, v) => saved.set(k, v),
    removeItem: (k) => saved.delete(k),
  };
  class CustomEvent {
    constructor(type, { detail } = {}) { this.type = type; this.detail = detail; }
  }
  const win = {
    CustomEvent,
    location: {
      origin: config.origin,
      pathname: options.pathname || '/paprika/',
      search: options.search || '',
      hash: options.hash || '',
      reload() { win.reloaded = true; },
    },
    navigator: options.navigator || {},
    localStorage: storage,
    sessionStorage: storage,
    addEventListener(name, fn) {
      winListeners.set(name, [...(winListeners.get(name) || []), fn]);
    },
    dispatchEvent(event) {
      dispatched.push(event);
      for (const fn of winListeners.get(event.type) || []) fn(event);
      return true;
    },
  };
  win.self = win;
  win.top = options.iframe ? {} : win;
  return { win, doc, elements, saved, dispatched, footerNav };
}

test('fails closed for config, privacy signals, host, iframe, and disallowed routes', () => {
  const { win } = fixture();
  assert.equal(eligible(config, win.location, win.navigator, win), true);
  assert.equal(eligible({ enabled: false, flaggrEnabled: false, origin: config.origin }, win.location, {}, win), false);
  assert.equal(eligible({ ...config, origin: '' }, win.location, {}, win), false);
  assert.equal(eligible(config, { ...win.location, origin: 'https://other.example' }, {}, win), false);
  assert.equal(eligible(config, win.location, { doNotTrack: '1' }, win), false);
  assert.equal(eligible(config, win.location, { globalPrivacyControl: true }, win), false);
  assert.equal(eligible(config, win.location, {}, { top: {}, self: {} }), false);

  for (const ok of ['/paprika/', '/paprika/index.html', '/paprika/tour.html', '/paprika/docs/', '/paprika/docs/dashboards/', '/paprika/blog/ai-first/', '/paprika/kubernetes/', '/paprika/compare/', '/paprika/compare/argocd/', '/paprika/tools/', '/paprika/examples/']) {
    assert.equal(allowedPath(ok), true, ok);
  }
  for (const blocked of ['/', '/other/', '/paprika/demo/', '/paprika/demo/dashboard/insights/', '/paprika/charts/', '/paprika-private/']) {
    assert.equal(allowedPath(blocked), false, blocked);
  }
});

test('default disabled configuration renders no banner, scripts, or storage writes', () => {
  const f = fixture();
  boot(f.win, f.doc, { enabled: false, flaggrEnabled: false, origin: config.origin });
  assert.equal(f.doc.head.children.length, 0);
  assert.equal(f.doc.body.children.length, 0);
  assert.equal(f.saved.size, 0);
});

test('unified banner governs both GA4 and Flaggr, strips query/hash, and forwards only fixed conversion names', () => {
  const f = fixture({ pathname: '/paprika/docs/dashboards/', search: '?q=secret-query', hash: '#token' });
  boot(f.win, f.doc, config);
  const banner = f.doc.getElementById('paprika-cookie-banner');
  assert.ok(banner && banner.hidden === false);
  const buttons = f.elements.filter((e) => e.tag === 'button');
  const acceptBtn = buttons.find((b) => b.textContent === 'Accept analytics');
  const declineBtn = buttons.find((b) => b.textContent === 'Decline');

  // Declining before accepting sends nothing and hides banner.
  declineBtn.click();
  assert.equal(f.doc.head.children.length, 0);
  assert.equal(banner.hidden, true);
  assert.equal(f.saved.get(KEY), 'denied');

  // Re-opening via footer Cookie preferences and accepting loads GA4 once + emits consent for Flaggr.
  const prefsBtn = buttons.find((b) => b.textContent === 'Cookie preferences');
  assert.ok(prefsBtn);
  prefsBtn.click();
  assert.equal(banner.hidden, false);
  acceptBtn.click();
  acceptBtn.click();
  assert.equal(f.doc.head.children.length, 1);
  assert.equal(f.win['ga-disable-G-TEST1234'], false);
  assert.ok(f.dispatched.some((e) => e.type === 'paprika:consent-change' && e.detail.analytics === 'granted'));

  const events = f.win.dataLayer.map((x) => Array.from(x));
  const cfg = events.find((e) => e[0] === 'config')[2];
  assert.equal(cfg.page_location, 'https://site.example/paprika/docs/dashboards/');
  assert.equal(cfg.page_referrer, '');
  assert.equal(cfg.cookie_prefix, 'paprika');
  assert.equal(cfg.cookie_path, '/paprika/');
  assert.equal(cfg.cookie_domain, 'none');
  assert.equal(cfg.allow_google_signals, false);
  assert.equal(cfg.allow_ad_personalization_signals, false);

  // Allowed fixed conversion event forwards to GA4; arbitrary names are ignored.
  f.win.dispatchEvent(new f.win.CustomEvent('paprika:analytics', { detail: { name: 'docs_search', query: 'do-not-send' } }));
  f.win.dispatchEvent(new f.win.CustomEvent('paprika:analytics', { detail: { name: 'arbitrary_event' } }));
  const gaEvents = Array.from(f.win.dataLayer, (x) => Array.from(x)).filter((e) => e[0] === 'event');
  assert.deepEqual(Array.from(gaEvents, (e) => e[1]), ['page_view', 'docs_search']);

  // Withdrawal disables GA4, emits denied, persists denied, and reloads.
  declineBtn.click();
  assert.equal(f.win['ga-disable-G-TEST1234'], true);
  assert.equal(f.win.reloaded, true);
  assert.equal(f.saved.get(KEY), 'denied');
});

test('Flaggr-only mode renders unified banner without loading GA4', () => {
  const f = fixture();
  boot(f.win, f.doc, { enabled: false, gaMeasurementId: '', gaPrivacyReviewed: false, flaggrEnabled: true, origin: config.origin });
  const acceptBtn = f.elements.find((e) => e.tag === 'button' && e.textContent === 'Accept analytics');
  acceptBtn.click();
  assert.equal(f.doc.head.children.length, 0);
  assert.ok(f.dispatched.some((e) => e.type === 'paprika:consent-change' && e.detail.analytics === 'granted'));
});

test('storage failure fails closed and never reloads into stale grant', () => {
  const f = fixture();
  f.win.localStorage = { getItem() { throw new Error('blocked'); } };
  f.win.sessionStorage = { getItem() { throw new Error('blocked'); } };
  boot(f.win, f.doc, config);
  assert.equal(f.doc.head.children.length, 0);
  assert.equal(f.doc.body.children.length, 0);

  const g = fixture({ saved: 'granted' });
  boot(g.win, g.doc, config);
  g.win.localStorage = { setItem() { throw new Error('blocked'); }, removeItem() { throw new Error('blocked'); } };
  g.win.sessionStorage = { setItem() { throw new Error('blocked'); }, removeItem() { throw new Error('blocked'); } };
  const declineBtn = g.elements.find((e) => e.tag === 'button' && e.textContent === 'Turn analytics off');
  declineBtn.click();
  assert.equal(g.win['ga-disable-G-TEST1234'], true);
  assert.equal(g.win.reloaded, undefined);
});
