"use client"

import Link from "next/link"

export interface IntelligenceHeaderProps {
  title: string
  activeTab: "incidents" | "atlas" | "recovery" | "agents" | "memory" | "missions" | "resilience" | "ai-traces"
}

const PIPELINE_TABS = [
  { href: "/dashboard/pipelines/", label: "Pipelines" },
  { href: "/dashboard/pipelines/studio/", label: "Studio" },
  { href: "/dashboard/pipelines/actions/", label: "Actions" },
  { href: "/dashboard/pipelines/runs/", label: "Runs" },
  { href: "/dashboard/pipelines/effects/", label: "Effects" },
  { href: "/dashboard/pipelines/agents/", label: "Agents" },
  { href: "/dashboard/pipelines/intelligence/", label: "Intelligence", current: true },
] as const

const INTELLIGENCE_TABS: Array<{ id: IntelligenceHeaderProps["activeTab"]; href: string; label: string }> = [
  { id: "incidents", href: "/dashboard/pipelines/intelligence/", label: "Incidents" },
  { id: "atlas", href: "/dashboard/pipelines/intelligence/atlas/", label: "Atlas" },
  { id: "recovery", href: "/dashboard/pipelines/intelligence/recovery/", label: "Recovery" },
  { id: "agents", href: "/dashboard/pipelines/intelligence/agents/", label: "Agent Ops" },
  { id: "memory", href: "/dashboard/pipelines/intelligence/memory/", label: "Memory" },
  { id: "missions", href: "/dashboard/pipelines/intelligence/missions/", label: "Missions" },
  { id: "resilience", href: "/dashboard/pipelines/intelligence/resilience/", label: "Resilience" },
  { id: "ai-traces", href: "/dashboard/pipelines/intelligence/ai-traces/", label: "AI Traces" },
]

export function IntelligenceWorkspaceHeader({ title, activeTab }: IntelligenceHeaderProps) {
  return (
    <div className="border-b border-rule bg-card px-[22px] pt-4">
      <p className="font-mono text-kicker tracking-[0.14em] text-steel-600 uppercase">
        Delivery · AI Operations &amp; Intelligence
      </p>
      <h1 className="mt-1 font-cond text-title leading-none font-semibold tracking-[0.01em]">
        {title}
      </h1>
      <nav aria-label="Pipeline workspace views" className="mt-3 flex flex-wrap gap-1">
        {PIPELINE_TABS.map((tab) => {
          const isCurrent = "current" in tab && tab.current
          return (
            <Link
              key={tab.href}
              href={tab.href}
              aria-current={isCurrent ? "page" : undefined}
              className={
                isCurrent
                  ? "border-b-2 border-primary px-3 py-1.5 font-mono text-meta font-semibold tracking-[0.06em] text-foreground uppercase"
                  : "border-b-2 border-transparent px-3 py-1.5 font-mono text-meta tracking-[0.06em] text-neutral-600 uppercase hover:text-foreground"
              }
            >
              {tab.label}
            </Link>
          )
        })}
      </nav>
      {INTELLIGENCE_TABS.length > 1 ? (
        <nav aria-label="Intelligence views" className="mt-1 flex flex-wrap gap-1 border-t border-rule/60 pt-1">
          {INTELLIGENCE_TABS.map((tab) => {
            const isCurrent = tab.id === activeTab
            return (
              <Link
                key={tab.id}
                href={tab.href}
                aria-current={isCurrent ? "page" : undefined}
                className={
                  isCurrent
                    ? "border-b-2 border-steel-600 px-2.5 py-1 font-mono text-label font-semibold tracking-[0.06em] text-foreground uppercase"
                    : "border-b-2 border-transparent px-2.5 py-1 font-mono text-label tracking-[0.06em] text-neutral-600 uppercase hover:text-foreground"
                }
              >
                {tab.label}
              </Link>
            )
          })}
        </nav>
      ) : null}
    </div>
  )
}
