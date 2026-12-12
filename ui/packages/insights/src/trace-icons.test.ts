import { test } from "vitest"
import assert from "node:assert/strict"
import {
  extractSpanHost,
  isSafeIconUrl,
  matchesTracePattern,
  normalizeDomain,
  previewTraceIconRule,
  resolveFaviconUrl,
  resolveTraceIcon,
} from "./trace-icons"

test("isSafeIconUrl allows https, http, relative paths, and image data URIs while blocking dangerous schemes", () => {
  assert.equal(isSafeIconUrl("https://github.com/favicon.ico"), true)
  assert.equal(isSafeIconUrl("http://internal.corp/icon.png"), true)
  assert.equal(isSafeIconUrl("/assets/k8s.svg"), true)
  assert.equal(isSafeIconUrl("data:image/svg+xml;utf8,<svg></svg>"), true)
  assert.equal(isSafeIconUrl("data:image/png;base64,iVBORw0KGgo="), true)

  assert.equal(isSafeIconUrl("javascript:alert(1)"), false)
  assert.equal(isSafeIconUrl("data:text/html,<script>alert(1)</script>"), false)
  assert.equal(isSafeIconUrl("//evil.example/icon.png"), false)
  assert.equal(isSafeIconUrl("vbscript:msgbox(1)"), false)
  assert.equal(isSafeIconUrl(""), false)
})

test("normalizeDomain and resolveFaviconUrl convert bare domains cleanly with custom or default templates", () => {
  assert.equal(normalizeDomain("api.github.com"), "api.github.com")
  assert.equal(normalizeDomain("https://api.stripe.com/v1/charges"), "api.stripe.com")
  assert.equal(normalizeDomain("not a domain"), undefined)

  const defaultRes = resolveFaviconUrl("github.com")
  assert.equal(defaultRes?.domain, "github.com")
  assert.match(defaultRes?.url ?? "", /domain=github\.com/)

  const customRes = resolveFaviconUrl("stripe.com", "https://favicons.internal/{domain}.png")
  assert.equal(customRes?.url, "https://favicons.internal/stripe.com.png")

  const directRes = resolveFaviconUrl("https://cdn.example.com/github.svg")
  assert.equal(directRes?.url, "https://cdn.example.com/github.svg")
})

test("matchesTracePattern supports case-insensitive substrings and wildcards", () => {
  assert.equal(matchesTracePattern("kube-apiserver", "kube"), true)
  assert.equal(matchesTracePattern("kube-apiserver", "kube-*"), true)
  assert.equal(matchesTracePattern("api.github.com", "*.github.com"), true)
  assert.equal(matchesTracePattern("payments-api", "github*"), false)
})

test("extractSpanHost pulls hosts from OTel attributes and operation URLs", () => {
  assert.equal(
    extractSpanHost({
      service: "github-sync",
      attributes: [{ key: "http.host", value: "api.github.com" }],
    }),
    "api.github.com",
  )
  assert.equal(
    extractSpanHost({
      service: "webhooks",
      operation: "POST https://hooks.slack.com/services/T00/B00",
    }),
    "hooks.slack.com",
  )
})

