import styles from "../insights.module.css"
import gammaTheme from "../gamma/gamma-theme.module.css"
import { LineState } from "../page/page"
import type { Shell } from "./types"

export function renderLoadingScreen(
  resolvedTheme: Shell["resolvedTheme"],
  hosted: boolean,
) {
  return (
    <div className={`${styles.root} ${gammaTheme.scope}`} data-insights-theme={resolvedTheme} data-host-menu={hosted || undefined}>
      <div className={styles.workspace}>
        <div className={styles.page}>
          <LineState kind="loading" entry className={styles.opening} title="Opening your workspace…" />
        </div>
      </div>
    </div>
  )
}
