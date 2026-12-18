package main

import (
	"log/slog"
	"net/http"
)

// serveLocalLabWidget serves a lightweight, self-contained floating control
// drawer injected ONLY into HTML served by hack/local-dev (never part of
// production UI code). It lets operators trigger rollouts, inject correlated
// health/event/alert incidents, advance/abort active rollouts, inspect signed
// alert webhooks, and jump directly to every validation experience.
func serveLocalLabWidget(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if _, err := w.Write([]byte(localLabWidgetJS)); err != nil {
		slog.Debug("write local lab widget failed", "error", err)
	}
}

const localLabWidgetJS = `(function () {
  if (window.__PAPRIKA_LOCAL_LAB_MOUNTED__) return;
  window.__PAPRIKA_LOCAL_LAB_MOUNTED__ = true;

  var host = document.createElement("div");
  host.id = "paprika-local-lab-root";
  host.style.cssText = "position:fixed;right:16px;bottom:16px;z-index:99999;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,sans-serif;";
  var shadow = host.attachShadow({ mode: "open" });

  var style = document.createElement("style");
  style.textContent = [
    ".pill{display:flex;align-items:center;gap:8px;padding:9px 14px;border-radius:999px;border:1px solid #334155;background:#0f172a;color:#f8fafc;font-size:12px;font-weight:600;cursor:pointer;box-shadow:0 10px 28px rgba(15,23,42,.35);}",
    ".pill:hover{background:#1e293b;}",
    ".dot{width:8px;height:8px;border-radius:999px;background:#22c55e;display:inline-block;}",
    ".dot.warn{background:#f97316;box-shadow:0 0 8px #f97316;}",
    ".panel{width:380px;max-height:82vh;overflow:auto;background:#0b1220;color:#e2e8f0;border:1px solid #334155;border-radius:12px;box-shadow:0 20px 50px rgba(2,6,23,.55);padding:14px;display:none;}",
    ".panel.open{display:block;}",
    ".hdr{display:flex;align-items:center;justify-content:space-between;margin-bottom:10px;padding-bottom:8px;border-bottom:1px solid #1e293b;}",
    ".title{font-size:13px;font-weight:700;color:#f8fafc;}",
    ".close{background:none;border:none;color:#94a3b8;font-size:16px;cursor:pointer;padding:2px 6px;}",
    ".sec{margin:10px 0;}",
    ".sec-t{font-size:10px;text-transform:uppercase;letter-spacing:.08em;color:#94a3b8;margin-bottom:6px;font-weight:700;}",
    ".grid{display:grid;grid-template-columns:1fr 1fr;gap:6px;}",
    ".btn{padding:7px 9px;border-radius:7px;border:1px solid #334155;background:#1e293b;color:#f1f5f9;font-size:11px;font-weight:600;cursor:pointer;text-align:left;}",
    ".btn:hover{background:#334155;border-color:#64748b;}",
    ".btn.danger{border-color:#7f1d1d;background:#450a0a;color:#fecaca;}",
    ".btn.danger:hover{background:#7f1d1d;}",
    ".btn.ok{border-color:#14532d;background:#052e16;color:#bbf7d0;}",
    ".btn.ok:hover{background:#14532d;}",
    ".row{display:flex;align-items:center;justify-content:space-between;gap:6px;padding:6px 8px;border-radius:7px;background:#111827;border:1px solid #1f2937;margin-bottom:5px;font-size:11px;}",
    ".badge{padding:2px 6px;border-radius:999px;font-size:10px;font-weight:700;background:#1e293b;color:#93c5fd;}",
    ".badge.bad{background:#7f1d1d;color:#fecaca;}",
    ".badge.good{background:#14532d;color:#bbf7d0;}",
    ".mini{padding:3px 7px;border-radius:5px;border:1px solid #475569;background:#1e293b;color:#f8fafc;font-size:10px;cursor:pointer;}",
    ".mini:hover{background:#334155;}",
    ".links{display:flex;flex-direction:column;gap:4px;}",
    ".lnk{color:#93c5fd;text-decoration:none;font-size:11px;padding:4px 6px;border-radius:5px;background:#111827;border:1px solid #1e293b;}",
    ".lnk:hover{background:#1e293b;color:#e0f2fe;}",
    ".code{font-family:ui-monospace,SFMono-Regular,Menlo,monospace;font-size:10px;background:#020617;border:1px solid #1e293b;padding:6px 8px;border-radius:6px;color:#cbd5e1;word-break:break-all;}",
    ".toast{font-size:11px;color:#86efac;margin-top:6px;min-height:15px;}",
    ".form{display:flex;gap:5px;flex-wrap:wrap;margin-top:4px;}",
    "select{background:#111827;color:#f1f5f9;border:1px solid #334155;border-radius:6px;padding:5px 6px;font-size:11px;flex:1;}"
  ].join("\n");

  var wrap = document.createElement("div");
  wrap.innerHTML = [
    '<button class="pill" id="toggle-btn"><span class="dot" id="status-dot"></span><span>🌶️ Local Lab</span><span id="scenario-tag" style="color:#94a3b8;font-weight:500;">mock k8s</span></button>',
    '<div class="panel" id="panel">',
      '<div class="hdr"><span class="title">🌶️ Paprika Local Mock K8s Lab</span><button class="close" id="close-btn">✕</button></div>',
      '<div class="sec"><div class="sec-t">One-Click Scenarios</div>',
        '<div class="grid">',
          '<button class="btn danger" data-sc="canary-bad-release">🔥 Bad Canary + Alert</button>',
          '<button class="btn ok" data-sc="canary-healthy-release">🚀 Auto Canary (Edge)</button>',
          '<button class="btn" data-sc="bluegreen-preview">🔵🟢 Blue-Green Preview</button>',
          '<button class="btn danger" data-sc="oom-crashloop">💥 OOM CrashLoop</button>',
          '<button class="btn danger" data-sc="db-latency-spike">🌊 DB Latency Spike</button>',
          '<button class="btn ok" data-sc="recover-all">✨ Recover All Apps</button>',
        '</div>',
      '</div>',
      '<div class="sec"><div class="sec-t">Trigger Custom Rollout</div>',
        '<div class="form">',
          '<select id="ro-app">',
            '<option value="commerce/checkout-api">commerce/checkout-api (Canary)</option>',
            '<option value="payments/payments-ledger">payments/payments-ledger (BlueGreen)</option>',
            '<option value="platform/edge-gateway">platform/edge-gateway (Canary)</option>',
            '<option value="search/search-indexer">search/search-indexer (Canary)</option>',
          '</select>',
          '<select id="ro-mode">',
            '<option value="healthy">Healthy (Auto-Advance)</option>',
            '<option value="failing">Failing (5xx + Alert)</option>',
          '</select>',
          '<button class="btn ok" id="ro-trigger" style="flex:0 0 auto;">Trigger</button>',
        '</div>',
      '</div>',
      '<div class="sec"><div class="sec-t">Active Rollouts (Live K8s CRs)</div><div id="rollouts-list">Loading…</div></div>',
      '<div class="sec"><div class="sec-t">Validation Journeys</div>',
        '<div class="links">',
          '<a class="lnk" href="/dashboard/insights/?dashboard=tracing-alert-correlation">★ Tracing, Alerts & Event Correlation Showcase</a>',
          '<a class="lnk" href="/dashboard/insights/?panel=alerts">1. Alerts Console (7 Firing incl. Tracing, 1 Silenced)</a>',
          '<a class="lnk" href="/dashboard/insights/?panel=events">2. Events & Correlation Tree (Deploy → Trace → Alert)</a>',
          '<a class="lnk" href="/dashboard/application/?namespace=commerce&name=checkout-api&tab=health">3. App Health, Breached SLO, Alerts & Embedded Metrics</a>',
          '<a class="lnk" href="/dashboard/application/?namespace=commerce&name=checkout-api&tab=resources">4. Resource Tree Traversal, Triage & Live Pod Logs</a>',
          '<a class="lnk" href="/dashboard/insights/?dashboard=checkout-api-overview">5. Checkout API Dashboard (App Strip, Events, Traces)</a>',
          '<a class="lnk" href="/dashboard/rollouts/">6. Canary & Blue-Green Rollout Control Board</a>',
          '<a class="lnk" href="/dashboard/application/?namespace=commerce&name=cart-service">7. OutOfSync Config Drift Diff & Live Sync (cart-service)</a>',
          '<a class="lnk" href="/dashboard/pipelines/intelligence/">8. Intelligence (Casebooks, Incident Replay, Atlas)</a>',
          '<a class="lnk" href="/dashboard/observability/">9. Observability Gateway (Providers, Catalog & MCP Usage)</a>',
        '</div>',
      '</div>',
      '<div class="sec"><div class="sec-t">Live MCP Endpoints (No-Auth Loopback)</div><div class="code">Fleet MCP:   /mcp\nObserve MCP: /observe/mcp</div></div>',
      '<div class="sec"><div class="sec-t">Recent Alert Webhooks (HMAC-SHA256)</div><div id="webhooks-list" style="font-size:11px;color:#94a3b8;">Waiting for alert evaluation…</div></div>',
      '<div class="sec"><div class="sec-t">Direct kubectl against Mock K8s</div><div class="code" id="kubectl-cmd">loading…</div></div>',
      '<div class="toast" id="toast"></div>',
    '</div>'
  ].join("");

  shadow.appendChild(style);
  shadow.appendChild(wrap);
  document.body.appendChild(host);

  var panel = shadow.getElementById("panel");
  var toggleBtn = shadow.getElementById("toggle-btn");
  var closeBtn = shadow.getElementById("close-btn");
  var toast = shadow.getElementById("toast");

  function notify(msg) {
    toast.textContent = msg;
    setTimeout(function () { if (toast.textContent === msg) toast.textContent = ""; }, 4000);
  }

  toggleBtn.addEventListener("click", function () {
    panel.classList.toggle("open");
    if (panel.classList.contains("open")) refresh();
  });
  closeBtn.addEventListener("click", function () { panel.classList.remove("open"); });

  shadow.querySelectorAll("[data-sc]").forEach(function (btn) {
    btn.addEventListener("click", function () {
      var sc = btn.getAttribute("data-sc");
      notify("Running scenario: " + sc + "…");
      fetch("/api/local-sim/scenarios/" + encodeURIComponent(sc), { method: "POST" })
        .then(function (r) { return r.json(); })
        .then(function () { notify("Applied scenario: " + sc); refresh(); })
        .catch(function (e) { notify("Error: " + e.message); });
    });
  });

  shadow.getElementById("ro-trigger").addEventListener("click", function () {
    var pair = shadow.getElementById("ro-app").value.split("/");
    var mode = shadow.getElementById("ro-mode").value;
    notify("Triggering " + mode + " rollout on " + pair[1] + "…");
    fetch("/api/local-sim/rollouts/trigger", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ namespace: pair[0], app: pair[1], mode: mode, autoAdvance: mode === "healthy" })
    })
      .then(function (r) { return r.json(); })
      .then(function (d) { notify("Triggered " + d.version + " on " + pair[1]); refresh(); })
      .catch(function (e) { notify("Error: " + e.message); });
  });

  function sendRolloutAction(ns, name, action) {
    fetch("/api/local-sim/rollouts/action", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ namespace: ns, name: name, action: action })
    })
      .then(function () { notify(action + " sent to " + name); refresh(); })
      .catch(function (e) { notify("Error: " + e.message); });
  }

  function refresh() {
    fetch("/api/local-sim/state")
      .then(function (r) { return r.json(); })
      .then(function (data) {
        var degraded = (data.apps || []).some(function (a) { return !a.healthy; });
        shadow.getElementById("status-dot").className = degraded ? "dot warn" : "dot";
        shadow.getElementById("scenario-tag").textContent = data.activeScenario || "ready";
        shadow.getElementById("kubectl-cmd").textContent = data.kubectlExample || "";

        var roBox = shadow.getElementById("rollouts-list");
        roBox.innerHTML = "";
        (data.rollouts || []).forEach(function (ro) {
          var row = document.createElement("div");
          row.className = "row";
          var cls = ro.phase === "Degraded" ? "bad" : (ro.phase === "Healthy" ? "good" : "");
          var weightTxt = ro.strategy === "Canary" ? (" · " + ro.weight + "%") : "";
          row.innerHTML = '<div><div style="font-weight:600">' + ro.app + '</div><span class="badge ' + cls + '">' + ro.phase + weightTxt + '</span></div>';
          var acts = document.createElement("div");
          acts.style.cssText = "display:flex;gap:4px;";
          ["promote", "abort"].forEach(function (a) {
            var b = document.createElement("button");
            b.className = "mini";
            b.textContent = a;
            b.addEventListener("click", function () { sendRolloutAction(ro.namespace, ro.name, a); });
            acts.appendChild(b);
          });
          if (ro.strategy === "BlueGreen") {
            var sb = document.createElement("button");
            sb.className = "mini";
            sb.textContent = "switchback";
            sb.addEventListener("click", function () { sendRolloutAction(ro.namespace, ro.name, "switchback"); });
            acts.appendChild(sb);
          }
          row.appendChild(acts);
          roBox.appendChild(row);
        });

        var whBox = shadow.getElementById("webhooks-list");
        var hooks = (data.webhooks || []).slice(0, 4);
        if (!hooks.length) {
          whBox.textContent = "Alert evaluator ticks every 5s; deliveries appear here.";
        } else {
          whBox.innerHTML = hooks.map(function (h) {
            return '<div class="row"><span>' + (h.ruleName || h.event) + '</span><span class="badge ' + (h.state === "firing" ? "bad" : "good") + '">' + (h.state || h.event) + '</span></div>';
          }).join("");
        }
      })
      .catch(function () {});
  }

  refresh();
  setInterval(refresh, 5000);
})();
`