test("resolveTraceIcon distinguishes Kubernetes calls, external providers like GitHub, and databases automatically", () => {
  const k8s = resolveTraceIcon({
    service: "kube-apiserver",
    operation: "PATCH apps/v1/deployments/checkout",
    attributes: [{ key: "rpc.system", value: "kubernetes" }],
  })
  assert.equal(k8s?.kind, "icon")
  assert.equal(k8s?.value, "kubernetes")
  assert.equal(k8s?.category, "infra")

  const gh = resolveTraceIcon({
    service: "github-api",
    operation: "GET api.github.com/repos/paprikacd/paprika",
    attributes: [{ key: "http.host", value: "api.github.com" }],
  })
  assert.equal(gh?.kind, "icon")
  assert.equal(gh?.value, "github")
  assert.equal(gh?.category, "external")

  const ghFaviconMode = resolveTraceIcon(
    {
      service: "github-api",
      attributes: [{ key: "http.host", value: "api.github.com" }],
    },
    { mode: "favicons" },
  )
  assert.equal(ghFaviconMode?.kind, "favicon")
  assert.equal(ghFaviconMode?.fallbackIcon, "github")
  assert.match(ghFaviconMode?.value ?? "", /api\.github\.com/)

  const ghEmojiMode = resolveTraceIcon({ service: "github-api" }, { mode: "emoji" })
  assert.equal(ghEmojiMode?.kind, "emoji")
  assert.equal(ghEmojiMode?.value, "🐙")

  const unknownExternal = resolveTraceIcon({
    service: "partner-webhook",
    attributes: [{ key: "http.host", value: "api.acme-corp.io" }],
  })
  assert.equal(unknownExternal?.kind, "favicon")
  assert.equal(unknownExternal?.fallbackIcon, "external")
  assert.equal(unknownExternal?.domain, "api.acme-corp.io")

  const disabled = resolveTraceIcon({ service: "kube-apiserver" }, { mode: "none" })
  assert.equal(disabled, undefined)
})

test("explicit config rules override automatic detection and support target/attribute scoping", () => {
  const resolved = resolveTraceIcon(
    {
      service: "git-mirror",
      operation: "FetchRepository",
      attributes: [{ key: "http.host", value: "api.github.com" }],
    },
    {
      mode: "auto",
      rules: [
        {
          match: "*.github.com",
          target: "host",
          kind: "favicon",
          value: "https://github.com/favicon.ico",
          label: "GitHub Enterprise",
        },
      ],
    },
  )
  assert.equal(resolved?.kind, "favicon")
  assert.equal(resolved?.value, "https://github.com/favicon.ico")
  assert.equal(resolved?.label, "GitHub Enterprise")
  assert.equal(resolved?.source, "rule")

  const emojiRule = resolveTraceIcon(
    {
      service: "custom-worker",
      attributes: [{ key: "vendor.name", value: "linear" }],
    },
    {
      rules: [
        {
          match: "linear",
          target: "attribute",
          attributeKey: "vendor.name",
          kind: "emoji",
          value: "📐",
          label: "Linear",
        },
      ],
    },
  )
  assert.equal(emojiRule?.kind, "emoji")
  assert.equal(emojiRule?.value, "📐")
  assert.equal(emojiRule?.source, "rule")
})

test("span attributes paprika.favicon / paprika.icon / paprika.emoji are honored and validated", () => {
  const fromFavicon = resolveTraceIcon({
    service: "custom-sync",
    attributes: [{ key: "paprika.favicon", value: "https://linear.app/favicon.ico" }],
  })
  assert.equal(fromFavicon?.kind, "favicon")
  assert.equal(fromFavicon?.source, "attribute")

  const unsafeAttr = resolveTraceIcon({
    service: "custom-sync",
    attributes: [{ key: "paprika.favicon", value: "javascript:alert(1)" }],
  })
  assert.equal(unsafeAttr, undefined)

  const preview = previewTraceIconRule({ kind: "favicon", value: "github.com", label: "GitHub" })
  assert.equal(preview?.kind, "favicon")
  assert.equal(preview?.fallbackIcon, "github")
})

test("compute logos distinguish the worker, provider transport, Kubernetes and guest runtime", () => {
  const agent37 = [{ key: "provider", value: "agent37" }]
  assert.equal(resolveTraceIcon({ service: "paprika-node", operation: "node.dispatch", attributes: agent37 })?.value, "paprika")
  assert.equal(resolveTraceIcon({ service: "paprika-node", operation: "provider.exec.http", attributes: agent37 })?.value, "agent37")
  assert.equal(resolveTraceIcon({ service: "paprika-node", operation: "provider.exec.http" })?.value, "paprika")
  assert.equal(resolveTraceIcon({ service: "paprika-node", operation: "kubernetes.pod.create" })?.value, "kubernetes")
  assert.equal(resolveTraceIcon({ service: "micropod-guest", operation: "cri.CreateContainer" })?.value, "micropod")
  assert.equal(resolveTraceIcon({ service: "sailfish-api" })?.value, undefined)
})
