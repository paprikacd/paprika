import type { Span } from "./trace-fetcher"

export type TraceIconMode = "auto" | "icons" | "favicons" | "emoji" | "none"
export type TraceIconKind = "favicon" | "emoji" | "icon"
export type TraceIconTarget = "any" | "service" | "operation" | "host" | "attribute"

export type BuiltinTraceIconId =
  | "agent37"
  | "boat"
  | "micropod"
  | "paprika"
  | "sail"
  | "kubernetes"
  | "github"
  | "gitlab"
  | "stripe"
  | "aws"
  | "gcp"
  | "azure"
  | "cloudflare"
  | "slack"
  | "postgres"
  | "redis"
  | "kafka"
  | "grpc"
  | "auth"
  | "http"
  | "external"
  | "database"
  | "queue"
  | "cache"
  | "service"

export type TraceIconCategory = "infra" | "external" | "data" | "auth" | "service"

export interface TraceIconRule {
  match: string
  target?: TraceIconTarget
  attributeKey?: string
  kind: TraceIconKind
  value: string
  label?: string
}

export interface TraceIconConfig {
  mode?: TraceIconMode
  rules?: readonly TraceIconRule[]
  faviconTemplate?: string
}

export interface TraceIconSubject {
  service?: string
  operation?: string
  attributes?: Span["attributes"]
}

export interface ResolvedTraceIcon {
  readonly kind: TraceIconKind
  readonly value: string
  readonly fallbackIcon: BuiltinTraceIconId
  readonly domain?: string
  readonly label: string
  readonly category: TraceIconCategory
  readonly source: "rule" | "attribute" | "auto"
}

export interface BuiltinTraceIconMeta {
  readonly id: BuiltinTraceIconId
  readonly label: string
  readonly emoji: string
  readonly category: TraceIconCategory
  readonly defaultDomain?: string
}

export const DEFAULT_FAVICON_TEMPLATE = "https://www.google.com/s2/favicons?domain={domain}&sz=32"

export const BUILTIN_TRACE_ICONS: readonly BuiltinTraceIconMeta[] = [
  { id: "agent37", label: "Agent37", emoji: "☁️", category: "external" },
  { id: "boat", label: "Boat", emoji: "⛵", category: "external" },
  { id: "micropod", label: "Micropod", emoji: "📦", category: "infra" },
  { id: "paprika", label: "Paprika", emoji: "🌶️", category: "service" },
  { id: "sail", label: "Sail", emoji: "⛵", category: "external" },
  { id: "kubernetes", label: "Kubernetes", emoji: "☸️", category: "infra", defaultDomain: "kubernetes.io" },
  { id: "github", label: "GitHub", emoji: "🐙", category: "external", defaultDomain: "github.com" },
  { id: "gitlab", label: "GitLab", emoji: "🦊", category: "external", defaultDomain: "gitlab.com" },
  { id: "stripe", label: "Stripe", emoji: "💳", category: "external", defaultDomain: "stripe.com" },
  { id: "aws", label: "AWS", emoji: "☁️", category: "external", defaultDomain: "aws.amazon.com" },
  { id: "gcp", label: "Google Cloud", emoji: "🌩️", category: "external", defaultDomain: "cloud.google.com" },
  { id: "azure", label: "Azure", emoji: "🔷", category: "external", defaultDomain: "azure.microsoft.com" },
  { id: "cloudflare", label: "Cloudflare", emoji: "🟠", category: "external", defaultDomain: "cloudflare.com" },
  { id: "slack", label: "Slack", emoji: "💬", category: "external", defaultDomain: "slack.com" },
  { id: "postgres", label: "PostgreSQL", emoji: "🐘", category: "data", defaultDomain: "postgresql.org" },
  { id: "redis", label: "Redis", emoji: "⚡", category: "data", defaultDomain: "redis.io" },
  { id: "kafka", label: "Kafka", emoji: "📨", category: "data", defaultDomain: "kafka.apache.org" },
  { id: "database", label: "Database", emoji: "🗄️", category: "data" },
  { id: "cache", label: "Cache", emoji: "⚡", category: "data" },
  { id: "queue", label: "Messaging", emoji: "📬", category: "data" },
  { id: "auth", label: "Auth / OIDC", emoji: "🔐", category: "auth" },
  { id: "grpc", label: "gRPC", emoji: "🔌", category: "service" },
  { id: "http", label: "HTTP", emoji: "🌐", category: "service" },
  { id: "external", label: "External API", emoji: "🌍", category: "external" },
  { id: "service", label: "Service", emoji: "⚙️", category: "service" },
]

