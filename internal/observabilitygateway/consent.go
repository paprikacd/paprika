package observabilitygateway

import (
	"encoding/json"
	"net/http"
	"strings"
)

// ConsentHandler serves the gateway's minimal, self-contained browser
// consent page at <routePrefix>/consent. The page backs the OAuth authorize
// redirect: GET <routePrefix>/authorize?... 302s here with an opaque rid,
// the page fetches the stashed request from
// <routePrefix>/authorize/pending, and approves or denies through
// <routePrefix>/authorize/consent — the exact wire shapes
// internal/api/mcp/oauth.go defines for the shared MCP server
// (pendingAuthzResponse, consentRequest, consentResponse, and the
// decisionApprove/decisionDeny values), which the observability gateway
// runs with its own route prefix, audience and supported scopes.
//
// The console session is a bearer token in localStorage, not a cookie, so
// the page attaches it to both fetches; a missing (or rejected) token
// redirects the browser through the console login, which returns here via
// the SPA's paprika_return_to mechanism. A logged-out visitor therefore
// lands on a login page, never on "invalid or expired".
//
// The gateway serves its own page instead of reusing the console SPA's
// consent screen because that screen is hardwired to the /mcp surface — its
// fetch paths, client wiring and branding all assume it. Embedding a minimal
// page here keeps the gateway self-contained; unifying the two consent
// surfaces onto one implementation is follow-up work. The paprika mark is
// embedded as a base64 data URI (consent_mark.go), so even a standalone
// gateway renders full branding with no external asset requests.
func ConsentHandler(routePrefix string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		rid := r.URL.Query().Get("rid")
		if rid == "" {
			http.Error(w, "missing rid", http.StatusBadRequest)
			return
		}
		page := strings.NewReplacer(
			"__GATEWAY_RID__", jsonStringLiteral(rid),
			"__GATEWAY_ROUTE_PREFIX__", jsonStringLiteral(routePrefix),
			"__GATEWAY_MARK__", consentMarkPNGBase64,
		).Replace(consentPageHTML)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		// The page embeds one caller-supplied value; no intermediary or back
		// button should keep a cached copy of it.
		w.Header().Set("Cache-Control", "no-store")
		//nolint:gosec,errcheck // G705 taint: rid and routePrefix reach the page only as JSON-marshaled literals (\u-escaped, see jsonStringLiteral), never raw-interpolated; the write itself is best-effort after headers are written.
		_, _ = w.Write([]byte(page))
	})
}

// jsonStringLiteral renders s as a JavaScript string literal safe to embed in
// an inline <script>: encoding/json escapes <, > and &, so a caller-supplied
// rid can never close the script element it lands in. json.Marshal cannot
// fail on a plain string; the fallback keeps that honest.
func jsonStringLiteral(s string) string {
	raw, err := json.Marshal(s)
	if err != nil {
		return `""`
	}
	return string(raw)
}

