"use client"

import { useState, type ReactNode } from "react"
import {
  Cloud,
  Cpu,
  Database,
  Globe,
  KeyRound,
  Layers,
  MessageSquare,
  Plug,
  Radio,
  Server,
  Zap,
} from "lucide-react"
import type { BuiltinTraceIconId, ResolvedTraceIcon } from "./trace-icons"

const CATEGORY_TINT: Record<ResolvedTraceIcon["category"], string> = {
  infra: "#326ce5",
  external: "var(--gamma-accent-text, #a24628)",
  data: "#0f766e",
  auth: "#7c3aed",
  service: "var(--gamma-muted, #52636f)",
}

const BRAND_TINT: Partial<Record<BuiltinTraceIconId, string>> = {
  kubernetes: "#326ce5",
  github: "var(--gamma-ink, #24292f)",
  gitlab: "#e24329",
  stripe: "#635bff",
  aws: "#d97706",
  gcp: "#2563eb",
  azure: "#0284c7",
  cloudflare: "#f38020",
  slack: "#611f69",
  postgres: "#336791",
  redis: "#dc2626",
  kafka: "#0f766e",
  auth: "#7c3aed",
  grpc: "#0891b2",
}

// Static URLs are bundled with the component for both the console and embedded viewers.
const BRAND_MARKS: Partial<Record<BuiltinTraceIconId, string>> = {
  agent37: new URL("./assets/trace-brands/agent37.png", import.meta.url).href,
  boat: new URL("./assets/trace-brands/boat.png", import.meta.url).href,
  kubernetes: new URL("./assets/trace-brands/kubernetes.svg", import.meta.url).href,
  micropod: new URL("./assets/trace-brands/micropod.png", import.meta.url).href,
  paprika: new URL("./assets/trace-brands/paprika.png", import.meta.url).href,
  sail: new URL("./assets/trace-brands/sail.png", import.meta.url).href,
}

function renderBuiltinGlyph(id: BuiltinTraceIconId, size: number): ReactNode {
  switch (id) {
    case "kubernetes":
      // Crisp Kubernetes helm wheel (7-spoke simplified for 16px optical legibility)
      return (
        <svg viewBox="0 0 24 24" width={size} height={size} fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
          <polygon points="12,2.5 20,7 20,17 12,21.5 4,17 4,7" />
          <circle cx="12" cy="12" r="3.1" />
          <line x1="12" y1="2.5" x2="12" y2="8.9" />
          <line x1="12" y1="15.1" x2="12" y2="21.5" />
          <line x1="4" y1="7" x2="9.3" y2="10.4" />
          <line x1="14.7" y1="13.6" x2="20" y2="17" />
          <line x1="20" y1="7" x2="14.7" y2="10.4" />
          <line x1="9.3" y1="13.6" x2="4" y2="17" />
        </svg>
      )
    case "github":
      // Crisp Octocat silhouette mark
      return (
        <svg viewBox="0 0 24 24" width={size} height={size} fill="currentColor" aria-hidden="true">
          <path d="M12 2C6.48 2 2 6.58 2 12.23c0 4.52 2.87 8.35 6.84 9.7.5.1.68-.22.68-.49 0-.24-.01-.88-.01-1.73-2.78.62-3.37-1.37-3.37-1.37-.45-1.18-1.11-1.49-1.11-1.49-.91-.64.07-.63.07-.63 1 .07 1.53 1.05 1.53 1.05.9 1.56 2.35 1.11 2.92.85.09-.66.35-1.11.63-1.37-2.22-.26-4.55-1.14-4.55-5.06 0-1.12.39-2.03 1.03-2.75-.1-.26-.45-1.3.1-2.71 0 0 .84-.27 2.75 1.05a9.35 9.35 0 0 1 5 0c1.91-1.32 2.75-1.05 2.75-1.05.55 1.41.2 2.45.1 2.71.64.72 1.03 1.63 1.03 2.75 0 3.93-2.34 4.8-4.57 5.05.36.32.68.94.68 1.9 0 1.37-.01 2.48-.01 2.82 0 .27.18.59.69.49A10.22 10.22 0 0 0 22 12.23C22 6.58 17.52 2 12 2Z" />
        </svg>
      )
    case "gitlab":
      return (
        <svg viewBox="0 0 24 24" width={size} height={size} fill="currentColor" aria-hidden="true">
          <path d="M22.65 14.39 12 22.13 1.35 14.39a.84.84 0 0 1-.3-.94l1.22-3.78 2.44-7.51a.42.42 0 0 1 .8 0l2.44 7.51h8.1l2.44-7.51a.42.42 0 0 1 .8 0l2.44 7.51 1.22 3.78a.84.84 0 0 1-.3.94Z" />
        </svg>
      )
    case "stripe":
      return (
        <svg viewBox="0 0 24 24" width={size} height={size} fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
          <rect x="3" y="3" width="18" height="18" rx="4" strokeWidth="1.8" />
          <path d="M14.8 9.2c0-1.1-1.1-1.7-2.6-1.7-1.6 0-2.7.7-2.7 1.8 0 2.5 5.6 1.5 5.6 4.7 0 1.5-1.3 2.5-3.2 2.5-1.7 0-3-.7-3.2-1.9" />
        </svg>
      )
    case "cloudflare":
      return <Cloud size={size} strokeWidth={2} aria-hidden="true" />
    case "slack":
      return <MessageSquare size={size} strokeWidth={2} aria-hidden="true" />
    case "aws":
    case "gcp":
    case "azure":
      return <Cloud size={size} strokeWidth={1.9} aria-hidden="true" />
    case "postgres":
    case "database":
      return <Database size={size} strokeWidth={1.9} aria-hidden="true" />
    case "redis":
    case "cache":
      return <Zap size={size} strokeWidth={2} aria-hidden="true" />
    case "kafka":
    case "queue":
      return <Radio size={size} strokeWidth={1.9} aria-hidden="true" />
    case "auth":
      return <KeyRound size={size} strokeWidth={1.9} aria-hidden="true" />
    case "grpc":
      return <Plug size={size} strokeWidth={1.9} aria-hidden="true" />
    case "http":
    case "external":
      return <Globe size={size} strokeWidth={1.9} aria-hidden="true" />
    case "service":
    default:
      return id === "service"
        ? <Server size={size} strokeWidth={1.9} aria-hidden="true" />
        : <Cpu size={size} strokeWidth={1.9} aria-hidden="true" />
  }
}