const ICON_META_BY_ID = new Map<string, BuiltinTraceIconMeta>(
  BUILTIN_TRACE_ICONS.map((item) => [item.id, item]),
)

export const TRACE_ICON_PRESETS: readonly {
  readonly id: string
  readonly label: string
  readonly rule: TraceIconRule
}[] = [
  {
    id: "kubernetes",
    label: "Kubernetes",
    rule: { match: "kube", target: "any", kind: "icon", value: "kubernetes", label: "Kubernetes API" },
  },
  ...(["agent37", "micropod", "paprika", "boat", "sail"] as const).map(id => {
    const { label } = ICON_META_BY_ID.get(id)!
    return { id, label, rule: { match: id, target: "service", kind: "icon", value: id, label } } as const
  }),
  {
    id: "github",
    label: "GitHub favicon",
    rule: { match: "github", target: "any", kind: "favicon", value: "https://github.com/favicon.ico", label: "GitHub" },
  },
  {
    id: "stripe",
    label: "Stripe favicon",
    rule: { match: "stripe", target: "any", kind: "favicon", value: "https://stripe.com/favicon.ico", label: "Stripe" },
  },
  {
    id: "cloudflare",
    label: "Cloudflare",
    rule: { match: "cloudflare", target: "any", kind: "favicon", value: "cloudflare.com", label: "Cloudflare" },
  },
  {
    id: "slack",
    label: "Slack",
    rule: { match: "slack", target: "any", kind: "favicon", value: "slack.com", label: "Slack" },
  },
  {
    id: "postgres",
    label: "PostgreSQL",
    rule: { match: "postgres", target: "any", kind: "icon", value: "postgres", label: "PostgreSQL" },
  },
  {
    id: "redis",
    label: "Redis",
    rule: { match: "redis", target: "any", kind: "icon", value: "redis", label: "Redis Cache" },
  },
  {
    id: "emoji-alert",
    label: "Payments emoji",
    rule: { match: "payments", target: "service", kind: "emoji", value: "💳", label: "Payments" },
  },
]

const SAFE_DATA_IMAGE = /^data:image\/(png|jpeg|jpg|gif|webp|svg\+xml|x-icon|vnd\.microsoft\.icon)(;[a-z0-9=+.-]+)*,/i
const SAFE_DOMAIN = /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+$/i
const URL_HOST_IN_TEXT = /\bhttps?:\/\/([a-z0-9.-]+\.[a-z]{2,})(?::\d+)?(?:\/|\b)/i
const BARE_HOST_IN_TEXT = /\b(?:api|hooks|auth|graph|edge|cdn|registry|storage|iam|sts|s3|console)?\.?([a-z0-9-]+\.(?:com|io|dev|org|net|cloud|app|ai|co))\b/i

export function isBuiltinTraceIcon(value: string): value is BuiltinTraceIconId {
  return ICON_META_BY_ID.has(value.trim().toLowerCase())
}

/** Strict URL validator for favicon images: allows https/http, root-relative paths, and image data URIs only. */
export function isSafeIconUrl(raw: string): boolean {
  const value = raw.trim()
  if (!value || value.length > 32_768) return false
  if (SAFE_DATA_IMAGE.test(value)) return true
  if (value.startsWith("/") && !value.startsWith("//")) return true
  try {
    const parsed = new URL(value)
    return parsed.protocol === "https:" || parsed.protocol === "http:"
  } catch {
    return false
  }
}