// consentPageHTML is the whole consent surface: markup, styling and script
// inline, no external assets, no framework. __GATEWAY_RID__ and
// __GATEWAY_ROUTE_PREFIX__ are replaced with JSON-marshaled string literals
// before serving — never with raw string interpolation into <script>.
//
// The decision values "approve"/"deny" in the script mirror
// decisionApprove/decisionDeny in internal/api/mcp/oauth.go, and the POST
// body mirrors consentRequest; the /authorize/pending response is read as
// pendingAuthzResponse (an absent valid field with a 200 means valid; a 400
// means invalid or expired; a 401 means the console session is missing or
// rejected and the page redirects to the console login instead).
const consentPageHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Let an agent in | Paprika</title>
<link rel="icon" href="data:image/png;base64,__GATEWAY_MARK__">
<script>
// The console's own choice of light or dark (ui/src/lib/theme-script.ts), set
// before the first paint.
(function () {
  var t;
  try { t = localStorage.getItem("paprika-insights-theme"); } catch (err) { t = null; }
  if (t !== "light" && t !== "dark") {
    t = window.matchMedia && matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light";
  }
  document.documentElement.dataset.theme = t;
})();
</script>
<style>
/* The console's tokens (ui/src/app/globals.css), as far as this page needs them. */
:root {
  color-scheme: light;
  --page: #f7f7f5; --card: #ffffff; --inset: #efeeea; --ink: #0f1115; --second: #454a54; --muted: #5f636b;
  --line: #0f1115; --live: #e94b2e; --ahead: #b9bbbf; --ahead-band: #d6d6d3; --link: #2f5e8a;
  --action: #d5401f; --action-hover: #b8361d; --on-action: #ffffff;
  --rule: rgba(15, 17, 21, 0.16); --rule-strong: rgba(15, 17, 21, 0.28);
  --warn: #8a5f22; --fail: #9c2f3a; --ring: #3e6e99;
  --cond: "Barlow Condensed", "Roboto Condensed", "Arial Narrow", sans-serif;
  --mono: "JetBrains Mono", ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  --hollow: linear-gradient(180deg, var(--line) 1.25px, var(--page) 1.25px, var(--page) 3.75px, var(--line) 3.75px);
  --track: 5px; --track-x: 20px; --text-x: 58px; --head: 68px; --foot: 40px; --drop: 24px; --edge: 24px; --stop: 22px;
}
:root[data-theme="dark"] {
  color-scheme: dark;
  --page: #0f1115; --card: #171a20; --inset: #1f232b; --ink: #f2f1ee; --second: #b9bcc2; --muted: #8e929a;
  --line: #f2f1ee; --live: #f0603f; --ahead: #5c616a; --ahead-band: #33373f; --link: #9dc1e4;
  --action: #f0603f; --action-hover: #f26d4d; --on-action: #0f1115;
  --rule: rgba(242, 241, 238, 0.15); --rule-strong: rgba(242, 241, 238, 0.26);
  --warn: #e8b66e; --fail: #f09aa2; --ring: #9dc1e4;
}
@media (min-width: 760px) {
  :root { --track: 7px; --track-x: 48px; --text-x: 112px; --head: 92px; --foot: 96px; --drop: 44px; --edge: 72px; --stop: 28px; }
}
* { box-sizing: border-box; }
html, body { margin: 0; padding: 0; }
body {
  position: relative;
  min-height: 100vh;
  background: var(--page);
  color: var(--ink);
  font: 15px/21px Barlow, -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, Helvetica, Arial, sans-serif;
}
[hidden] { display: none !important; }
p, h1, h2 { margin: 0; }
h1 { font: 600 46px/44px var(--cond); letter-spacing: -0.9px; overflow-wrap: anywhere; }
h2 { font: 600 24px/28px var(--cond); }
:focus-visible { outline: 2px solid var(--ring); outline-offset: 2px; }
code { font: 12.5px/18px var(--mono); overflow-wrap: anywhere; }

/* One line down the left, past the station this step is at, then along the
   foot of the page. When the request cannot go on, it is cut at the station. */
.track { position: absolute; left: var(--track-x); right: var(--edge); top: var(--head); bottom: var(--foot); border: solid var(--line); border-width: 0 0 var(--track) var(--track); border-bottom-left-radius: 30px; }
.reached { display: none; position: absolute; left: var(--track-x); top: var(--head); width: var(--track); height: calc(var(--drop) + var(--stop)); background: var(--line); }
.end { position: absolute; right: calc(var(--edge) - 12px); bottom: calc(var(--foot) + var(--track) / 2 - 12px); width: 24px; height: 24px; border: 5px solid var(--line); border-radius: 50%; background: var(--page); }
.station { position: absolute; left: calc(var(--track-x) + var(--track) / 2 - 12px); top: calc(var(--drop) + var(--stop) - 12px); width: 24px; height: 24px; border-radius: 50%; background: var(--live); box-shadow: 0 0 0 4px var(--page), 0 0 0 7px var(--live); }
body[data-state="fail"] .track { border-color: var(--ahead-band); }
body[data-state="fail"] .end { border-color: var(--ahead-band); }
body[data-state="fail"] .reached { display: block; }
body[data-state="fail"] .station { border: 3px solid var(--fail); box-shadow: none; transform: rotate(45deg); background: linear-gradient(var(--fail), var(--fail)) 50% 50% / 70% 2.5px no-repeat, linear-gradient(var(--fail), var(--fail)) 50% 50% / 2.5px 70% no-repeat, var(--page); }

header.brand { display: flex; align-items: center; gap: 9px; height: var(--head); padding: 0 12px; font: 700 21px/24px var(--cond); }
header.brand img { width: 26px; height: 26px; object-fit: contain; }
#theme { width: 44px; height: 44px; margin-left: auto; padding: 0; border-color: transparent; background: transparent; }
#theme:hover { background: var(--inset); }
#theme svg { width: 18px; height: 18px; }
:root:not([data-theme="dark"]) .sun, :root[data-theme="dark"] .moon { display: none; }

