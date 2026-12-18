"use client";

import { ArrowUpRight } from "lucide-react";
import type { Widget } from "./schema";
import type { DrilldownContext } from "./drilldown";
import { useWidgetDrilldown } from "./widget-drilldown";
import { drilldownContextReason } from "./widget-context";
import { linkBindings } from "./drilldown";
import { isApplicationLink } from "./schema";
import { formatDrilldownContextSummary } from "./embed-drilldown";
import { GammaButton } from "./gamma/button";
import styles from "./chart-styles.module.css";

/** Named actions use the pinned observation, including an explicit missing value. */
export function ObservationDrilldowns({ widget, context }: { widget: Widget; context: DrilldownContext }) {
  const open = useWidgetDrilldown();
  if (!open || !widget.drilldowns?.length) return null;
  const contextSummary = formatDrilldownContextSummary(context);
  return (
    <div className={styles.tooltipActions} data-tooltip-drilldowns="">
      <span className={styles.plotTooltipCaption}>
        Drill down{contextSummary ? ` · ${contextSummary}` : ""}
      </span>
      <div className={styles.tooltipDrilldownList}>
        {widget.drilldowns.map((link) => {
          const reason = drilldownContextReason({ bindings: linkBindings(link) }, context);
          const note = isApplicationLink(link)
            ? "Opens the application page."
            : link.carryTimeRange === false
              ? "Uses the destination time range."
              : "Keeps active variables & time range.";
          return (
            <div key={link.id} className={styles.tooltipDrilldownItem}>
              <GammaButton
                size="sm"
                variant="secondary"
                disabled={!!reason}
                title={reason ?? note}
                onClick={() => open(link, context)}
              >
                <span>{link.title}</span>
                <ArrowUpRight size={13} aria-hidden="true" />
              </GammaButton>
              {reason && <p className={styles.tooltipActionReason}>{reason}</p>}
            </div>
          );
        })}
      </div>
    </div>
  );
}
