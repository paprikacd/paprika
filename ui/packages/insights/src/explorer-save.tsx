import type { Ref } from "react";
import { Copy, Trash2 } from "lucide-react";
import { ParameterEditor } from "./explorer-parameters";
import { GammaButton } from "./gamma/button";
import { GammaInput, GammaTextarea } from "./gamma/input";
import { GammaTabs } from "./gamma/tabs";
import { FormField } from "./page/controls";
import { SavedQueryDetailsEditor } from "./saved-query-details-editor";
import type { useExplorer } from "./use-explorer";
import "./lazy-style-boundary.css?explorer";
import styles from "./explorer.module.css";

/** Keeping the question: what it is called, its blanks, and where it goes next. */
export function ExplorerSave({ explorer, ref }: { explorer: ReturnType<typeof useExplorer>; ref?: Ref<HTMLElement> }) {
  const { draft, provider, persisted, dirty, busy, queryValid, remoteChanged, error, saveRecovery, notice, updateQuery } = explorer;
  return (
    <section ref={ref} className={styles.save} aria-label="Save query">
      <h2>Keep this question</h2>
      <fieldset disabled={busy} className={styles.saveFields}>
        <GammaTabs
          label="Query details sections"
          variant="underline"
          value={explorer.detailsTab}
          onChange={explorer.setDetailsTab}
          tabs={[
            {
              id: "overview",
              title: "Overview",
              content: (
                <div className={styles.saveSection}>
                  <FormField label="Name">
                    <GammaInput aria-label="Query name" value={draft.query.name} maxLength={120} placeholder="For example, Service availability" onChange={(event) => updateQuery({ name: event.target.value })} />
                  </FormField>
                  <FormField label="What it measures, if that helps">
                    <GammaTextarea
                      aria-label="Query description"
                      value={draft.query.description ?? ""}
                      maxLength={500}
                      rows={4}
                      className={styles.description}
                      onChange={(event) => updateQuery({ description: event.target.value })}
                    />
                  </FormField>
                  <SavedQueryDetailsEditor key={`${draft.query.id}:tags`} query={draft.query} onChange={updateQuery} disabled={busy} section="tags" collapsible={false} />
                </div>
              ),
            },
            {
              id: "parameters",
              title: `Parameters${draft.parameters.length ? ` (${draft.parameters.length})` : ""}`,
              content: (
                <ParameterEditor
                  parameters={draft.parameters}
                  disabled={busy}
                  onAdd={explorer.addParameter}
                  onRemove={explorer.removeParameter}
                  onChange={explorer.updateParameter}
                />
              ),
            },
            {
              id: "metadata",
              title: "Metadata",
              content: (
                <div className={styles.saveSection}>
                  <p className={styles.quiet}>A cover and a few facts make the query easier to find in the library.</p>
                  <SavedQueryDetailsEditor key={`${draft.query.id}:metadata`} query={draft.query} onChange={updateQuery} disabled={busy} section="metadata" collapsible={false} />
                </div>
              ),
            },
          ]}
        />
      </fieldset>
      <div className={styles.saveActs}>
        <GammaButton disabled={busy || !provider || !queryValid} loading={busy} onClick={() => void explorer.save()}>Save query</GammaButton>
        <GammaButton disabled={busy || !persisted || dirty || remoteChanged} onClick={explorer.use}>Use in dashboard</GammaButton>
        {persisted ? (
          <GammaButton variant="quiet" aria-label="Delete query" disabled={busy} onClick={() => void explorer.remove()}>
            <Trash2 size={14} aria-hidden="true" /> Delete
          </GammaButton>
        ) : null}
        {!persisted || dirty ? <p className={styles.quiet}>Save first to use this query in a dashboard.</p> : null}
        {error ? (
          <div role="alert" className={styles.error}>
            <p>{error}</p>
            {persisted && saveRecovery ? (
              <div className={styles.recovery}>
                <GammaButton size="sm" disabled={busy} onClick={() => void explorer.reload()}>Load latest saved version</GammaButton>
                <GammaButton size="sm" disabled={busy || !queryValid} onClick={() => void explorer.save(true)}>
                  <Copy size={14} aria-hidden="true" /> Save as new query
                </GammaButton>
              </div>
            ) : null}
          </div>
        ) : null}
        {notice ? <p role="status" className={styles.quiet}>{notice}</p> : null}
        {remoteChanged ? (
          <div className={styles.changed} role="status">
            <p>The saved query changed or was removed elsewhere. Your draft is preserved.</p>
            {!error || !saveRecovery ? (
              <GammaButton size="sm" disabled={busy} onClick={() => void explorer.reload()}>Load latest saved version</GammaButton>
            ) : null}
          </div>
        ) : null}
      </div>
    </section>
  );
}
