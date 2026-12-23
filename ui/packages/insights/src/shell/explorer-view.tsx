import { Suspense } from "react"
import styles from "../insights.module.css"
import { GammaButton } from "../gamma/button"
import { Explorer } from "./lazy-panels"
import type { Shell } from "./types"

export function renderExplorerView(
  explorerOpened: Shell["explorerOpened"],
  explorerSource: Shell["explorerSource"],
  exploring: Shell["exploring"],
  leaveExplorer: () => void,
  libraryClient: Shell["libraryClient"],
  providers: Shell["providers"],
  queriesError: Shell["queriesError"],
  queriesLoaded: Shell["queriesLoaded"],
  queriesLoading: Shell["queriesLoading"],
  savedQueries: Shell["savedQueries"],
  setExplorerDirty: Shell["setExplorerDirty"],
  setLibraryRevision: Shell["setLibraryRevision"],
  updateSavedQueries: Shell["updateSavedQueries"],
  linkSavedQuery: Shell["linkSavedQuery"],
) {
  if (!explorerOpened) return null
  return (
    <section hidden={!exploring} className={styles.explorerArea} aria-label="Data source explorer">
      {queriesLoading && <p className={styles.loading} role="status">Loading saved queries…</p>}
      {queriesError && (
        <div role="alert">
          <p>{queriesError}</p>
          <GammaButton variant="secondary" onClick={() => setLibraryRevision((value) => value + 1)}>
            Reload saved queries
          </GammaButton>
        </div>
      )}
      {queriesLoaded && (
        <Suspense fallback={<p className={styles.loading}>Loading explorer…</p>}>
          <Explorer
            key={explorerSource.revision}
            initialProviderId={explorerSource.providerId}
            initialSeed={explorerSource.seed}
            client={libraryClient}
            providers={providers}
            queries={savedQueries}
            onQueriesChange={updateSavedQueries}
            onDirtyChange={setExplorerDirty}
            onUse={linkSavedQuery}
            onClose={leaveExplorer}
            active={exploring && !queriesLoading && !queriesError}
          />
        </Suspense>
      )}
    </section>
  )
}