/** Extract and validate a domain name from either a bare host ("api.github.com") or URL ("https://api.github.com/v1"). */
export function normalizeDomain(raw: string): string | undefined {
  const trimmed = raw.trim().toLowerCase()
  if (!trimmed) return undefined
  if (/^https?:\/\//i.test(trimmed)) {
    try {
      const host = new URL(trimmed).hostname.toLowerCase()
      return SAFE_DOMAIN.test(host) ? host : undefined
    } catch {
      return undefined
    }
  }
  const withoutPort = trimmed.replace(/:\d+$/, "").replace(/\/.*$/, "")
  return SAFE_DOMAIN.test(withoutPort) ? withoutPort : undefined
}

/** Resolve either a direct favicon URL or a bare domain via the configured template. */
export function resolveFaviconUrl(
  rawValue: string,
  template?: string,
): { url: string; domain?: string } | undefined {
  const value = rawValue.trim()
  if (!value) return undefined
  if (isSafeIconUrl(value)) {
    return { url: value, domain: normalizeDomain(value) }
  }
  const domain = normalizeDomain(value)
  if (!domain) return undefined
  const activeTemplate = (template ?? "").trim() || DEFAULT_FAVICON_TEMPLATE
  const candidate = activeTemplate.includes("{domain}")
    ? activeTemplate.replaceAll("{domain}", encodeURIComponent(domain))
    : `${activeTemplate.replace(/\/$/, "")}/${encodeURIComponent(domain)}`
  if (!isSafeIconUrl(candidate)) return undefined
  return { url: candidate, domain }
}

