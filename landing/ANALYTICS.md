# Public website analytics and cookie consent

The Paprika public website (`https://paprikacd.github.io/paprika/`) uses a
**unified opt-in cookie consent banner** (`landing/google-analytics.js` +
`landing/cookie-banner.css`) governing **both** optional **Google Analytics 4**
and **Flaggr** analytics across the landing page, documentation (`/docs/`),
engineering blog (`/blog/`), and console tour (`/tour.html`).

No analytics script, request, or analytics cookie loads until the visitor clicks
**Accept analytics**. No telemetry is ever added to the Paprika console,
operator, cluster workloads, CLI, or interactive `/demo/` and `/charts/` views.

## Enabling Google Analytics 4

Google Analytics 4 is **disabled by default** in source (no fictional
measurement IDs are committed). To enable GA4 on GitHub Pages without editing
source files:

1. Provision a dedicated GA4 web stream for `https://paprikacd.github.io/paprika/`.
2. In GA4 Admin, disable Enhanced Measurement, Google Signals, user-provided
   data collection, advertising links, and cross-domain measurement.
3. Set the GitHub Actions repository variable `GA_MEASUREMENT_ID` to your public
   `G-XXXXXXXXXX` measurement ID (Settings → Secrets and variables → Actions →
   Variables).
4. Trigger **Deploy Paprika Website to GitHub Pages** (or push to `master`).
   `build-content.mjs` validates `^G-[A-Z0-9]{4,32}$` and emits
   `analytics-config.js` automatically.

## Privacy & consent guarantees

- **Strict opt-in for all vendors:** Both Google Analytics 4 (`google-analytics.js`)
  and Flaggr (`analytics.js`) wait for `paprika-cookie-consent-v1 === "granted"`
  (or a live `paprika:consent-change` event). Declining sends zero requests.
- **Browser privacy signals respected:** `navigator.doNotTrack === "1"` and
  `navigator.globalPrivacyControl === true` always fail closed (no banner, no
  vendor scripts).
- **Sanitized GA4 payloads:** `page_location` strips query strings (`?q=...`)
  and hashes (`#...`); `page_referrer` is blank; `ad_storage`, `ad_user_data`,
  and `ad_personalization` remain `denied`; cookies are host-only under
  `cookie_path: "/paprika/"` with `cookie_prefix: "paprika"`.
- **Reversible choice:** Every page footer includes a **Cookie preferences**
  button to inspect status, opt in, or turn analytics off. Withdrawal sets
  `window["ga-disable-<id>"] = true`, drops `dataLayer`, revokes Flaggr, persists
  `"denied"`, and reloads if a vendor script had already loaded.

## Verification

```sh
node --test hack/test-landing-analytics.cjs
node --test landing/analytics.test.mjs
bash hack/test-landing-install.sh
node hack/test-landing-analytics-browser.cjs
```