.body { position: relative; display: flex; flex-wrap: wrap; align-content: flex-start; gap: 40px 68px; padding: var(--drop) var(--edge) calc(var(--foot) + 56px) var(--text-x); }
main { width: 100%; max-width: 500px; min-width: 0; }
#say { margin-top: 12px; color: var(--second); font-size: 18px; line-height: 26px; }
.step { display: grid; grid-template-columns: minmax(0, 1fr); gap: 16px; max-width: 352px; margin-top: 24px; }
.rail { position: relative; height: 5px; overflow: hidden; background: var(--inset); }
.rail span { position: absolute; top: 0; bottom: 0; left: 0; width: 34%; background: var(--line); animation: rail 1.6s cubic-bezier(0.65, 0, 0.35, 1) infinite; }
@keyframes rail { from { transform: translateX(-100%); } to { transform: translateX(295%); } }
@media (prefers-reduced-motion: reduce) { .rail span { animation: none; } }
#status:empty { display: none; }
#status, .small { color: var(--muted); font-size: 13px; line-height: 18px; }
#status { font-size: 15px; line-height: 21px; }
.small b { color: var(--ink); font-weight: 600; }
.small code { display: block; }
#consent { display: grid; grid-template-columns: minmax(0, 1fr); gap: 16px; }
.warn { position: relative; padding-left: 22px; color: var(--warn); font-weight: 500; }
.warn::before { content: ""; position: absolute; left: 0; top: 5px; width: 12px; height: 10px; background: currentColor; clip-path: polygon(50% 0, 100% 100%, 0 100%); }

/* What it may do hangs from the line: solid while it is allowed, hollow while
   it is not. The tick itself is drawn as a switch. */
fieldset { min-width: 0; margin: 0; padding: 0; border: 0; border-top: 1px solid var(--rule); }
fieldset legend { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); }
fieldset label { position: relative; display: block; padding: 14px 0 14px 34px; border-bottom: 1px solid var(--rule); cursor: pointer; }
fieldset label > b { display: block; padding-right: 116px; font: 600 24px/28px var(--cond); }
fieldset label > span { color: var(--second); }
fieldset label > code { color: var(--muted); }
fieldset label::before { content: ""; position: absolute; top: 24.5px; left: calc(var(--track-x) - var(--text-x) + 2px); width: calc(var(--text-x) - var(--track-x) + 4px); height: 5px; background: var(--hollow); }
fieldset label::after { content: ""; position: absolute; top: 18px; left: 0; width: 18px; height: 18px; border: 2px solid var(--line); border-radius: 50%; background: var(--page); }
fieldset label:has(input:checked)::before { background: var(--line); }
fieldset label:has(input:checked)::after { background: var(--line); }
input[name="scope"] { appearance: none; -webkit-appearance: none; position: absolute; top: 16px; right: 0; width: 100px; height: 24px; margin: 0; cursor: pointer; background: linear-gradient(var(--ahead), var(--ahead)) 0 50% / 40px 5px no-repeat; }
input[name="scope"]::before { content: ""; position: absolute; left: 0; top: 3px; width: 18px; height: 18px; border: 4px solid var(--ahead); border-radius: 50%; background: var(--page); }
input[name="scope"]::after { content: "Off"; position: absolute; left: 49px; top: 2px; font: 500 14px/20px Barlow, -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif; color: var(--ink); }
input[name="scope"]:checked { background-image: linear-gradient(var(--line), var(--line)); }
input[name="scope"]:checked::before { left: 22px; border: 0; background: var(--live); }
input[name="scope"]:checked::after { content: "Allowed"; }

.actions { display: flex; flex-wrap: wrap; gap: 10px; }
button { height: 36px; padding: 0 14px; border: 1px solid var(--rule-strong); border-radius: 4px; background: var(--card); color: var(--ink); font: inherit; font-size: 14px; font-weight: 500; cursor: pointer; }
button:hover { background: var(--inset); }
button:disabled { opacity: 0.45; cursor: default; }
.actions button { height: 50px; font-size: 16px; }
.actions button.primary { flex: 1 1 auto; border-color: var(--action); background: var(--action); color: var(--on-action); }
.actions button.primary:hover { border-color: var(--action-hover); background: var(--action-hover); }

section.connect { display: grid; flex: 1 1 300px; align-content: start; justify-items: start; gap: 12px; min-width: 0; max-width: 460px; padding-top: 12px; border-top: 2px solid var(--line); }
section.connect p { color: var(--second); }
code.block { display: block; width: 100%; padding: 12px 14px; background: var(--inset); font-size: 13px; line-height: 21px; }
a { color: var(--link); font-weight: 500; }
@media (min-width: 760px) {
  h1 { font-size: 60px; line-height: 56px; }
  header.brand { padding: 0 28px 0 40px; }
}
@media (pointer: coarse) { section.connect button { height: 44px; } }
</style>
</head>
<body data-state="live">
<i class="track" aria-hidden="true"></i><i class="reached" aria-hidden="true"></i><i class="end" aria-hidden="true"></i>
<header class="brand">
  <img src="data:image/png;base64,__GATEWAY_MARK__" alt="" width="26" height="26">
  <span>paprika</span>
  <button id="theme" type="button" aria-label="Switch between light and dark">
    <svg class="moon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linejoin="round" aria-hidden="true"><path d="M20 14.5A8.5 8.5 0 1 1 9.5 4a7 7 0 0 0 10.5 10.5Z"/></svg>
    <svg class="sun" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" aria-hidden="true"><path d="M12 8a4 4 0 1 0 0 8 4 4 0 0 0 0-8ZM12 2v3M12 19v3M2 12h3M19 12h3M5 5l2 2M17 17l2 2M19 5l-2 2M7 17l-2 2"/></svg>
  </button>