/** Case-insensitive substring or wildcard (`*`) matching. */
export function matchesTracePattern(haystack: string, pattern: string): boolean {
  const needle = pattern.trim().toLowerCase()
  if (!needle) return false
  const target = haystack.toLowerCase()
  if (!needle.includes("*")) return target.includes(needle)
  const escaped = needle
    .split("*")
    .map((part) => part.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"))
    .join(".*")
  return new RegExp(`^${escaped}$`, "i").test(target)
}

const HOST_ATTRIBUTE_KEYS = new Set([
  "http.host",
  "server.address",
  "net.peer.name",
  "peer.hostname",
  "url.full",
  "http.url",
  "http.target",
])

/** Extract an external or peer host from span attributes or operation text. */
export function extractSpanHost(subject: TraceIconSubject): string | undefined {
  for (const attr of subject.attributes ?? []) {
    if (!HOST_ATTRIBUTE_KEYS.has(attr.key.toLowerCase())) continue
    const host = normalizeDomain(attr.value)
    if (host) return host
    const matched = URL_HOST_IN_TEXT.exec(attr.value)
    if (matched?.[1] && SAFE_DOMAIN.test(matched[1])) return matched[1].toLowerCase()
  }
  const op = subject.operation ?? ""
  const urlMatch = URL_HOST_IN_TEXT.exec(op)
  if (urlMatch?.[1] && SAFE_DOMAIN.test(urlMatch[1])) return urlMatch[1].toLowerCase()
  const bareMatch = BARE_HOST_IN_TEXT.exec(op)
  if (bareMatch?.[0] && SAFE_DOMAIN.test(bareMatch[0])) return bareMatch[0].toLowerCase()
  return undefined
}

function ruleMatchesSubject(rule: TraceIconRule, subject: TraceIconSubject, host?: string): boolean {
  const target = rule.target ?? "any"
  const service = subject.service ?? ""
  const operation = subject.operation ?? ""
  const attributes = subject.attributes ?? []

  if (target === "service") return matchesTracePattern(service, rule.match)
  if (target === "operation") return matchesTracePattern(operation, rule.match)
  if (target === "host") return host ? matchesTracePattern(host, rule.match) : false
  if (target === "attribute") {
    const keyFilter = rule.attributeKey?.trim().toLowerCase()
    return attributes.some((attr) => {
      if (keyFilter && attr.key.toLowerCase() !== keyFilter) return false
      return matchesTracePattern(attr.value, rule.match) || (!keyFilter && matchesTracePattern(attr.key, rule.match))
    })
  }
  if (matchesTracePattern(service, rule.match)) return true
  if (matchesTracePattern(operation, rule.match)) return true
  if (host && matchesTracePattern(host, rule.match)) return true
  return attributes.some(
    (attr) => matchesTracePattern(attr.key, rule.match) || matchesTracePattern(attr.value, rule.match),
  )
}

interface ProviderDetector {
  readonly id: BuiltinTraceIconId
  readonly test: (ctx: { service: string; operation: string; host: string; attrs: Map<string, string>; attrKeys: string[] }) => boolean
}

const DETECTORS: readonly ProviderDetector[] = [
  {
    id: "kubernetes",
    test: ({ service, operation, host, attrs, attrKeys }) =>
      attrs.get("rpc.system") === "kubernetes" ||
      /kube|k8s|apiserver|kubelet|etcd/.test(`${service} ${operation} ${host}`) ||
      attrKeys.some((k) => k.startsWith("k8s.") && /apiserver|controller|kubelet|kube|deploy|reconcil|pod|watch|apply|patch/i.test(`${service} ${operation}`)),
  },
  {
    id: "github",
    test: ({ service, operation, host, attrs }) =>
      /github/.test(`${service} ${operation} ${host} ${attrs.get("peer.service") ?? ""}`),
  },
  {
    id: "gitlab",
    test: ({ service, operation, host, attrs }) =>
      /gitlab/.test(`${service} ${operation} ${host} ${attrs.get("peer.service") ?? ""}`),
  },
  {
    id: "stripe",
    test: ({ service, operation, host, attrs }) =>
      /stripe/.test(`${service} ${operation} ${host} ${attrs.get("peer.service") ?? ""}`),
  },
  {
    id: "cloudflare",
    test: ({ service, operation, host, attrs }) =>
      /cloudflare|workers\.dev/.test(`${service} ${operation} ${host} ${attrs.get("peer.service") ?? ""}`),
  },
  {
    id: "slack",
    test: ({ service, operation, host, attrs }) =>
      /slack/.test(`${service} ${operation} ${host} ${attrs.get("peer.service") ?? ""}`),
  },
  {
    id: "aws",
    test: ({ service, operation, host, attrs }) =>
      attrs.get("cloud.provider") === "aws" ||
      /amazonaws\.com|\baws\b|dynamodb|\bs3\b|\bsqs\b|\bsns\b|lambda/.test(`${service} ${operation} ${host}`),
  },
  {
    id: "gcp",
    test: ({ service, operation, host, attrs }) =>
      attrs.get("cloud.provider") === "gcp" ||
      /googleapis\.com|\bgcp\b|google-cloud|bigquery|cloudrun/.test(`${service} ${operation} ${host}`),
  },
  {
    id: "azure",
    test: ({ service, operation, host, attrs }) =>
      attrs.get("cloud.provider") === "azure" ||
      /azure\.com|microsoftonline|\bazure\b/.test(`${service} ${operation} ${host}`),
  },
  {
    id: "postgres",
    test: ({ service, operation, attrs }) =>
      /postgres|postgresql/.test(`${attrs.get("db.system") ?? ""} ${service} ${operation}`),
  },
  {
    id: "redis",
    test: ({ service, operation, attrs }) =>
      /redis|memcached/.test(`${attrs.get("db.system") ?? ""} ${service} ${operation}`),
  },
  {
    id: "kafka",
    test: ({ service, operation, attrs }) =>
      /kafka|event-bus|eventbus/.test(`${attrs.get("messaging.system") ?? ""} ${service} ${operation}`),
  },
  {
    id: "database",
    test: ({ service, operation, attrs }) =>
      Boolean(attrs.get("db.system")) || /\b(mysql|sqlite|mongo|clickhouse|sql|select |insert |update )\b/.test(`${service} ${operation}`),
  },
  {
    id: "queue",
    test: ({ service, operation, attrs }) =>
      Boolean(attrs.get("messaging.system")) || /\b(rabbitmq|nats|pubsub|queue|broker)\b/.test(`${service} ${operation}`),
  },
  {
    id: "cache",
    test: ({ service, operation, attrs }) =>
      Boolean(attrs.get("cache.hit")) || /\bcache\b/.test(`${service} ${operation}`),
  },
  {
    id: "auth",
    test: ({ service, operation, attrs }) =>
      Boolean(attrs.get("auth.strategy")) || /\b(auth|oidc|oauth|jwt|jwks|session|keycloak|okta)\b/.test(`${service} ${operation}`),
  },
  {
    id: "grpc",
    test: ({ service, operation, attrs }) =>
      attrs.get("rpc.system") === "grpc" || /\bgrpc\b/.test(`${service} ${operation}`),
  },
]

const COMPUTE_BRANDS = [
  ["agent37", "agent37.com"],
  ["micropod", undefined],
  ["boat", "boat.dev"],
  ["sail", "sailresearch.com"],
] as const

function hasServiceToken(service: string, token: string): boolean {
  return service.split(/[\s./_-]+/).includes(token)
}

function detectBuiltinProvider(subject: TraceIconSubject, host?: string): BuiltinTraceIconId | undefined {
  const attrs = new Map<string, string>()
  const attrKeys: string[] = []
  for (const attr of subject.attributes ?? []) {
    const k = attr.key.toLowerCase()
    attrs.set(k, attr.value.toLowerCase())
    attrKeys.push(k)
  }
  const ctx = {
    service: (subject.service ?? "").toLowerCase(),
    operation: (subject.operation ?? "").toLowerCase(),
    host: (host ?? "").toLowerCase(),
    attrs,
    attrKeys,
  }
  // Prefer recorded technology identities over heuristics on generic Kubernetes or HTTP verbs.
  for (const [id, endpoint] of COMPUTE_BRANDS) {
    if (hasServiceToken(ctx.service, id) || (endpoint && (ctx.host === endpoint || ctx.host.endsWith(`.${endpoint}`)))) return id
  }
  const provider = ctx.attrs.get("provider")
  if (ctx.operation.startsWith("provider.")) {
    if (provider === "micropod-local") return "micropod"
    if (provider === "agent37" || provider === "boat" || provider === "sail") return provider
  }
  if (ctx.operation.startsWith("kubernetes.") || /^(?:kubernetes|kube-apiserver|kube-scheduler|kubelet|etcd)\b/.test(ctx.service)) return "kubernetes"
  if (hasServiceToken(ctx.service, "paprika")) return "paprika"
  for (const detector of DETECTORS) {
    if (detector.test(ctx)) return detector.id
  }
  if (host) return "external"
  if (attrs.has("http.method") || /\b(http|get |post |put |patch |delete )\b/.test(ctx.operation)) return "http"
  return undefined
}

function guessFallbackIconFromValue(value: string, detected?: BuiltinTraceIconId): BuiltinTraceIconId {
  const lower = value.toLowerCase()
  for (const meta of BUILTIN_TRACE_ICONS) {
    if (lower.includes(meta.id) || (meta.defaultDomain && lower.includes(meta.defaultDomain))) {
      return meta.id
    }
  }
  return detected ?? "external"
}

function resolveFromRule(
  rule: TraceIconRule,
  detected: BuiltinTraceIconId | undefined,
  host: string | undefined,
  faviconTemplate?: string,
): ResolvedTraceIcon | undefined {
  const fallbackIcon = guessFallbackIconFromValue(rule.value, detected)
  const fallbackMeta = ICON_META_BY_ID.get(fallbackIcon) ?? ICON_META_BY_ID.get("service")!

  if (rule.kind === "icon") {
    const iconId = isBuiltinTraceIcon(rule.value) ? (rule.value.trim().toLowerCase() as BuiltinTraceIconId) : fallbackIcon
    const meta = ICON_META_BY_ID.get(iconId) ?? fallbackMeta
    return {
      kind: "icon",
      value: meta.id,
      fallbackIcon: meta.id,
      domain: host ?? meta.defaultDomain,
      label: rule.label || meta.label,
      category: meta.category,
      source: "rule",
    }
  }
  if (rule.kind === "emoji") {
    const glyph = rule.value.trim()
    if (!glyph) return undefined
    return {
      kind: "emoji",
      value: glyph,
      fallbackIcon,
      domain: host,
      label: rule.label || fallbackMeta.label,
      category: fallbackMeta.category,
      source: "rule",
    }
  }
  // kind === "favicon"
  const resolved = resolveFaviconUrl(rule.value, faviconTemplate)
  if (!resolved) {
    return {
      kind: "icon",
      value: fallbackIcon,
      fallbackIcon,
      domain: host,
      label: rule.label || fallbackMeta.label,
      category: fallbackMeta.category,
      source: "rule",
    }
  }
  return {
    kind: "favicon",
    value: resolved.url,
    fallbackIcon,
    domain: resolved.domain ?? host,
    label: rule.label || resolved.domain || fallbackMeta.label,
    category: fallbackMeta.category,
    source: "rule",
  }
}

function resolveFromSpanAttributes(
  subject: TraceIconSubject,
  detected: BuiltinTraceIconId | undefined,
  host: string | undefined,
  faviconTemplate?: string,
): ResolvedTraceIcon | undefined {
  const attrs = subject.attributes
  if (!attrs?.length) return undefined
  const byKey = new Map(attrs.map((a) => [a.key.toLowerCase(), a.value.trim()]))
  const faviconVal = byKey.get("paprika.favicon") || byKey.get("span.favicon")
  if (faviconVal) {
    const resolved = resolveFaviconUrl(faviconVal, faviconTemplate)
    if (resolved) {
      const fallbackIcon = guessFallbackIconFromValue(faviconVal, detected)
      const meta = ICON_META_BY_ID.get(fallbackIcon)!
      return {
        kind: "favicon",
        value: resolved.url,
        fallbackIcon,
        domain: resolved.domain ?? host,
        label: resolved.domain || meta.label,
        category: meta.category,
        source: "attribute",
      }
    }
  }
  const emojiVal = byKey.get("paprika.emoji") || byKey.get("span.emoji")
  if (emojiVal) {
    const fallbackIcon = detected ?? "service"
    const meta = ICON_META_BY_ID.get(fallbackIcon)!
    return {
      kind: "emoji",
      value: emojiVal,
      fallbackIcon,
      domain: host,
      label: meta.label,
      category: meta.category,
      source: "attribute",
    }
  }
  const iconVal = byKey.get("paprika.icon") || byKey.get("span.icon")
  if (iconVal) {
    if (isBuiltinTraceIcon(iconVal)) {
      const meta = ICON_META_BY_ID.get(iconVal.toLowerCase())!
      return {
        kind: "icon",
        value: meta.id,
        fallbackIcon: meta.id,
        domain: host ?? meta.defaultDomain,
        label: meta.label,
        category: meta.category,
        source: "attribute",
      }
    }
    if (isSafeIconUrl(iconVal)) {
      const fallbackIcon = guessFallbackIconFromValue(iconVal, detected)
      const meta = ICON_META_BY_ID.get(fallbackIcon)!
      return {
        kind: "favicon",
        value: iconVal,
        fallbackIcon,
        domain: normalizeDomain(iconVal) ?? host,
        label: meta.label,
        category: meta.category,
        source: "attribute",
      }
    }
    // Treat short non-ASCII string as emoji (e.g. "☸️" or "🐙")
    if (/[^\x00-\x7F]/.test(iconVal) && iconVal.length <= 12) {
      const fallbackIcon = detected ?? "service"
      const meta = ICON_META_BY_ID.get(fallbackIcon)!
      return {
        kind: "emoji",
        value: iconVal,
        fallbackIcon,
        domain: host,
        label: meta.label,
        category: meta.category,
        source: "attribute",
      }
    }
  }
  return undefined
}

/**
 * Resolve the visual icon, favicon, or emoji for a trace summary or span.
 * Precedence: explicit config rules -> span attributes -> automatic provider detection.
 */
export function resolveTraceIcon(
  subject: TraceIconSubject,
  config?: TraceIconConfig,
): ResolvedTraceIcon | undefined {
  const mode: TraceIconMode = config?.mode ?? "auto"
  if (mode === "none") return undefined

  const host = extractSpanHost(subject)
  const detected = detectBuiltinProvider(subject, host)

  // 1. Explicit rules always win (first match)
  for (const rule of config?.rules ?? []) {
    if (!rule.match?.trim() || !rule.value?.trim()) continue
    if (ruleMatchesSubject(rule, subject, host)) {
      const resolved = resolveFromRule(rule, detected, host, config?.faviconTemplate)
      if (resolved) return resolved
    }
  }

  // 2. Span attributes (paprika.favicon / paprika.icon / paprika.emoji)
  const fromAttr = resolveFromSpanAttributes(subject, detected, host, config?.faviconTemplate)
  if (fromAttr) return fromAttr

  // 3. Automatic provider/system detection
  if (!detected) return undefined
  const meta = ICON_META_BY_ID.get(detected)!
  const effectiveDomain = host ?? meta.defaultDomain

  if (mode === "emoji") {
    return {
      kind: "emoji",
      value: meta.emoji,
      fallbackIcon: meta.id,
      domain: effectiveDomain,
      label: meta.label,
      category: meta.category,
      source: "auto",
    }
  }

  if (mode === "favicons" && effectiveDomain) {
    const resolved = resolveFaviconUrl(effectiveDomain, config?.faviconTemplate)
    if (resolved) {
      return {
        kind: "favicon",
        value: resolved.url,
        fallbackIcon: meta.id,
        domain: resolved.domain ?? effectiveDomain,
        label: host && meta.id === "external" ? host : meta.label,
        category: meta.category,
        source: "auto",
      }
    }
  }

  // In "auto" mode, unknown external hosts fetch their favicon (falling back to external globe on error);
  // known providers render their crisp built-in vector mark immediately without network latency.
  if (mode === "auto" && meta.id === "external" && host) {
    const resolved = resolveFaviconUrl(host, config?.faviconTemplate)
    if (resolved) {
      return {
        kind: "favicon",
        value: resolved.url,
        fallbackIcon: "external",
        domain: host,
        label: host,
        category: "external",
        source: "auto",
      }
    }
  }

  return {
    kind: "icon",
    value: meta.id,
    fallbackIcon: meta.id,
    domain: effectiveDomain,
    label: host && meta.id === "external" ? host : meta.label,
    category: meta.category,
    source: "auto",
  }
}

/** Resolve a standalone preview for a config rule in the rule editor UI. */
export function previewTraceIconRule(
  rule: Partial<TraceIconRule>,
  faviconTemplate?: string,
): ResolvedTraceIcon | undefined {
  if (!rule.kind || !rule.value?.trim()) return undefined
  return resolveFromRule(
    {
      match: rule.match?.trim() || "*",
      target: rule.target,
      attributeKey: rule.attributeKey,
      kind: rule.kind,
      value: rule.value.trim(),
      label: rule.label,
    },
    undefined,
    undefined,
    faviconTemplate,
  )
}
