/*
 * Flaggr analytics for the public Paprika site. The issued site ID is public;
 * credentials never belong in this file or its script tag.
 *
 * Gated strictly by the unified cookie consent state (paprika-cookie-consent-v1)
 * as well as browser Do Not Track (DNT) and Global Privacy Control (GPC).
 * No vendor script is injected until the visitor explicitly opts in.
 */
(() => {
  'use strict';

  const CONSENT_KEY = 'paprika-cookie-consent-v1';
  const siteId = document.currentScript?.dataset?.siteId;
  if (typeof siteId !== 'string' || siteId !== siteId.trim() || !/^site_[A-Za-z0-9_-]{1,123}$/.test(siteId)) return;

  try {
    if (location.origin !== 'https://paprikacd.github.io' || !location.pathname.startsWith('/paprika/')) return;
    if (window.top !== window.self || navigator.doNotTrack === '1' || navigator.globalPrivacyControl === true) return;
  } catch {
    return;
  }

  const installed = '__paprikaFlaggrAdapter';
  if (window[installed] || !document.head) return;
  // A separately installed vendor tag already owns collection. Do not inject
  // another instance or assume that its loading/configuration belongs to us.
  if (Array.from(document.scripts).some((script) => {
    if (!script.src) return false;
    try {
      const url = new URL(script.src, location.href);
      return url.origin === 'https://cdn.flaggr.dev' && /^\/a(?:-[^/]+)?\.js$/.test(url.pathname);
    } catch {
      return false;
    }
  })) return;
  window[installed] = true;

  const allowed = new Set([
    'get_started', 'cli_download', 'docs_open', 'demo_open', 'blog_open',
    'compare_open', 'tool_open', 'tool_complete',
    'mcp_copy', 'code_copy', 'docs_search',
  ]);
  const queued = [];
  const maxQueued = 20;
  let state = 'waiting'; // waiting | loading | ready | stopped
  let timeout;
  let sdk;

  function hasConsent() {
    try {
      if (window.localStorage && window.localStorage.getItem(CONSENT_KEY) === 'granted') return true;
    } catch { /* ignore */ }
    try {
      if (window.sessionStorage && window.sessionStorage.getItem(CONSENT_KEY) === 'granted') return true;
    } catch { /* ignore */ }
    return false;
  }

  function emit(name) {
    try {
      window.dispatchEvent(new CustomEvent('flaggr:conversion', { detail: { name } }));
    } catch {
      // Analytics cannot interrupt navigation or a successful product action.
    }
  }

  function record(name) {
    if (typeof name !== 'string' || !allowed.has(name) || state === 'stopped' || state === 'waiting') return;
    if (state === 'ready') emit(name);
    else if (queued.length < maxQueued) queued.push(name);
  }

  function onClick(event) {
    if (event.defaultPrevented || (typeof event.button === 'number' && event.button !== 0)) return;
    const target = event.target?.nodeType === 3 ? event.target.parentElement : event.target;
    const element = target?.closest?.('[data-analytics-event]');
    record(element?.getAttribute('data-analytics-event'));
  }

  function onSignal(event) {
    // Explicit actions (successful copy/search submission) use paprika:analytics. Extra detail,
    // search terms, code text and arbitrary DOM text/URLs are never forwarded.
    record(event.detail?.name);
  }

  function stop() {
    if (state === 'stopped') return;
    state = 'stopped';
    queued.length = 0;
    window.clearTimeout(timeout);
    document.removeEventListener('click', onClick);
    window.removeEventListener('paprika:analytics', onSignal);
    if (sdk) sdk.remove();
  }

  function start() {
    if (state !== 'waiting') return;
    state = 'loading';
    sdk = document.createElement('script');
    sdk.src = 'https://cdn.flaggr.dev/a-0.1.9.js';
    sdk.integrity = 'sha384-UbokEwOv+WfuKvg33yULNZRqXEMFKfrK39J4QItWznOG1IXviooN+w65ec5D6izH';
    sdk.crossOrigin = 'anonymous';
    sdk.async = true;
    sdk.setAttribute('data-site-id', siteId);
    sdk.setAttribute('data-track-clicks', 'false');
    sdk.setAttribute('data-track-errors', 'true');
    sdk.setAttribute('data-track-scroll', 'true');
    sdk.setAttribute('data-respect-dnt', 'true');
    sdk.addEventListener('load', () => {
      if (state !== 'loading') return;
      state = 'ready';
      window.clearTimeout(timeout);
      for (const name of queued.splice(0)) emit(name);
    }, { once: true });
    sdk.addEventListener('error', stop, { once: true });
    document.addEventListener('click', onClick);
    window.addEventListener('paprika:analytics', onSignal);
    // A slow or blocked CDN gets no retries and retains at most 20 conversions.
    // Navigation never waits for it; late load events cannot flush a timed-out queue.
    timeout = window.setTimeout(stop, 10000);
    try {
      document.head.appendChild(sdk);
    } catch {
      stop();
    }
  }

  window.addEventListener('paprika:consent-change', (event) => {
    const decision = event?.detail?.analytics;
    if (decision === 'granted') start();
    else if (decision === 'denied') stop();
  });

  if (hasConsent()) start();
})();