</header>
<div class="body">
<i class="station" aria-hidden="true"></i>
<main>
  <h1 id="title">Checking it is you.</h1>
  <p id="say">Your agent waits while Paprika does.</p>
  <div class="step">
    <div id="rail" class="rail" aria-hidden="true"><span></span></div>
    <div id="status" role="status" aria-live="polite">Checking your session…</div>
    <div id="retry-wrap" class="actions" hidden>
      <button id="retry" type="button" class="primary">Try again</button>
    </div>
    <section id="consent" aria-labelledby="title" hidden>
      <p id="account" class="small" hidden></p>
      <p id="stranger" class="warn" hidden>Only go on if you started this yourself, just now. Whoever runs that address would use Paprika as you.</p>
      <fieldset id="scopes"><legend>What it may do</legend></fieldset>
      <p class="small" id="access-description"></p>
      <div class="actions" id="decision">
        <button id="approve" type="button" class="primary">Let it read</button>
        <button id="deny" type="button">Don’t allow</button>
      </div>
      <p class="small">It goes back to <b id="return-place"></b><code id="return-address"></code></p>
      <p class="small" id="client-line"></p>
      <p class="small" id="client-name">Agents choose their own names, and Paprika does not check them. Allow this only if you just started connecting it.</p>
    </section>
  </div>
</main>
<section class="connect">
  <h2>Connect another agent</h2>
  <p>This is the address of Paprika’s signals. Any agent that speaks MCP over HTTP can use it.</p>
  <code class="block" id="endpoint"></code>
  <button id="copy-endpoint" type="button">Copy the address</button>
  <p>For Claude Code, run this in a terminal. Claude and Codex sign up by themselves the first time.</p>
  <code class="block" id="claude-cmd"></code>
  <p class="small">Reading needs paprika:observe. Making dashboards and saved searches also needs paprika:insights:write, a new yes here, and your own right to write in Insights.</p>
  <a href="https://github.com/paprikacd/paprika/blob/master/docs/guides/observability-gateway.md" target="_blank" rel="noopener noreferrer">How the gateway works</a>
</section>
</div>
<script>
"use strict";

var gatewayRid = __GATEWAY_RID__;
var gatewayRoutePrefix = __GATEWAY_ROUTE_PREFIX__;
var gatewayEndpoint = window.location.origin + gatewayRoutePrefix + "/mcp";

// Fill the connect panel from this deployment's own URL so the instructions
// always match the surface the user is looking at.
var endpointEl = document.getElementById("endpoint");
if (endpointEl) { endpointEl.textContent = gatewayEndpoint; }
var cmdEl = document.getElementById("claude-cmd");
if (cmdEl) { cmdEl.textContent = "claude mcp add --transport http paprika_observe " + gatewayEndpoint; }
var copyBtn = document.getElementById("copy-endpoint");
if (copyBtn) {
  copyBtn.addEventListener("click", function () {
    navigator.clipboard.writeText(gatewayEndpoint).then(function () {
      copyBtn.textContent = "Copied";
      setTimeout(function () { copyBtn.textContent = "Copy the address"; }, 1500);
    });
  });
}

var themeBtn = document.getElementById("theme");
if (themeBtn) {
  themeBtn.addEventListener("click", function () {
    var next = document.documentElement.dataset.theme === "dark" ? "light" : "dark";
    document.documentElement.dataset.theme = next;
    try { localStorage.setItem("paprika-insights-theme", next); } catch (err) { /* it lasts until the page is left */ }
  });
}

var statusEl = document.getElementById("status");
var railEl = document.getElementById("rail");
var consentEl = document.getElementById("consent");
var retryWrapEl = document.getElementById("retry-wrap");
var retryBtn = document.getElementById("retry");
var busy = false;

// renderHead sets the page's name and its one sentence. "fail" cuts the line.
function renderHead(title, say, state) {
  document.getElementById("title").textContent = title;
  document.getElementById("say").textContent = say;
  document.body.setAttribute("data-state", state || "live");
}

// renderWaiting says what the page is waiting on while the rail moves.
function renderWaiting(title, text) {
  renderHead(title, "Your agent waits while Paprika does.");
  statusEl.textContent = text;
  railEl.hidden = false;
  consentEl.hidden = true;
  if (retryWrapEl) { retryWrapEl.hidden = true; }
}

// renderMessage shows a plain, non-technical outcome line — every failure
// path funnels here, so a user never sees a stack trace or a status code.
function renderMessage(title, say, text, canRetry) {
  renderHead(title, say, "fail");
  statusEl.textContent = text;
  railEl.hidden = true;
  consentEl.hidden = true;
  if (retryWrapEl) { retryWrapEl.hidden = !canRetry; }
}

