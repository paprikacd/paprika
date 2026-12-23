"use client";

import { useLayoutEffect, useRef } from "react";
import { ArrowLeft, Plus, Square } from "lucide-react";
import type { SavedQuery } from "./schema";
import { ExplorerAnswer } from "./explorer-answer";
import { resultWidget } from "./explorer-draft";
import { ExplorerSave } from "./explorer-save";
import { TestValues } from "./explorer-parameters";
import { QueryBuilder } from "./query-builder";
import { GammaButton } from "./gamma/button";
import { GammaConfirmation } from "./gamma/confirmation";
import { GammaSelect } from "./gamma/select";
import { PageHead } from "./page/page";
import { savedQueryOption } from "./saved-query-presentation";
import { providerOption } from "./source-identity";
import { TimeRangeControl } from "./time-range";
import { useExplorer, type ExplorerProps } from "./use-explorer";
import "./lazy-style-boundary.css?explorer";
import styles from "./explorer.module.css";

const KIND_LABELS: Record<SavedQuery["kind"], string> = { metrics: "Metrics", traces: "Traces", records: "Records" };
const clock = new Intl.DateTimeFormat("en", { hour: "2-digit", minute: "2-digit", hourCycle: "h23" });

/** One question, asked of one source, and its answer. */
export function Explorer(props: ExplorerProps) {
  const { client, providers, onClose, onUse } = props;
  const explorer = useExplorer(props);
  const { draft, provider, library, persisted, dirty, busy, running, executed } = explorer;
  const save = useRef<HTMLElement>(null);
  const workbench = useRef<HTMLElement>(null);
  const picking = useRef<string>(undefined);
  // Another source or kind starts a new builder, and its picker with it: the keyboard stays on the picker just used.
  useLayoutEffect(() => {
    if (picking.current) workbench.current?.querySelector<HTMLElement>(`[aria-label="${picking.current}"]`)?.focus({ preventScroll: true });
    picking.current = undefined;
  }, [draft.query.id, draft.query.kind, draft.query.providerId]);
  const saved = !persisted ? "Not saved yet." : `Saved as ${persisted.name}${dirty ? ", with unsaved changes" : ""}.`;
  return (
    <section className={styles.explorer} aria-label="Data source explorer">
      <PageHead
        title="Explore"
        line={false}
        say={`${executed ? `Asked at ${clock.format(executed.at)}.` : "Nothing asked yet."} ${saved}`}
        actions={
          <>
            <GammaButton variant="quiet" size="sm" disabled={busy} onClick={() => { explorer.cancel(); onClose(); }}>
              <ArrowLeft size={15} aria-hidden="true" /> Dashboard
            </GammaButton>
            <GammaButton variant="quiet" size="sm" disabled={busy} onClick={() => void explorer.startOver()}>
              <Plus size={15} aria-hidden="true" /> New query
            </GammaButton>
            <div role="group" aria-label="Saved query library" className={styles.library}>
              <GammaSelect
                aria-label="Open saved query"
                size="sm"
                value={persisted?.id ?? ""}
                placeholder={library.length ? `Saved queries, ${library.length}` : "No saved queries yet"}
                options={library.map(savedQueryOption)}
                searchable
                disabled={busy || !library.length}
                onValueChange={(id) => void explorer.select(id)}
              />
            </div>
          </>
        }
      />
      <section ref={workbench} className={styles.workbench} aria-label="Query workbench">
        <QueryBuilder
          key={`${draft.query.id}:${draft.query.kind}`}
          widget={resultWidget(draft.query, "timeseries")}
          client={provider ? client : undefined}
          provider={provider}
          parameters={draft.parameters}
          onValidityChange={explorer.setQueryValid}
          onChange={(query) => explorer.updateQuery({ query })}
          onSubmit={() => { void explorer.run(); }}
          showRunControl={false}
          defaultExpanded={!persisted && !draft.query.query}
          compact
          disabled={busy}
          slots={{
            lead: (
              <>
                {provider && provider.capabilities.length > 1 ? (
                  <div className={styles.kind}>
                    <GammaSelect
                      aria-label="Explore query kind"
                      size="sm"
                      value={draft.query.kind}
                      disabled={busy || !!persisted}
                      options={provider.capabilities.map((value) => ({ value, label: KIND_LABELS[value] }))}
                      onValueChange={(kind) => { picking.current = "Explore query kind"; explorer.updateQuery({ kind: kind as SavedQuery["kind"], query: "" }); }}
                    />
                  </div>
                ) : null}
                <div className={styles.source}>
                  <GammaSelect
                    aria-label="Explore data source"
                    size="sm"
                    value={draft.query.providerId}
                    disabled={busy}
                    searchable
                    options={providers.map(providerOption)}
                    onValueChange={(id) => { picking.current = "Explore data source"; void explorer.chooseProvider(id); }}
                  />
                </div>
              </>
            ),
            trail: <TimeRangeControl dashboard={explorer.time} onChange={explorer.setTime} />,
            run: (
              <div className={styles.run}>
                {running ? (
                  <GammaButton onClick={explorer.cancelByHand}>
                    <Square size={13} aria-hidden="true" /> Cancel query
                  </GammaButton>
                ) : null}
                <GammaButton
                  className={styles.runButton}
                  variant="primary"
                  disabled={running || busy || !provider || !draft.query.query.trim() || !explorer.queryValid}
                  loading={running}
                  onClick={() => void explorer.run()}
                >
                  {running ? "Running query…" : "Run query"}
                </GammaButton>
              </div>
            ),
            aside: (
              <GammaButton
                variant="quiet"
                size="sm"
                disabled={busy || draft.parameters.length >= 20}
                onClick={() => {
                  explorer.addParameter();
                  explorer.setDetailsTab("parameters");
                  save.current?.scrollIntoView?.({ block: "center" });
                }}
              >
                Add a blank to fill in later
              </GammaButton>
            ),
            under: <TestValues parameters={draft.parameters} values={explorer.testValues} onChange={explorer.setTestValue} />,
            answer: <ExplorerAnswer explorer={explorer} onUse={onUse} />,
          }}
        />
      </section>
      <ExplorerSave explorer={explorer} ref={save} />
      <GammaConfirmation request={explorer.confirmation.request} onResolve={explorer.confirmation.resolve} />
    </section>
  );
}
