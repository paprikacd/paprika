# Growth, Search Console, Flaggr & Adoption Measurement

This guide documents how Paprika measures public documentation reach, interactive tool engagement, and open-source adoption without unauthorized data collection, querystring fragmentation, or statistical overclaiming on small samples.

## Measurement Surfaces & Boundaries

| Surface | Data Collected | Privacy & Consent Boundary |
| --- | --- | --- |
| **Google Search Console** | Search queries, impressions, clicks, CTR, indexed canonical URLs, sitemap status | Search-engine aggregate reporting; requires verified property ownership on `https://paprikacd.github.io/paprika/` |
| **Flaggr (`landing/analytics.js`)** | Canonical pageviews, scroll, errors, Web Vitals, and allowlisted aggregate intent events (`get_started`, `cli_download`, `docs_open`, `demo_open`, `blog_open`, `compare_open`, `tool_open`, `tool_complete`, `mcp_copy`, `code_copy`, `docs_search`) | Strictly opt-in via unified consent (`paprika-cookie-consent-v1 === "granted"`), DNT/GPC fail-closed, never transmits pasted YAML or search query text |
| **Google Analytics 4 (`landing/google-analytics.js`)** | Optional aggregate pageviews with stripped query/hash and disabled advertising signals | Strictly opt-in via unified consent; disabled by default until `GA_MEASUREMENT_ID` is configured |
| **GitHub Repository API** | Stars, forks, release binary downloads, issue/PR contributors | Public repository metadata polled in weekly reporting; never tied to individual website sessions |

## Canonical Path Normalization

Querystring variants (`?utm_source=...`, `?q=...`, `?tab=...`) fragment attribution across reports. Both `landing/analytics.js` and `landing/google-analytics.js` normalize paths to the canonical `<origin><pathname>` route under `/paprika/`, stripping query strings and hash fragments before reporting while preserving organic landing-page attribution at the session boundary.

## Search Console & Flaggr Join Contract

1. Verify `https://paprikacd.github.io/paprika/` in Google Search Console and submit `https://paprikacd.github.io/paprika/sitemap.xml`.
2. Join Search Console landing-page URLs with Flaggr canonical page paths strictly at the **URL-route aggregate level** (never per-user):
   - Acquisition: GSC impressions -> GSC clicks -> Flaggr canonical landing sessions.
   - Documentation engagement: `docs_open`, `blog_open`, `compare_open`, `docs_search`.
   - Activation: `demo_open`, `tool_open`, `tool_complete`, `get_started`, `cli_download`.
3. Exclude localhost, headless Playwright browsers, and CI preview URLs (enforced in `analytics.js` by requiring `location.origin === "https://paprikacd.github.io"` and `location.pathname.startsWith("/paprika/")`).

## Core Web Vitals & CLS Guardrail

Historical Flaggr sampling observed a homepage CLS outlier (~0.93 on an unpinned layout sample). The public site now reserves explicit dimensions and `aspect-ratio` containers on hero captures, diagram frames, and interactive showcases, and `landing/verify-browser.mjs` verifies zero horizontal overflow and low layout shift on every pull request.

## Weekly KPI Review Template

Always record denominator, sample size, source, and prior period. **Never claim statistically meaningful improvement on small sample sizes** (for example, fewer than 100 sessions per route):

| Metric | Source | Current Period | Prior Period | Denominator / Sample Size | Notes |
| --- | --- | --- | --- | --- | --- |
| Indexed eligible routes | GSC | — | — | Total `sitemap.xml` URLs | Flag any `Excluded` canonical mismatch |
| Non-branded search clicks | GSC | — | — | Non-branded impressions | Separate docs, compare, blog, tools |
| Landing -> Docs / Install rate | Flaggr | — | — | Consented canonical sessions | Require `n >= 100` before directional calls |
| Tool completion count | Flaggr | — | — | `tool_open` sessions | Aggregate `tool_complete` only; zero input capture |
| Release binary downloads | GitHub API | — | — | Tagged release assets | Exclude CI verification hits where identifiable |
| Homepage CLS (p75) | Flaggr / Playwright | — | — | Measured page loads | Target `< 0.10` |