// renderUnreachable is for every request that got no usable answer.
function renderUnreachable(text, canRetry) {
  renderMessage("The line stops here.", "Paprika can\u2019t be reached right now.", text, canRetry);
}

if (retryBtn) {
  retryBtn.addEventListener("click", function () {
    start();
  });
}

function renderInvalid() {
  renderMessage(
    "This link does not work.",
    "Nothing was let in. It is more than 10 minutes old, it was already used, or it comes from an agent Paprika has no record of.",
    "Start again from your agent. It opens a new request here."
  );
}

function setBusy(next) {
  busy = next;
  document.getElementById("approve").disabled = next;
  document.getElementById("deny").disabled = next;
}

// The page authenticates like the console's own MCP consent screen
// (ui/src/app/mcp/consent): the console session is a paprika-api bearer token
// in localStorage, not a cookie, so the fetches below attach it explicitly.
//
// That token is short-lived (an OIDC ID token, typically an hour), while the
// console's HttpOnly browser-session cookie lasts days. So an expired or
// rejected token is first renewed in place through /auth/refresh, under the
// same Web Lock and storage keys as the console's session manager
// (ui/src/lib/browser-session.ts), so open console tabs adopt the renewed
// token instead of racing it. Only when there is no session to renew does the
// user go through the console login, which returns here via the tab-scoped
// paprika_return_to key the SPA's login flow consumes after the OIDC round
// trip.
var sessionToken = null;

function consoleToken() {
  if (sessionToken) {
    return sessionToken;
  }
  try {
    return localStorage.getItem("paprika_id_token");
  } catch (err) {
    return null;
  }
}

function tokenPayload(token) {
  try {
    var part = String(token).split(".")[1].replace(/-/g, "+").replace(/_/g, "/");
    var raw = atob(part);
    var bytes = new Uint8Array(raw.length);
    for (var i = 0; i < raw.length; i++) { bytes[i] = raw.charCodeAt(i); }
    var payload = JSON.parse(new TextDecoder().decode(bytes));
    return payload && typeof payload === "object" ? payload : null;
  } catch (err) {
    return null;
  }
}

// tokenFresh is a display-side expiry check only; the server still verifies
// every token. Thirty seconds of headroom avoids sending one about to lapse.
function tokenFresh(token) {
  var payload = token && tokenPayload(token);
  return !!payload && typeof payload.exp === "number" && payload.exp * 1000 > Date.now() + 30000;
}

function sessionState() {
  try {
    var value = JSON.parse(localStorage.getItem("paprika_session_state") || "{}");
    return value && typeof value === "object" && !Array.isArray(value) ? value : {};
  } catch (err) {
    return {};
  }
}

function withSessionLock(work) {
  if (navigator.locks && navigator.locks.request) {
    return navigator.locks.request("paprika-browser-session", work);
  }
  return Promise.resolve().then(work);
}

function broadcastSessionSync() {
  if (typeof BroadcastChannel === "undefined") { return; }
  try {
    var ch = new BroadcastChannel("paprika-browser-session");
    ch.postMessage({ kind: "session-sync" });
    ch.close();
  } catch (err) { /* ignore blocked broadcast channels */ }
}

function readLoginPreference() {
  try {
    var value = JSON.parse(localStorage.getItem("paprika_login_preference") || "null");
    if (!value || typeof value !== "object" || (value.method !== "oidc" && value.method !== "basic")) {
      return null;
    }
    return value;
  } catch (err) {
    return null;
  }
}

function adoptRenewedToken(data) {
  sessionToken = data.idToken;
  try {
    var payload = tokenPayload(data.idToken) || {};
    var user = { sub: String(payload.sub || ""), email: String(payload.email || ""), name: String(payload.name || "") };
    if (typeof payload.picture === "string" && payload.picture.indexOf("https://") === 0) { user.picture = payload.picture; }
    var state = sessionState();
    localStorage.setItem("paprika_id_token", data.idToken);
    localStorage.setItem("paprika_auth_user", JSON.stringify(user));
    localStorage.setItem("paprika_session_state", JSON.stringify({
      loggedOut: false,
      refreshAvailable: typeof data.sessionRefreshAvailable === "boolean" ? data.sessionRefreshAvailable : state.refreshAvailable,
      revision: window.crypto && crypto.randomUUID ? crypto.randomUUID() : String(Date.now()) + String(Math.random())
    }));
    broadcastSessionSync();
  } catch (err) { /* storage unavailable: this page keeps the renewed token in memory */ }
}

