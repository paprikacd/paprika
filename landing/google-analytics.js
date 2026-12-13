(function (root) {
  "use strict";
  const KEY = "paprika-cookie-consent-v1";
  const LEGACY_KEY = "paprika-website-analytics-v1";
  const ALLOWED_EVENTS = new Set([
    "get_started",
    "cli_download",
    "docs_open",
    "demo_open",
    "blog_open",
    "compare_open",
    "tool_open",
    "tool_complete",
    "mcp_copy",
    "code_copy",
    "docs_search",
  ]);

  function allowedPath(pathname) {
    if (typeof pathname !== "string") return false;
    if (pathname === "/paprika/" || pathname === "/paprika/index.html" || pathname === "/paprika/tour.html") return true;
    if (
      pathname.startsWith("/paprika/docs/") ||
      pathname.startsWith("/paprika/blog/") ||
      pathname.startsWith("/paprika/kubernetes/") ||
      pathname.startsWith("/paprika/compare/") ||
      pathname.startsWith("/paprika/tools/") ||
      pathname.startsWith("/paprika/examples/")
    ) return true;
    return false;
  }

  function hasGA(config) {
    return Boolean(
      config &&
      config.enabled === true &&
      config.gaPrivacyReviewed === true &&
      /^G-[A-Z0-9]+$/.test(config.gaMeasurementId || "")
    );
  }

  function hasFlaggr(config) {
    return Boolean(config && config.flaggrEnabled === true);
  }

  function eligible(config, location, navigator, win) {
    if (!config || (!hasGA(config) && !hasFlaggr(config))) return false;
    if (!/^https:\/\/[^/?#]+$/.test(config.origin || "")) return false;
    if (!location || location.origin !== config.origin) return false;
    if (!allowedPath(location.pathname)) return false;
    if (win && win.top && win.self && win.top !== win.self) return false;
    if (navigator && (navigator.doNotTrack === "1" || navigator.globalPrivacyControl === true)) return false;
    return true;
  }

  function readConsent(win) {
    try {
      const primary = win.localStorage ? win.localStorage.getItem(KEY) : null;
      if (primary === "granted" || primary === "denied") return { ok: true, value: primary };
    } catch { /* fall through to sessionStorage */ }
    try {
      if (win.sessionStorage) {
        const s = win.sessionStorage.getItem(KEY) || win.sessionStorage.getItem(LEGACY_KEY);
        if (s === "granted" || s === "denied") return { ok: true, value: s };
        return { ok: true, value: null };
      }
      if (win.localStorage) return { ok: true, value: null };
    } catch {
      return { ok: false, value: "denied" };
    }
    return { ok: false, value: "denied" };
  }

  function writeConsent(win, value) {
    let persisted = false;
    try {
      if (win.localStorage) {
        win.localStorage.setItem(KEY, value);
        persisted = true;
      }
    } catch { /* fallback below */ }
    try {
      if (win.sessionStorage) {
        win.sessionStorage.setItem(KEY, value);
        persisted = true;
      }
    } catch {
      try {
        if (win.sessionStorage) win.sessionStorage.removeItem(KEY);
      } catch { /* ignore */ }
    }
    if (!persisted && value === "denied") {
      try {
        if (win.localStorage) { win.localStorage.removeItem(KEY); persisted = true; }
      } catch { /* ignore */ }
      try {
        if (win.sessionStorage) { win.sessionStorage.removeItem(KEY); persisted = true; }
      } catch { /* ignore */ }
    }
    return persisted;
  }

  function emitConsent(win, analytics) {
    try {
      if (typeof win.dispatchEvent === "function" && typeof win.CustomEvent === "function") {
        win.dispatchEvent(new win.CustomEvent("paprika:consent-change", { detail: { analytics } }));
      }
    } catch { /* never interrupt UI */ }
  }

  function boot(win, doc, config) {
    if (!eligible(config, win.location, win.navigator, win)) return;
    if (doc.getElementById("paprika-cookie-banner")) return;
    const stored = readConsent(win);
    if (!stored.ok) return;

    let choice = stored.value; // "granted" | "denied" | null
    let gaLoaded = false;
    let flaggrActivated = false;
    const gaEnabled = hasGA(config);
    const flaggrEnabled = hasFlaggr(config);

    // Build accessible cookie consent banner
    const banner = doc.createElement("section");
    banner.id = "paprika-cookie-banner";
    banner.className = "cookie-banner";
    banner.setAttribute("role", "region");
    banner.setAttribute("aria-label", "Cookie and analytics preferences");

    const grid = doc.createElement("div");
    grid.className = "cookie-banner-grid";

    const copy = doc.createElement("div");
    const eyebrow = doc.createElement("p");
    eyebrow.className = "cookie-banner-eyebrow";
    eyebrow.textContent = "Cookies & analytics";

    const desc = doc.createElement("p");
    desc.className = "cookie-banner-text";
    if (gaEnabled && flaggrEnabled) {
      desc.textContent = "We use optional analytics cookies (Google Analytics 4 and Flaggr) to understand how visitors read the Paprika docs and guides. Nothing loads until you accept, and no cluster, console, or account data is collected. ";
    } else if (gaEnabled) {
      desc.textContent = "We use optional Google Analytics 4 cookies to measure visits to the public Paprika site. Nothing loads until you accept, and no cluster, console, or account data is collected. ";
    } else {
      desc.textContent = "We use optional Flaggr analytics to understand which Paprika documentation pages and guides are useful. Nothing loads until you accept, and no cluster, console, or account data is collected. ";
    }

    if (gaEnabled) {
      const privacy = doc.createElement("a");
      privacy.href = "https://policies.google.com/privacy";
      privacy.textContent = "Google Privacy Policy";
      privacy.rel = "noopener noreferrer";
      desc.append(privacy);
    }

    const details = doc.createElement("details");
    details.className = "cookie-banner-details";
    const summary = doc.createElement("summary");
    summary.textContent = "What gets measured";
    const list = doc.createElement("ul");
    if (gaEnabled) {
      const li = doc.createElement("li");
      li.textContent = "Google Analytics 4: path-only page views and fixed interaction counts (no query strings, no Google Signals, no ad personalization, host-only /paprika/ cookies).";
      list.append(li);
    }
    if (flaggrEnabled) {
      const li = doc.createElement("li");
      li.textContent = "Flaggr: pageviews, Web Vitals, and fixed conversion intents (docs search, code copy, CLI downloads).";
      list.append(li);
    }
    const liDnt = doc.createElement("li");
    liDnt.textContent = "Browser Do Not Track (DNT) and Global Privacy Control (GPC) are always respected. You can change your choice any time from the footer.";
    list.append(liDnt);
    details.append(summary, list);

    const status = doc.createElement("p");
    status.className = "cookie-banner-status";
    status.setAttribute("role", "status");
    status.setAttribute("aria-live", "polite");

    copy.append(eyebrow, desc, details, status);

    const actions = doc.createElement("div");
    actions.className = "cookie-banner-actions";
    const accept = doc.createElement("button");
    accept.type = "button";
    accept.className = "cookie-btn cookie-btn--accept";
    accept.textContent = "Accept analytics";

    const decline = doc.createElement("button");
    decline.type = "button";
    decline.className = "cookie-btn";
    decline.textContent = "Decline";

    actions.append(accept, decline);
    grid.append(copy, actions);
    banner.append(grid);
    doc.body.append(banner);

    // Add quiet "Cookie preferences" trigger to site footer nav when available
    if (typeof doc.querySelector === "function") {
      const footerNav = doc.querySelector("footer nav");
      if (footerNav && !footerNav.querySelector("[data-cookie-preferences]")) {
        const trigger = doc.createElement("button");
        trigger.type = "button";
        trigger.className = "cookie-prefs-trigger";
        trigger.setAttribute("data-cookie-preferences", "true");
        trigger.textContent = "Cookie preferences";
        trigger.addEventListener("click", () => {
          banner.hidden = false;
          status.textContent = choice === "granted"
            ? "Current choice: optional analytics enabled."
            : "Current choice: optional analytics declined.";
          accept.focus();
        });
        footerNav.append(trigger);
      }
    }

    function render() {
      banner.hidden = choice === "granted" || choice === "denied";
      accept.disabled = choice === "granted";
      decline.textContent = choice === "granted" ? "Turn analytics off" : "Decline";
    }

    function startGA() {
      if (!gaEnabled || gaLoaded || choice !== "granted" || !eligible(config, win.location, win.navigator, win)) return;
      gaLoaded = true;
      win["ga-disable-" + config.gaMeasurementId] = false;
      win.dataLayer = win.dataLayer || [];
      function gtag() { win.dataLayer.push(arguments); }
      win.gtag = gtag;
      const safeLocation = config.origin + win.location.pathname;
      gtag("consent", "default", {
        analytics_storage: "granted",
        ad_storage: "denied",
        ad_user_data: "denied",
        ad_personalization: "denied",
      });
      gtag("js", new Date());
      gtag("config", config.gaMeasurementId, {
        send_page_view: false,
        cookie_prefix: "paprika",
        cookie_path: "/paprika/",
        cookie_domain: "none",
        allow_google_signals: false,
        allow_ad_personalization_signals: false,
        page_location: safeLocation,
        page_referrer: "",
        page_title: doc.title || "Paprika",
      });
      gtag("event", "page_view", { send_to: config.gaMeasurementId });
      const script = doc.createElement("script");
      script.id = "paprika-ga-script";
      script.async = true;
      script.referrerPolicy = "no-referrer";
      script.src = "https://www.googletagmanager.com/gtag/js?id=" + config.gaMeasurementId;
      doc.head.append(script);
    }

    function startAll() {
      if (choice !== "granted" || !eligible(config, win.location, win.navigator, win)) return;
      if (gaEnabled) startGA();
      if (flaggrEnabled) {
        flaggrActivated = true;
        emitConsent(win, "granted");
      }
    }

    if (typeof win.addEventListener === "function") {
      win.addEventListener("paprika:analytics", (event) => {
        if (!gaLoaded || choice !== "granted" || typeof win.gtag !== "function") return;
        const name = event && event.detail ? event.detail.name : null;
        if (typeof name === "string" && ALLOWED_EVENTS.has(name)) {
          win.gtag("event", name, { send_to: config.gaMeasurementId });
        }
      });
    }

    accept.addEventListener("click", () => {
      if (!writeConsent(win, "granted")) {
        status.textContent = "Browser storage is unavailable; optional analytics remains off.";
        return;
      }
      choice = "granted";
      status.textContent = "Optional analytics enabled.";
      render();
      startAll();
    });

    decline.addEventListener("click", () => {
      const wasActive = gaLoaded || flaggrActivated;
      if (gaEnabled) {
        win["ga-disable-" + config.gaMeasurementId] = true;
        win.dataLayer = [];
      }
      emitConsent(win, "denied");
      const persisted = writeConsent(win, "denied");
      choice = "denied";
      render();
      if (!persisted) {
        banner.hidden = false;
        status.textContent = "Analytics paused on this page. Browser storage is unavailable; close this tab to clear prior preferences.";
        return;
      }
      if (wasActive && win.location && typeof win.location.reload === "function") {
        win.location.reload();
      }
    });

    render();
    if (choice === "granted") startAll();
  }

  if (typeof module !== "undefined" && module.exports) {
    module.exports = { KEY, allowedPath, hasGA, hasFlaggr, eligible, boot };
  } else {
    boot(root, root.document, root.PAPRIKA_ANALYTICS);
  }
})(typeof window === "undefined" ? globalThis : window);
