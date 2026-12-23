import { providerOption, QuerySourceIcon } from "./source-identity";
import { widgetKind, supportsAnnotationSource, type Provider, type Widget } from "./schema";
import type { StarterQuery } from "./widget-registry";
import { StarterQueryChips } from "./starter-query-chips";
import type { InsightsClient } from "./client";
import { QueryBuilder, type QueryFetcher } from "./query-builder";
import { SloSourceEditor } from "./slo-source-editor";
import { sloSummaryPluginId } from "./slo";
import { GammaButton } from "./gamma/button";
import { GammaTextarea } from "./gamma/input";
import { GammaSelect } from "./gamma/select";
import { useSourceStatus } from "./source-status";
import { useSavedQueryLibrary } from "./saved-query-context";
import { AnnotationSourceEditor } from "./annotation-source-editor";
import { SavedQueryPicker, SavedQueryBindingEditor } from "./saved-query-controls";
import "./lazy-style-boundary.css?editor";
import styles from "./editor.module.css";

/** What the chart asks, and of which data source: a question of its own or a saved one. */
export function QuestionTab({ draft, setDraft, onQueryOf, library, linkedQuery, compatible, sourceStatus, starters, onStarter, pluginConfig, setPluginConfig, editorRevision, onValidityChange, providers, client, range, queryFetcher }: {
  draft: Widget;
  setDraft: (draft: Widget, group?: string) => void;
  /** The query an objective compiles to. It joins the draft only when it differs. */
  onQueryOf: (query: string) => void;
  library: ReturnType<typeof useSavedQueryLibrary>;
  /** The saved query the draft follows, when there is one. */
  linkedQuery: ReturnType<typeof useSavedQueryLibrary>["queries"][number] | undefined;
  /** The data sources that can answer this kind of question. */
  compatible: Provider[];
  sourceStatus: ReturnType<typeof useSourceStatus>;
  starters: StarterQuery[];
  onStarter: (starter: StarterQuery) => void;
  pluginConfig: string;
  setPluginConfig: (config: string) => void;
  /** Changes when Undo or a starter replaces the query, so the builder reads it again. */
  editorRevision: number;
  onValidityChange: (valid: boolean) => void;
  providers: Provider[];
  client?: InsightsClient;
  range?: { start: number; end: number };
  queryFetcher?: QueryFetcher;
}) {
  return (
    <div className={styles.stack}>
      <label className={styles.field}>
        Query source
        <GammaSelect
          aria-label="Widget query source"
          value={draft.queryRef ? "saved" : "custom"}
          options={[
            { value: "custom", label: "Custom query", icon: <QuerySourceIcon kind="provider" /> },
            { value: "saved", label: "Saved query", icon: <QuerySourceIcon kind="saved" /> },
          ]}
          onValueChange={(value) =>
            setDraft({
              ...draft,
              queryRef: value === "saved" ? { id: "" } : undefined,
            })
          }
        />
      </label>
      {draft.queryRef ? (
        <>
          <SavedQueryPicker
            queries={library.queries}
            kind={widgetKind(draft)}
            value={draft.queryRef.id}
            disabled={library.loading}
            onChange={(id) => {
              const saved = library.queries.find(
                (entry) => entry.id === id,
              );
              setDraft({
                ...draft,
                providerId: saved?.providerId ?? draft.providerId,
                queryRef: { id },
              });
            }}
          />
          {library.error && (
            <p role="alert" className={styles.error}>
              {library.error}
            </p>
          )}
          {linkedQuery && (
            <>
              <label className={styles.field}>
                Saved query template
                <GammaTextarea
                  aria-label="Saved query template"
                  className={styles.codeInput}
                  value={linkedQuery.query}
                  rows={5}
                  readOnly
                />
              </label>
              <SavedQueryBindingEditor
                query={linkedQuery}
                bindings={draft.queryRef.bindings}
                variables={library.variables}
                values={library.values}
                onChange={(bindings) =>
                  setDraft({
                    ...draft,
                    queryRef: {
                      id: draft.queryRef!.id,
                      bindings: bindings.filter(
                        (binding) =>
                          binding.source === "variable" ||
                          binding.source === "constant",
                      ),
                    },
                  })
                }
              />
            </>
          )}
          <p className={styles.hint}>
            This widget follows the saved query. Switching to a custom
            query restores your previous custom draft.
          </p>
          {library.onOpenExplorer && <>
            <p className={styles.hint}>Save your query in Explore, then choose Dashboard to return here. Your widget draft stays intact.</p>
            <GammaButton variant="secondary" onClick={() => library.onOpenExplorer?.()}>Edit in Explore</GammaButton>
          </>}
          <GammaButton
            variant="secondary"
            onClick={() =>
              setDraft({ ...draft, queryRef: undefined })
            }
          >
            Use custom query
          </GammaButton>
        </>
      ) : (
        <>
          <label className={styles.field}>
            Data source
            <GammaSelect
              aria-label="Data source"
              value={draft.providerId}
              onValueChange={(providerId) =>
                setDraft({ ...draft, providerId })
              }
              options={[
                ...(!compatible.some(
                  (item) => item.id === draft.providerId,
                )
                  ? [
                      {
                        value: draft.providerId,
                        label: sourceStatus === "pending" ? "Data sources are loading" : "Choose a compatible provider",
                      },
                    ]
                  : []),
                ...compatible.map(providerOption),
              ]}
            />
          </label>
          {starters.length > 0 && <StarterQueryChips starters={starters} onChoose={onStarter} />}
          {draft.type === "plugin" && draft.pluginId === sloSummaryPluginId ? (
            // The objective is compiled from the configuration at run time, so there is no free query to edit.
            <SloSourceEditor config={pluginConfig} onConfig={setPluginConfig} onQuery={onQueryOf} />
          ) : (
            <QueryBuilder
              key={editorRevision}
              live
              onValidityChange={onValidityChange}
              widget={draft}
              provider={providers.find((provider) => provider.id === draft.providerId)}
              parameters={library.variables?.map((variable) => ({ ...variable, type: "string" }))}
              client={client}
              range={range}
              queryFetcher={queryFetcher}
              onChange={(query) => setDraft({ ...draft, query }, "chart:query")}
            />
          )}
        </>
      )}
      {supportsAnnotationSource(draft.type, draft.pluginId) && <AnnotationSourceEditor widget={draft} onChange={setDraft} />}
    </div>
  );
}