export function TraceSpanIcon({
  icon,
  size = 14,
  className,
}: {
  icon: ResolvedTraceIcon
  size?: number
  className?: string
}) {
  const [failedUrl, setFailedUrl] = useState<string | null>(null)
  const glyphId = icon.kind === "icon" ? (icon.value as BuiltinTraceIconId) : icon.fallbackIcon
  const brand = icon.kind === "icon" ? BRAND_MARKS[glyphId] : undefined
  const imageUrl = icon.kind === "favicon" ? icon.value : brand
  const imageFailed = Boolean(imageUrl && failedUrl === imageUrl)
  const tint = BRAND_TINT[icon.fallbackIcon] ?? CATEGORY_TINT[icon.category]
  const boxSize = size + 4

  if (icon.kind === "emoji") {
    return (
      <span
        className={className}
        data-trace-icon-kind="emoji"
        data-trace-icon-source={icon.source}
        title={icon.label}
        aria-hidden="true"
        style={{
          display: "inline-flex",
          alignItems: "center",
          justifyContent: "center",
          width: boxSize,
          height: boxSize,
          flexShrink: 0,
          fontSize: Math.max(11, size - 1),
          lineHeight: 1,
        }}
      >
        {icon.value}
      </span>
    )
  }

  if (imageUrl && !imageFailed) {
    return (
      <span
        className={className}
        data-trace-icon-kind={icon.kind}
        data-trace-icon-id={brand ? glyphId : undefined}
        data-trace-icon-source={icon.source}
        title={icon.label}
        aria-hidden="true"
        style={{
          display: "inline-flex",
          alignItems: "center",
          justifyContent: "center",
          width: boxSize,
          height: boxSize,
          flexShrink: 0,
          borderRadius: 4,
          background: "var(--gamma-surface, #ffffff)",
          border: "1px solid color-mix(in srgb, var(--gamma-border, #d6dfdc) 80%, transparent)",
          overflow: "hidden",
        }}
      >
        <img
          src={imageUrl}
          alt=""
          width={size}
          height={size}
          loading="lazy"
          decoding="async"
          referrerPolicy="no-referrer"
          onError={() => setFailedUrl(imageUrl)}
          style={{ width: size, height: size, objectFit: "contain", display: "block" }}
        />
      </span>
    )
  }

  // Built-in vector mark (or clean fallback when a favicon image cannot load)
  const showMonogram = imageFailed && icon.fallbackIcon === "external" && icon.domain

  return (
    <span
      className={className}
      data-trace-icon-kind={imageFailed ? "fallback" : "icon"}
      data-trace-icon-id={glyphId}
      data-trace-icon-source={icon.source}
      title={icon.label}
      aria-hidden="true"
      style={{
        display: "inline-flex",
        alignItems: "center",
        justifyContent: "center",
        width: boxSize,
        height: boxSize,
        flexShrink: 0,
        borderRadius: 4,
        color: tint,
        background: `color-mix(in srgb, ${tint} 11%, var(--gamma-surface, #ffffff))`,
        border: `1px solid color-mix(in srgb, ${tint} 22%, var(--gamma-border, #d6dfdc))`,
        fontSize: 9.5,
        fontWeight: 700,
        lineHeight: 1,
      }}
    >
      {showMonogram ? (
        icon.domain!.replace(/^www\./, "").slice(0, 1).toUpperCase()
      ) : glyphId ? (
        renderBuiltinGlyph(glyphId, Math.max(10, size - 2))
      ) : (
        <Layers size={Math.max(10, size - 2)} strokeWidth={1.9} aria-hidden="true" />
      )}
    </span>
  )
}
