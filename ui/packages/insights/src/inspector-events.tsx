"use client";

import { ArrowUpRight, BellRing, CalendarClock, Layers, LayoutDashboard } from "lucide-react";
import type { RecordedEvent } from "./annotation-events";
import { formatApplicationRef } from "./application-matching";
import { formatEventDuration } from "./chart-event-handles";
import { useDashboardTimeZone } from "./dashboard-time-zone";
import { formatFocusWindowShort, resolveEventTargets } from "./incident-focus";
import type { StatusLevel } from "./status";
import { StatusChip } from "./status-chip";
import { TagBadge } from "./tag-badge";
import { useWorkspaceOperations } from "./workspace-events-context";

const CATEGORY_LABELS: Record<NonNullable<RecordedEvent["category"]>, string> = {
  deployment: "Deploy",
  release: "Release",
  incident: "Incident",
  alert: "Alert",
  maintenance: "Maint",
  annotation: "Note",
};

/**
 * The recorded events at a pinned or hovered observation. Each names its severity with the status chip, renders
 * pastel-colored tags, and surfaces one-click quick links to focus the associated dashboard, alert rule, or app.
 */
export function InspectorEvents({ events }: { events: readonly RecordedEvent[] }) {
  const timeZone = useDashboardTimeZone();
  const {
    dashboards,
    alertRules,
    applications,
    onFocusTimeWindow,
    onOpenEventDashboard,
    onOpenApplication,
    onOpenAlert,
  } = useWorkspaceOperations();

  if (!events.length) return null;
  const format = new Intl.DateTimeFormat(undefined, { hour: "2-digit", minute: "2-digit", timeZone, timeZoneName: "short" });

  return (
    <ul aria-label="Events at this time" className="mt-1.5 grid gap-2 border-t border-current/15 pt-1.5 text-xs">
      {events.map((event, index) => {
        const duration = formatEventDuration(event.timestamp, event.endTimestamp);
        const resolved = resolveEventTargets(event, dashboards, alertRules, applications);
        const primaryDash = resolved.primaryDashboard;
        const primaryAlert = resolved.relatedAlerts[0];
        const focusLabel = formatFocusWindowShort(resolved.focusWindow, timeZone);
        const hasQuickLinks = Boolean(
          (onOpenEventDashboard && primaryDash) ||
            (onFocusTimeWindow && resolved.focusWindow) ||
            (onOpenAlert && primaryAlert) ||
            (onOpenApplication && resolved.application),
        );

        return (
          <li key={`${event.id ?? event.timestamp}-${index}`} className="grid gap-1" data-inspector-event="">
            <div className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5">
              <StatusChip status={(event.severity ?? "unknown") as StatusLevel} label={event.label} size="inline" />
              {event.category && (
                <span className="text-[12px] opacity-80">
                  {CATEGORY_LABELS[event.category]}
                </span>
              )}
              <time dateTime={event.timestamp} className="tabular-nums opacity-80">
                {format.format(new Date(event.timestamp))}
                {duration ? ` · ${duration}` : ""}
              </time>
            </div>
            {(event.service || event.description) && (
              <p className="m-0 text-[12px] leading-snug opacity-80">
                {event.service ? <strong>{event.service}: </strong> : null}
                {event.description}
              </p>
            )}
            {event.tags && event.tags.length > 0 && (
              <div className="flex flex-wrap gap-1 pt-0.5">
                {event.tags.slice(0, 4).map((tag) => (
                  <TagBadge key={tag} tag={tag} size="xs" />
                ))}
              </div>
            )}
            {hasQuickLinks && (
              <div className="mt-0.5 flex flex-wrap items-center gap-1" data-event-quick-links="">
                {onOpenEventDashboard && primaryDash && (
                  <button
                    type="button"
                    className="inline-flex cursor-pointer items-center gap-1 border-0 bg-transparent py-0.5 pr-2 text-[12px] font-medium text-[var(--gamma-accent-text)] underline-offset-2 hover:underline pointer-coarse:min-h-11"
                    title={`Open ${primaryDash.dashboard.title} focused on ${focusLabel ?? "event window"}`}
                    onClick={(e) => {
                      e.stopPropagation();
                      onOpenEventDashboard(event, primaryDash.dashboard.id);
                    }}
                  >
                    <LayoutDashboard size={10} aria-hidden="true" />
                    <span>Focus {primaryDash.dashboard.title}</span>
                    <ArrowUpRight size={10} aria-hidden="true" />
                  </button>
                )}
                {onFocusTimeWindow && resolved.focusWindow && (
                  <button
                    type="button"
                    className="inline-flex cursor-pointer items-center gap-1 border-0 bg-transparent py-0.5 pr-2 text-[12px] font-medium text-[var(--gamma-accent-text)] underline-offset-2 hover:underline pointer-coarse:min-h-11"
                    title={`Zoom current dashboard to ${focusLabel ?? "incident window"}`}
                    onClick={(e) => {
                      e.stopPropagation();
                      onFocusTimeWindow(resolved.focusWindow!);
                    }}
                  >
                    <CalendarClock size={10} aria-hidden="true" />
                    <span>Zoom {focusLabel ?? "window"}</span>
                  </button>
                )}
                {onOpenAlert && primaryAlert && (
                  <button
                    type="button"
                    className="inline-flex cursor-pointer items-center gap-1 border-0 bg-transparent py-0.5 pr-2 text-[12px] font-medium text-[var(--gamma-accent-text)] underline-offset-2 hover:underline pointer-coarse:min-h-11"
                    title={`Open alert detail: ${primaryAlert.name}`}
                    onClick={(e) => {
                      e.stopPropagation();
                      onOpenAlert(primaryAlert.id, primaryAlert.application ?? resolved.application);
                    }}
                  >
                    <BellRing size={10} aria-hidden="true" />
                    <span>Alert</span>
                    <ArrowUpRight size={10} aria-hidden="true" />
                  </button>
                )}
                {onOpenApplication && resolved.application && (
                  <button
                    type="button"
                    className="inline-flex cursor-pointer items-center gap-1 border-0 bg-transparent py-0.5 pr-2 text-[12px] font-medium text-[var(--gamma-accent-text)] underline-offset-2 hover:underline pointer-coarse:min-h-11"
                    title={`Open application ${formatApplicationRef(resolved.application)}`}
                    onClick={(e) => {
                      e.stopPropagation();
                      onOpenApplication(resolved.application!);
                    }}
                  >
                    <Layers size={10} aria-hidden="true" />
                    <span>{resolved.application.name}</span>
                    <ArrowUpRight size={10} aria-hidden="true" />
                  </button>
                )}
              </div>
            )}
          </li>
        );
      })}
    </ul>
  );
}
