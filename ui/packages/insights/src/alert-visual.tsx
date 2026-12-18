"use client"

import { useState } from "react"
import {
  Activity,
  Bell,
  Cpu,
  Database,
  Flame,
  Gauge,
  Globe,
  Layers,
  Lock,
  Server,
  ShieldAlert,
  Zap,
} from "lucide-react"
import type { AlertIconName, AlertSeverity, AlertState, AlertVisualConfig } from "./alerting"

export const ALERT_EMOJI_PRESETS = [
  "🔥",
  "🚨",
  "💳",
  "🔐",
  "📦",
  "⚡",
  "🐘",
  "🛡️",
  "📉",
  "🌐",
  "🧠",
  "⚙️",
] as const

export const ALERT_ICON_LABELS: Record<AlertIconName, string> = {
  flame: "Flame",
  "shield-alert": "Shield alert",
  database: "Database",
  cpu: "CPU / GPU",
  activity: "Activity",
  server: "Server",
  zap: "Zap / Speed",
  globe: "Global / Edge",
  lock: "Security / Lock",
  layers: "Layers / Stack",
  bell: "Bell",
  gauge: "Gauge / SLO",
}

function renderNamedIcon(icon: AlertIconName | undefined, size: number) {
  switch (icon) {
    case "flame":
      return <Flame size={size} strokeWidth={1.8} aria-hidden="true" />
    case "shield-alert":
      return <ShieldAlert size={size} strokeWidth={1.8} aria-hidden="true" />
    case "database":
      return <Database size={size} strokeWidth={1.8} aria-hidden="true" />
    case "cpu":
      return <Cpu size={size} strokeWidth={1.8} aria-hidden="true" />
    case "activity":
      return <Activity size={size} strokeWidth={1.8} aria-hidden="true" />
    case "server":
      return <Server size={size} strokeWidth={1.8} aria-hidden="true" />
    case "zap":
      return <Zap size={size} strokeWidth={1.8} aria-hidden="true" />
    case "globe":
      return <Globe size={size} strokeWidth={1.8} aria-hidden="true" />
    case "lock":
      return <Lock size={size} strokeWidth={1.8} aria-hidden="true" />
    case "layers":
      return <Layers size={size} strokeWidth={1.8} aria-hidden="true" />
    case "gauge":
      return <Gauge size={size} strokeWidth={1.8} aria-hidden="true" />
    case "bell":
    default:
      return <Bell size={size} strokeWidth={1.8} aria-hidden="true" />
  }
}

export interface AlertVisualBadgeProps {
  visual?: AlertVisualConfig
  severity?: AlertSeverity
  state?: AlertState
  size?: "sm" | "md" | "lg"
  className?: string
}

export function AlertVisualBadge({
  visual,
  severity = "warning",
  state = "normal",
  size = "md",
  className,
}: AlertVisualBadgeProps) {
  const [failedImageUrl, setFailedImageUrl] = useState<string | null>(null)
  const imageError = Boolean(visual?.imageUrl && failedImageUrl === visual.imageUrl)

  const dims = size === "lg" ? 38 : size === "sm" ? 22 : 30
  const iconPx = size === "lg" ? 18 : size === "sm" ? 12 : 15
  const emojiPx = size === "lg" ? 20 : size === "sm" ? 13 : 16

  const toneColor =
    state === "firing"
      ? "var(--gamma-status-critical, #b91c1c)"
      : state === "pending"
        ? "var(--gamma-status-warning, #b45309)"
        : state === "silenced"
          ? "var(--gamma-muted, #64748b)"
          : severity === "critical"
            ? "var(--gamma-status-critical, #b91c1c)"
            : "var(--gamma-accent, #2c455d)"

  const borderColor =
    state === "firing"
      ? "color-mix(in srgb, var(--gamma-status-critical, #b91c1c) 38%, var(--gamma-border, #d8dfe4))"
      : state === "pending"
        ? "color-mix(in srgb, var(--gamma-status-warning, #b45309) 38%, var(--gamma-border, #d8dfe4))"
        : "var(--gamma-border, #d8dfe4)"

  const showImage = Boolean(visual?.imageUrl && !imageError)

  return (
    <span
      className={className}
      aria-hidden="true"
      style={{
        width: dims,
        height: dims,
        minWidth: dims,
        borderRadius: size === "sm" ? 4 : 6,
        border: `1px solid ${borderColor}`,
        background: "var(--gamma-bg, #f7f9fa)",
        color: toneColor,
        display: "inline-flex",
        alignItems: "center",
        justifyContent: "center",
        overflow: "hidden",
        flexShrink: 0,
        lineHeight: 1,
      }}
    >
      {showImage ? (
        <img
          src={visual!.imageUrl}
          alt=""
          referrerPolicy="no-referrer"
          onError={() => setFailedImageUrl(visual?.imageUrl ?? null)}
          style={{
            width: "100%",
            height: "100%",
            objectFit: "cover",
            display: "block",
          }}
        />
      ) : visual?.emoji ? (
        <span style={{ fontSize: emojiPx, lineHeight: 1 }}>{visual.emoji}</span>
      ) : (
        renderNamedIcon(visual?.icon, iconPx)
      )}
    </span>
  )
}
