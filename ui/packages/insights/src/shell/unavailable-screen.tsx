import { reloadPage } from "../lazy-panel"
import styles from "../insights.module.css"
import { GammaButton } from "../gamma/button"
import gammaTheme from "../gamma/gamma-theme.module.css"
import { LineState, PageHead } from "../page/page"
import type { Shell } from "./types"

export function renderUnavailableScreen(
  enterExample: Shell["enterExample"],
  error: Shell["error"],
  exampleStarting: Shell["exampleStarting"],
  resolvedTheme: Shell["resolvedTheme"],
  setMode: Shell["setMode"],
  setRetry: Shell["setRetry"],
  workspaceFailed: Shell["workspaceFailed"],
  hosted: boolean,
) {
  return (
    <div className={`${styles.root} ${gammaTheme.scope}`} data-insights-theme={resolvedTheme} data-host-menu={hosted || undefined}>
      <div className={styles.workspace}>
        <div className={styles.page}>
          <PageHead title="Insights" line={false} />
          <LineState
            kind="failed"
            entry
            className={styles.unavailable}
            title={workspaceFailed ? "The example workspace could not load" : "Insights is not answering"}
            actions={workspaceFailed ? (
              <GammaButton size="sm" variant="primary" onClick={reloadPage}>
                Reload the page
              </GammaButton>
            ) : (
              <>
                <GammaButton size="sm" variant="primary"
                  disabled={exampleStarting}
                  onClick={() => {
                    setMode("loading")
                    setRetry((value) => value + 1)
                  }}
                >
                  Retry connection
                </GammaButton>
                <GammaButton size="sm" variant="secondary" disabled={exampleStarting} onClick={() => { void enterExample() }}>
                  Explore the example
                </GammaButton>
              </>
            )}
          >
            {error && error.charAt(0).toUpperCase() + error.slice(1)}
          </LineState>
          {exampleStarting && <p className={styles.hint} role="status">Opening the example workspace…</p>}
          <p className={`${styles.hint} ${styles.setupHint}`}>
            Turn on the separate Insights service to connect live data and save dashboards that everyone sees. The
            example uses generated sample data and keeps its changes in this browser.
          </p>
        </div>
      </div>
    </div>
  )
}