function markSessionSignedOut() {
  sessionToken = null;
  try {
    localStorage.removeItem("paprika_id_token");
    localStorage.removeItem("paprika_auth_user");
    localStorage.setItem("paprika_session_state", JSON.stringify({
      loggedOut: true,
      refreshAvailable: false,
      revision: window.crypto && crypto.randomUUID ? crypto.randomUUID() : String(Date.now()) + String(Math.random())
    }));
    broadcastSessionSync();
  } catch (err) { /* ignore storage errors */ }
}

// renewSession resolves to { ok: true, token }, { ok: false, reason: "signin" }
// when there is no session to renew, or { ok: false, reason: "unavailable" }
// on transient 5xx/network failures so the user can retry without losing flow.
function renewSession(rejected) {
  var state = sessionState();
  if (state.loggedOut || state.refreshAvailable === false) {
    return Promise.resolve({ ok: false, reason: "signin" });
  }
  return withSessionLock(function () {
    // Another tab may have renewed while this one waited for the lock.
    var shared = null;
    try { shared = localStorage.getItem("paprika_id_token"); } catch (err) { shared = null; }
    if (shared && shared !== rejected && tokenFresh(shared)) {
      sessionToken = shared;
      return { ok: true, token: shared };
    }
    return fetch("/auth/refresh", {
      method: "POST",
      credentials: "same-origin",
      headers: { "X-Paprika-Session": "1" }
    }).then(function (resp) {
      if (resp.status === 401) {
        markSessionSignedOut();
        return { ok: false, reason: "signin" };
      }
      if (!resp.ok) {
        return { ok: false, reason: "unavailable" };
      }
      return resp.json().then(function (data) {
        if (!data || typeof data.idToken !== "string" || !tokenFresh(data.idToken)) {
          return { ok: false, reason: "unavailable" };
        }
        adoptRenewedToken(data);
        return { ok: true, token: data.idToken };
      });
    });
  }).catch(function () {
    return { ok: false, reason: "unavailable" };
  });
}

function renderSignIn(name) {
  renderWaiting("Sign in first.", (name ? "Signing in as " + name + "." : "Taking you to sign in.") + " You come straight back here.");
  document.getElementById("say").textContent = "Then you can look at what your agent asks for.";
}

function goLogin(returnTo) {
  renderSignIn("");
  var target = returnTo || (window.location.pathname + window.location.search);
  try {
    sessionStorage.setItem("paprika_return_to", target);
  } catch (err) { /* storage unavailable: query fallback still carries return_to */ }
  window.location.assign("/login/?return_to=" + encodeURIComponent(target));
}

// startSignIn mirrors the fleet consent screen (ui/src/app/mcp/consent): when
// OIDC is the active sign-in method, go directly to the identity provider with
// return_to bound to both tab sessionStorage and the server's HttpOnly flow
// cookie so the user completes MCP consent in one trip instead of landing on
// the console's app-login screen.
function startSignIn() {
  var returnTo = window.location.pathname + window.location.search;
  var pref = readLoginPreference();
  var name = pref && pref.user ? (pref.user.name || pref.user.email || "") : "";
  renderSignIn(name);
  try {
    sessionStorage.setItem("paprika_return_to", returnTo);
  } catch (err) { /* server-sealed HttpOnly flow cookie still preserves returnTo */ }

  fetch("/auth/config", { credentials: "same-origin", cache: "no-store" })
    .then(function (resp) { return resp.ok ? resp.json() : null; })
    .then(function (config) {
      var oidcEnabled = !!(config && config.oidc && config.oidc.enabled);
      var basicEnabled = !!(config && config.basic && config.basic.enabled);
      if (!oidcEnabled || (basicEnabled && pref && pref.method === "basic")) {
        goLogin(returnTo);
        return;
      }
      var redirectUri = window.location.origin + "/auth/callback";
      var params = new URLSearchParams({
        redirect_uri: redirectUri,
        return_to: returnTo
      });
      if (pref && pref.user && pref.user.email) {
        params.set("login_hint", pref.user.email);
      }
      return fetch("/auth/login?" + params.toString(), { credentials: "same-origin", cache: "no-store" })
        .then(function (loginResp) { return loginResp.ok ? loginResp.json() : null; })
        .then(function (body) {
          if (!body || typeof body.url !== "string" || !body.url || !body.codeVerifier || !body.state) {
            goLogin(returnTo);
            return;
          }
          try {
            sessionStorage.setItem("paprika_code_verifier", body.codeVerifier);
            sessionStorage.setItem("paprika_expected_state", body.state);
            sessionStorage.setItem("paprika_redirect_uri", redirectUri);
            sessionStorage.setItem("paprika_login_provider", config.oidc.provider === "google" ? "google" : "oidc");
            sessionStorage.setItem("paprika_return_to", returnTo);
          } catch (err) { /* HttpOnly paprika_oidc_flow cookie carries PKCE and returnTo */ }
          window.location.assign(body.url);
        });
    })
    .catch(function () {
      goLogin(returnTo);
    });
}

function authHeaders(extra) {
  var headers = extra || {};
  var token = consoleToken();
  if (token) {
    headers["Authorization"] = "Bearer " + token;
  }
  return headers;
}

function start() {
  renderWaiting("Checking it is you.", "Checking your session\u2026");
  var token = consoleToken();
  var ready = tokenFresh(token)
    ? Promise.resolve({ ok: true, token: token })
    : renewSession(token);
  ready.then(function (outcome) {
    if (!outcome.ok) {
      if (outcome.reason === "unavailable") {
        renderUnreachable("Your agent is still waiting, so nothing is lost.", true);
        return;
      }
      startSignIn();
      return;
    }
    sessionToken = outcome.token;
    loadPending(true);
  });
}

function loadPending(mayRenew) {
  renderWaiting("Reading what it asks.", "Loading the request\u2026");
  fetch(gatewayRoutePrefix + "/authorize/pending?rid=" + encodeURIComponent(gatewayRid), {
    credentials: "same-origin",
    headers: authHeaders()
  }).then(function (resp) {
    if (resp.status === 401) {
      // A token the console authenticator rejects (revoked, or expired in
      // flight): renew once, then start sign-in directly. A genuinely bad or
      // expired rid is a 400 and renders invalid.
      var rejected = consoleToken();
      sessionToken = null;
      if (mayRenew) {
        renewSession(rejected).then(function (outcome) {
          if (outcome.ok) { loadPending(false); }
          else if (outcome.reason === "unavailable") { renderUnreachable("Your agent is still waiting, so nothing is lost.", true); }
          else { startSignIn(); }
        });
      } else {
        startSignIn();
      }
      return null;
    }
    if (resp.status >= 500) {
      renderUnreachable("Your agent is still waiting, so nothing is lost.", true);
      return null;
    }
    if (!resp.ok) {
      renderInvalid();
      return null;
    }
    return resp.json();
  }).then(function (rec) {
    if (rec === null) {
      return;
    }
    // Mirrors pendingAuthzResponse: no client_id means nothing valid to
    // consent to (valid:false, an expired rid, or an unknown shape all land
    // here — the server fails closed on each).
    if (!rec || rec.valid === false || !rec.client_id) {
      renderInvalid();
      return;
    }
    render(rec);
  }).catch(function () {
    renderUnreachable("Your agent is still waiting, so nothing is lost.", true);
  });
}

// returnPlace says where an answer goes back to. A loopback address is the
// computer this browser runs on.
function returnPlace(address) {
  try {
    var url = new URL(address);
    var local = ["localhost", "127.0.0.1", "[::1]"].indexOf(url.hostname) !== -1;
    return { local: local, name: local ? "this computer" : url.host };
  } catch (err) {
    return { local: false, name: String(address || "an address it did not give") };
  }
}

var SCOPE_WORDS = {
  "paprika:observe": ["Read your signals", "Metrics, logs, traces and saved dashboards you can already see."],
  "paprika:insights:write": ["Make dashboards", "And change them, and saved searches, as far as your own rights go. Never sources or applications."]
};

// labelApprove keeps the button's words in step with what is ticked.
function labelApprove() {
  var on = checkedScopes();
  var reads = on.indexOf("paprika:observe") !== -1;
  var makes = on.indexOf("paprika:insights:write") !== -1;
  document.getElementById("approve").textContent =
    reads && makes ? "Let it read and make" : reads ? "Let it read" : makes ? "Let it make" : "Let it in";
}

// render fills the consent form. Every server-supplied string lands via
// textContent / input.value — never innerHTML — so a hostile client_id or
// scope cannot inject markup.
function render(rec) {
  var back = returnPlace(rec.redirect_uri);
  var calls = rec.client_name ? "It calls itself " + rec.client_name : "It gives no name for itself";
  renderHead(
    back.local ? "Let it read your signals?" : "Do you know this one?",
    back.local ? calls + " and runs on this computer." : calls + ", and it does not run on this computer."
  );
  document.getElementById("stranger").hidden = back.local;
  document.getElementById("return-place").textContent = back.name;
  document.getElementById("return-address").textContent = rec.redirect_uri || "";

  // Who approves, for the eye only: the server reads the token itself.
  var who = tokenPayload(consoleToken()) || {};
  var account = document.getElementById("account");
  account.hidden = !(who.name || who.email);
  account.textContent = [who.name, who.email, "signed in"].filter(Boolean).join(", ");

  var clientCode = document.createElement("code");
  clientCode.textContent = rec.client_id;
  var clientLine = document.getElementById("client-line");
  clientLine.textContent = "It signed up as ";
  clientLine.appendChild(clientCode);

  // An agent that goes back to a website gets "Don't allow" as the first and
  // red button. What is offered and granted is the same.
  var approve = document.getElementById("approve");
  var deny = document.getElementById("deny");
  approve.className = back.local ? "primary" : "";
  deny.className = back.local ? "" : "primary";
  document.getElementById("decision").appendChild(back.local ? deny : approve);

  var scopes = String(rec.scope || "").split(/\s+/).filter(Boolean);
  if (scopes.length === 0) {
    // A request that asked for nothing retains the read-only default.
    // Never add authoring permission to a legacy or read-only request.
    scopes = ["paprika:observe"];
  }
  var box = document.getElementById("scopes");
  if (box.querySelectorAll) {
    var existingLabels = box.querySelectorAll("label");
    for (var j = 0; j < existingLabels.length; j++) {
      if (existingLabels[j].parentNode) { existingLabels[j].parentNode.removeChild(existingLabels[j]); }
    }
  }
  scopes.forEach(function (scope) {
    var label = document.createElement("label");
    var cb = document.createElement("input");
    cb.type = "checkbox";
    cb.name = "scope";
    cb.value = scope;
    cb.checked = true;
    cb.setAttribute("role", "switch");
    cb.addEventListener("change", labelApprove);
    label.appendChild(cb);
    var words = SCOPE_WORDS[scope];
    var name = document.createElement("b");
    name.textContent = words ? words[0] : scope;
    label.appendChild(name);
    if (words) {
      var detail = document.createElement("span");
      detail.textContent = words[1] + " ";
      label.appendChild(detail);
      var code = document.createElement("code");
      code.textContent = scope;
      label.appendChild(code);
    }
    box.appendChild(label);
  });

  document.getElementById("access-description").textContent = scopes.indexOf("paprika:insights:write") !== -1
    ? "What it asked for starts as allowed. Turn off what it should not have. Access it was given before stays as it was."
    : "It can only read, and only what you can read yourself.";
  labelApprove();

  document.getElementById("approve").onclick = function () { decide(rec, "approve", true); };
  document.getElementById("deny").onclick = function () { decide(rec, "deny", true); };
  statusEl.textContent = "";
  railEl.hidden = true;
  var retryWrap = document.getElementById("retry-wrap");
  if (retryWrap) { retryWrap.hidden = true; }
  consentEl.hidden = false;
}

function checkedScopes() {
  var boxes = document.querySelectorAll('input[name="scope"]:checked');
  var out = [];
  for (var i = 0; i < boxes.length; i++) {
    out.push(boxes[i].value);
  }
  return out;
}

// decide POSTs the consent decision. The "approve"/"deny" values mirror
// decisionApprove/decisionDeny in internal/api/mcp/oauth.go, and the body
// mirrors consentRequest; both outcomes answer with consentResponse's
// redirectTo, which is the only navigation target the page ever follows.
function decide(rec, decision, mayRenew) {
  if (busy && mayRenew) {
    return;
  }
  setBusy(true);
  renderWaiting(decision === "approve" ? "Letting it in." : "Keeping it out.", "One moment.");

  var body = {
    client_id: rec.client_id,
    redirect_uri: rec.redirect_uri,
    state: rec.state,
    code_challenge: rec.code_challenge,
    code_challenge_method: rec.code_challenge_method,
    scopes: checkedScopes(),
    decision: decision
  };

  fetch(gatewayRoutePrefix + "/authorize/consent", {
    method: "POST",
    credentials: "same-origin",
    headers: authHeaders({ "Content-Type": "application/json" }),
    body: JSON.stringify(body)
  }).then(function (resp) {
    if (resp.status === 401) {
      // The token lapsed between loading this page and deciding. The server
      // rejected the decision before acting on it, so renew and resend once.
      var rejected = consoleToken();
      sessionToken = null;
      if (mayRenew) {
        renewSession(rejected).then(function (outcome) {
          if (outcome.ok) { decide(rec, decision, false); }
          else if (outcome.reason === "unavailable") { setBusy(false); renderUnreachable("Your agent is still waiting, so nothing is lost.", true); }
          else { startSignIn(); }
        });
      } else {
        startSignIn();
      }
      return null;
    }
    if (!resp.ok) {
      renderMessage("That did not go through.", "Paprika did not accept the answer.", "Close this page and start again from your agent.");
      return null;
    }
    return resp.json();
  }).then(function (resp) {
    if (resp === null) {
      return;
    }
    // consentResponse answers with the camelCase redirectTo the shared MCP
    // server mints (internal/api/mcp/oauth.go) — the only navigation target
    // the page ever follows.
    if (resp && typeof resp.redirectTo === "string" && resp.redirectTo) {
      window.location.assign(resp.redirectTo);
      return;
    }
    renderMessage("That did not go through.", "Paprika gave no address to go back to.", "Close this page and start again from your agent.");
  }).catch(function () {
    setBusy(false);
    renderUnreachable("Your answer may not have arrived. Start again from your agent.");
  });
}

start();
</script>
</body>
</html>`
