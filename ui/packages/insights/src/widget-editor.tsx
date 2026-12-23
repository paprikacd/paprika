import { useEffect, useId, useRef, useState, type ReactNode } from "react";
import { useDraftHistory } from "./history";
import { isApplePlatform, type ChartCommands } from "./use-insights-shortcuts";
import { ariaKeyshortcutsFor, hintFor } from "./shortcuts";
import type { PreviewFootprints } from "./canvas";
import { stringify as stringifyYaml } from "yaml";
import { ArrowLeft, Copy, Save, MoreHorizontal, Trash2, Undo2, Redo2 } from "lucide-react";
import { widgetKind, widgetSchema, pluginConfigSchema, supportsTooltipView, supportsAnnotationSource, preferredProvider, defaultWidgetTitle, type Dashboard, type Provider, type Widget, type QueryResult } from "./schema";
import { getWidgetDefinition, useWidgetDefinitions, type StarterQuery } from "./widget-registry";
import { suggestVisualizations, visualizationValue } from "./visualization-suggestions";
import { PluginConfigEditor } from "./plugin-config-editor";
import { analyzeBindingRepairs } from "./binding-repair";
import type { InsightsClient } from "./client";
import type { QueryFetcher } from "./query-builder";
import { sloSummaryPluginId } from "./slo";
import { GammaTabs } from "./gamma/tabs";
import { DrilldownEditor } from "./drilldown-editor";
import { SelectionEditor } from "./selection-editor";
import { GammaButton } from "./gamma/button";
import { LineRule, PageHead } from "./page/page";
import { GammaActionMenu } from "./gamma/action-menu";
import { GammaInput, GammaTextarea } from "./gamma/input";
import { GammaSelect } from "./gamma/select";
import { useSourceStatus } from "./source-status";
import { validateTooltipQueryTemplate } from "./tooltip-context";
import { useSavedQueryLibrary } from "./saved-query-context";
import { resolveSavedQueryReference } from "./saved-queries";
import { validateLinkedTooltip } from "./saved-query-editor";
import { gridPlacement, layoutMoveBlockers, moveLayout, savedLayout, type LayoutMove } from "./layout-edit";
import type { Layout } from "react-grid-layout";
import type { CanvasMode } from "./responsive-layout";
import { StyleEditor } from "./widget-editor-look";
import { PlaceTab } from "./widget-editor-place";
import { PreviewPane } from "./widget-editor-preview";
import { QuestionTab } from "./widget-editor-question";
import { supportsTooltipSettings, tooltipPresentation, TooltipsTab } from "./widget-editor-tooltips";
import "./lazy-style-boundary.css?editor";
import styles from "./editor.module.css";

/** Apply changes writes the draft to the dashboard. With save, Apply and save also saves the dashboard. */
export type ApplyOptions = { save?: boolean };

export const widgetLabels = {
  timeseries: "Time series",
  bar: "Bar chart",
  stat: "Single value",
  table: "Metrics table",
  traces: "Trace explorer",
  heatmap: "Status grid",
  plugin: "Plugin",
};

export function WidgetEditor({
  widget,
  providers,
  onApply,
  onPreview,
  onDirtyChange,
  workspace,
  onDraftValidityChange,
  onClose,
  onDuplicate,
  onDelete,
  client,
  range,
  queryFetcher,
  dashboards = [],
  queryFields,
  result,
  onCommands,
}: {
  widget: Widget;
  providers: Provider[];
  onApply: (widget: Widget, layout?: Layout, options?: ApplyOptions) => void;
  onPreview?: (widget: Widget) => void;
  onDirtyChange?: (dirty: boolean) => void;
  workspace: {
    preview: ReactNode;
    /** The tile's footprint on the dashboard, from the canvas. Absent until the dashboard has been measured. */
    previewFootprints?: PreviewFootprints;
    /** The canvas arrangement on this screen. Below wide, the saved grid's positions do not show. */
    canvasMode?: CanvasMode;
    dashboardTitle: string;
    /** The dashboard has changes that Save dashboard would write. Drives the identity line and the save button. */
    dashboardDirty: boolean;
    /** Save dashboard is blocked, for example while a save is running. */
    saveBusy: boolean;
    onSaveDashboard: () => void;
    onDiscard: () => void;
    widgets: Widget[];
  };
  onDraftValidityChange?: (valid: boolean) => void;
  onClose: () => void;
  onDuplicate: () => void;
  onDelete: () => void;
  client?: InsightsClient;
  range?: { start: number; end: number };
  queryFetcher?: QueryFetcher;
  dashboards?: Dashboard[];
  queryFields?: import("./query-connections").QueryFields;
  /** The widget's loaded result, when the host has one. Plugin configuration checks use it. */
  result?: QueryResult;
  /** Receives the chart's undo, redo and apply commands for the host's keyboard shortcuts, and null on unmount. */
  onCommands?: (commands: ChartCommands | null) => void;
}) {
  const definitions = useWidgetDefinitions();
  const library = useSavedQueryLibrary();
  const editorRef = useRef<HTMLElement>(null);
  const previewRef = useRef<HTMLElement>(null);
  const settingsRef = useRef<HTMLElement>(null);
  const queryRef = useRef<HTMLElement>(null);
  const errorId = useId();
  function jumpTo(target: HTMLElement | null) {
    if (!target) return;
    const header = editorRef.current?.querySelector("header");
    // The head stays on screen, under whatever the host keeps there.
    const covered = header ? header.getBoundingClientRect().height + (parseFloat(getComputedStyle(header).top) || 0) : 0;
    const top = window.scrollY + target.getBoundingClientRect().top - covered - 12;
    target.focus({ preventScroll: true });
    window.scrollTo({ top, behavior: window.matchMedia("(prefers-reduced-motion: reduce)").matches ? "auto" : "smooth" });
  }
  const initialDraft = {
    draft: widget,
    size: null as { w: number; h: number } | null,
    pluginConfig: JSON.stringify(widget.config ?? {}, null, 2),
    tooltipPluginConfig: JSON.stringify(widget.options?.tooltipView?.config ?? {}, null, 2),
    layout: undefined as Layout | undefined,
  };
  const history = useDraftHistory(initialDraft);
  const { draft, size, pluginConfig, tooltipPluginConfig, layout: stagedLayout } = history.present;
  // A group name merges a burst of keystrokes in one field into one undo step (see useDraftHistory).
  const setDraft = (draft: Widget, group?: string) => history.update(current => ({ ...current, draft }), group ? { group } : undefined);
  const setSize = (size: { w: number; h: number } | null) => history.update(current => ({ ...current, size }));
  const setPluginConfig = (pluginConfig: string) => history.update(current => ({ ...current, pluginConfig }));
  const setTooltipPluginConfig = (tooltipPluginConfig: string) => history.update(current => ({ ...current, tooltipPluginConfig }));
  const [base, setBase] = useState(widget);
  const [tab, setTab] = useState("style");
  const [queryTab, setQueryTab] = useState("query");
  const [sourceFormat, setSourceFormat] = useState("json");
  const [queryDraftValid, setQueryDraftValid] = useState(true);
  const [pendingVisualization, setPendingVisualization] = useState<string>();
  const [editorRevision, setEditorRevision] = useState(0);
  // Starter chips fill an empty or default query, and only for a custom query. A family is every widget of the same kind.
  const ownDefinition = getWidgetDefinition(draft);
  const draftProviderType = providers.find((provider) => provider.id === draft.providerId)?.type;
  const starterChips = (ownDefinition?.starterQueries ?? []).filter((starter) => draftProviderType !== undefined && starter.providerTypes.includes(draftProviderType));
  const familyStarters = definitions
    .filter((entry) => ownDefinition !== undefined && entry.dataKind === ownDefinition.dataKind)
    .flatMap((entry) => entry.starterQueries ?? []);
  const startersOffered = !draft.queryRef && starterChips.length > 1 &&
    (draft.query.trim() === "" || draft.query === "up" || familyStarters.some((starter) => starter.query === draft.query));
  /**
   * One undo step: the query, plus the unit and title while they are still empty, the default or what the previous
   * starter wrote. A unit or title the author typed is kept, and a starter without a unit clears the previous one's.
   */
  function applyStarter(starter: StarterQuery) {
    history.update(current => {
      const previous = familyStarters.find((entry) => entry.query === current.draft.query);
      const unitFromStarter = current.draft.unit === "" || (previous !== undefined && current.draft.unit === (previous.unit ?? ""));
      const titleFromStarter = current.draft.title === defaultWidgetTitle(current.draft.type, ownDefinition?.label) ||
        (previous !== undefined && current.draft.title === previous.label);
      return {
        ...current,
        draft: {
          ...current.draft,
          query: starter.query,
          unit: unitFromStarter ? starter.unit ?? "" : current.draft.unit,
          title: titleFromStarter ? starter.label : current.draft.title,
        },
      };
    });
    setEditorRevision(revision => revision + 1);
  }
  const contentKey = (value: Widget) => JSON.stringify({ ...value, layout: { w: value.layout.w, h: value.layout.h } });
  const draftKey = JSON.stringify([draft, size, pluginConfig, tooltipPluginConfig, stagedLayout]);
  const [previewRevision, setPreviewRevision] = useState({ key: draftKey, widget });
  const emittedDraftKey = useRef(draftKey);
  const stale = contentKey(widget) !== contentKey(base) &&
    contentKey(widget) !== contentKey(previewRevision.widget);
  const dimensions = { w: size?.w ?? widget.layout.w, h: size?.h ?? widget.layout.h };
  const position = stagedLayout?.find(item => item.i === widget.id) ?? widget.layout;
  const layoutWidgets = workspace.widgets.map(item => {
    const placed = stagedLayout?.find(box => box.i === item.id);
    return { ...item, layout: { ...item.layout, ...(placed ? { x: placed.x, y: placed.y, w: placed.w, h: placed.h } : {}), ...(item.id === widget.id ? dimensions : {}) } };
  });
  const blockedMoves = layoutMoveBlockers(layoutWidgets, widget.id);
  function move(dx: number, dy: number) {
    const direction: LayoutMove = dy < 0 ? "up" : dy > 0 ? "down" : dx < 0 ? "left" : "right";
    const edit = moveLayout(savedLayout(layoutWidgets), widget.id, direction);
    if ("layout" in edit) history.update(current => ({ ...current, layout: edit.layout }));
  }
  const pendingDefinition = pendingVisualization && definitions.find((item) =>
    (item.type === "plugin" ? `plugin:${item.id}` : item.type) === pendingVisualization,
  );
  const pendingQueryLoss = !!pendingDefinition && pendingDefinition.dataKind !== widgetKind(draft);
  const pendingEventLoss = !!pendingDefinition && !!draft.annotationSource &&
    !supportsAnnotationSource(pendingDefinition.type, pendingDefinition.id);
  const sourceStatus = useSourceStatus();
  // An SLO objective compiles PromQL, so only Prometheus providers can run it.
  const sloDraft = draft.type === "plugin" && draft.pluginId === sloSummaryPluginId;
  const compatible = providers.filter((provider) =>
    provider.capabilities.includes(widgetKind(draft)) && (!sloDraft || provider.type === "prometheus"),
  );
  const linkedQuery = library.queries.find(
    (entry) => entry.id === draft.queryRef?.id,
  );
  function parseDraft(): Widget {
    let config: unknown;
    let tooltipView = draft.options?.tooltipView;
    try {
      if (draft.type === "plugin") {
        config = JSON.parse(pluginConfig);
        const definition = getWidgetDefinition(draft);
        if (!definition)
          throw new Error(
            "This plugin is not registered. Choose an available visualization.",
          );
        if (definition.parseConfig)
          config = definition.parseConfig(pluginConfigSchema.parse(config));
      }
      if (tooltipView?.type === "plugin") {
        const definition = getWidgetDefinition("plugin", tooltipView.pluginId);
        if (!definition)
          throw new Error(
            "Choose an available tooltip plugin before applying.",
          );
        if (definition.dataKind !== tooltipView.dataKind)
          throw new Error(
            "The tooltip plugin data kind does not match its registered definition.",
          );
        let tooltipConfig: Widget["config"] = pluginConfigSchema.parse(
          JSON.parse(tooltipPluginConfig),
        );
        if (definition.parseConfig)
          tooltipConfig = definition.parseConfig(tooltipConfig);
        tooltipView = { ...tooltipView, config: tooltipConfig };
      }
    } catch (cause) {
      throw new Error(
        cause instanceof Error
          ? cause.message
          : "Plugin configuration must be valid JSON.",
      );
    }
    const parsed = widgetSchema.safeParse({
      ...draft,
      ...(draft.type === "plugin" ? { config } : {}),
      ...(tooltipView ? { options: { ...draft.options, tooltipView } } : {}),
      layout: {
        ...widget.layout,
        y: position.y,
        w: dimensions.w,
        h: dimensions.h,
        x: Math.min(position.x, 12 - dimensions.w),
      },
    });
    if (!parsed.success) {
      throw new Error(
        parsed.error.issues
          .map((issue) => issue.path.at(-1) === "showStatBar" ? issue.message : `${issue.path.join(".")}: ${issue.message}`)
          .join("\n"),
      );
    }
    if (draft.queryRef) {
      try {
        if (library.loading)
          throw new Error("The saved query library is loading.");
        if (library.error) throw new Error(library.error);
        const resolved = resolveSavedQueryReference(
          draft.queryRef,
          library.queries,
          library.values,
          widgetKind(draft),
        );
        if (!compatible.some((provider) => provider.id === resolved.providerId))
          throw new Error(
            "Choose a saved query with an available compatible provider.",
          );
      } catch (cause) {
        throw new Error(
          cause instanceof Error
            ? cause.message
            : "Check the saved query mappings.",
        );
      }
    }
    if (parsed.data.annotationSource) {
      if (library.loading) throw new Error("The saved query library is loading.");
      if (library.error) throw new Error(library.error);
      const resolved = resolveSavedQueryReference(parsed.data.annotationSource.queryRef, library.queries, library.values, "records");
      if (!providers.some(provider => provider.id === resolved.providerId && provider.capabilities.includes("records")))
        throw new Error("Choose an event query with an available records provider.");
    }
    if (
      !draft.queryRef &&
      !compatible.some((provider) => provider.id === draft.providerId)
    ) {
      throw new Error(
        sourceStatus === "pending"
          ? "Data sources are loading. Apply this visualization again when they finish."
          : "Choose a provider compatible with this visualization.",
      );
    }
    const tooltip = parsed.data.options?.tooltipView;
    if (tooltip?.source?.type === "query") {
      const source = tooltip.source;
      const kind = widgetKind(tooltip);
      if (
        !providers.some(
          (provider) =>
            provider.id === source.providerId &&
            provider.capabilities.includes(kind),
        )
      ) {
        throw new Error("Choose a compatible provider for the tooltip query.");
      }
      try {
        validateTooltipQueryTemplate(source);
      } catch (cause) {
        throw new Error(
          `Tooltip query: ${cause instanceof Error ? cause.message : "Check its variable mappings."}`,
        );
      }
    }
    if (tooltip?.source?.type === "saved") {
      try {
        validateLinkedTooltip(tooltip, library, providers);
      } catch (cause) {
        throw new Error(
          cause instanceof Error
            ? cause.message
            : "Check the saved tooltip query mappings.",
        );
      }
    }
    if (
      tooltip?.source?.type === "widget" &&
      widgetKind(tooltip) !== widgetKind(draft)
    ) {
      throw new Error(
        "The existing widget data is incompatible with this tooltip visualization.",
      );
    }
    return parsed.data;
  }
  let preview: Widget | undefined;
  let validationError = "";
  try {
    preview = parseDraft();
  } catch (cause) {
    validationError = cause instanceof Error ? cause.message : "Check the widget settings.";
  }
  const bindingAnalysis =
    !validationError &&
    preview?.type === "plugin" &&
    result &&
    !(result.truncated || result.records?.truncated)
      ? analyzeBindingRepairs(
          getWidgetDefinition(preview),
          preview.config as Record<string, unknown> | undefined,
          result,
          queryFields,
          preview.unit,
        )
      : undefined;
  const bindingError =
    bindingAnalysis && !bindingAnalysis.canApply
      ? bindingAnalysis.invalidRoles[0]?.message ?? "Repair invalid field bindings before applying."
      : "";
  const error = validationError || bindingError || (!queryDraftValid ? "Finish the guided query or close the builder to keep the current expression." : "");
  // Keep an accepted revision alongside the local controls. Reconcile our own
  // host echo before rendering; external Undo/document changes remain stale.
  if (contentKey(widget) === contentKey(previewRevision.widget) && contentKey(widget) !== contentKey(base)) {
    setBase(widget);
  }
  if (!stale && preview && !bindingError && queryDraftValid && previewRevision.key !== draftKey) {
    setPreviewRevision({ key: draftKey, widget: preview });
  }
  // Focused editing stages a last-valid preview; only Apply commits to the dashboard draft.
  useEffect(() => {
    if (emittedDraftKey.current === previewRevision.key) return;
    emittedDraftKey.current = previewRevision.key;
    (onPreview ?? onApply)(previewRevision.widget);
  }, [previewRevision, onApply, onPreview]);
  useEffect(() => {
    onDraftValidityChange?.(!stale && !validationError && !bindingError && queryDraftValid);
  }, [onDraftValidityChange, stale, validationError, bindingError, queryDraftValid]);
  useEffect(() => () => onDraftValidityChange?.(true), [onDraftValidityChange]);

  const dirty = JSON.stringify(history.present) !== JSON.stringify(initialDraft) || !queryDraftValid;
  useEffect(() => { onDirtyChange?.(dirty); }, [onDirtyChange, dirty]);
  function travel(direction: "undo" | "redo") {
    history[direction]();
    setPendingVisualization(undefined);
    setQueryDraftValid(true);
    setEditorRevision(revision => revision + 1);
  }
  function apply(options?: ApplyOptions) {
    if (stale || error || !preview) return;
    setPreviewRevision({ key: draftKey, widget: preview });
    if (options) onApply(preview, stagedLayout, options);
    else if (stagedLayout) onApply(preview, stagedLayout);
    else onApply(preview);
  }
  // The host's keyboard shortcuts act through these. Registered on every render, so they see the current draft.
  useEffect(() => {
    // Undo and redo are no-ops without history. travel() remounts the editor, so it must not run then.
    onCommands?.({
      undo: () => { if (history.canUndo) travel("undo") },
      redo: () => { if (history.canRedo) travel("redo") },
      apply: () => apply(),
      applyAndSave: () => apply({ save: true }),
      canApply: !stale && !error && !!preview,
      canApplyAndSave: !stale && !error && !!preview && !workspace.saveBusy && (dirty || workspace.dashboardDirty),
    });
  });
  useEffect(() => () => onCommands?.(null), [onCommands]);
  const applePlatform = isApplePlatform();
  // Apply and save needs a valid, current draft, a save that is not running, and something changed to save.
  const applySaveDisabled = stale || !!error || !!workspace.saveBusy || (!dirty && !workspace.dashboardDirty);
  function chooseVisualization(value: string, acceptReplacement = false) {
    const definition = definitions.find((item) =>
      (item.type === "plugin" ? `plugin:${item.id}` : item.type) === value,
    );
    if (!definition) return;
    const type = definition.type, capability = definition.dataKind;
    const replacesQuery = capability !== widgetKind(draft);
    const removesEvent = !!draft.annotationSource && !supportsAnnotationSource(type, definition.id);
    if ((replacesQuery || removesEvent) && !acceptReplacement) {
      setPendingVisualization(value);
      return;
    }
    // An SLO objective compiles PromQL, so switching to it keeps a Prometheus provider and never a provider of another type.
    const objectiveOnly = type === "plugin" && definition.id === sloSummaryPluginId;
    const usable = (item: Provider) => item.capabilities.includes(capability) && (!objectiveOnly || item.type === "prometheus");
    const provider = providers.find((item) => item.id === draft.providerId && usable(item)) ?? preferredProvider(providers, usable);
    const next: Widget = {
      ...draft,
      type,
      providerId: provider?.id ?? "unconfigured",
      query: capability !== widgetKind(draft) ? capability === "traces" ? "{}" : "up" : draft.query,
    };
    if (capability !== widgetKind(draft)) delete next.queryRef;
    if (!supportsAnnotationSource(type, definition.id)) delete next.annotationSource;
    if (type === "plugin") {
      next.pluginId = definition.id;
      next.dataKind = capability;
      next.config = definition.defaultConfig ? structuredClone(definition.defaultConfig) : undefined;
      next.options = definition.defaultOptions
        ? {
            ...definition.defaultOptions,
            ...tooltipPresentation(draft.options),
            ...(draft.options?.tooltipView
              ? { tooltipView: draft.options.tooltipView, ...(draft.options.showTooltip !== undefined ? { showTooltip: draft.options.showTooltip } : {}) }
              : {}),
          }
        : next.options;
      // An SLO summary takes its status from the objective, so bands carried over from another visualization would be ignored.
      if (definition.id === sloSummaryPluginId && next.options?.thresholds !== undefined) {
        next.options = { ...next.options };
        delete next.options.thresholds;
      }
    } else {
      delete next.pluginId;
      delete next.dataKind;
      delete next.config;
    }
    // A comparison is a stat option. Any other visualization drops it, so the widget still applies.
    if (type !== "stat" && next.options?.compare) {
      next.options = { ...next.options };
      delete next.options.compare;
    }
    // A baseline is a time-series option, and the same rule applies to it.
    if (type !== "timeseries" && next.options?.baseline) {
      next.options = { ...next.options };
      delete next.options.baseline;
    }
    setPendingVisualization(undefined);
    history.update(current => ({ ...current, draft: next,
      ...(type === "plugin" ? { pluginConfig: JSON.stringify(next.config ?? {}, null, 2) } : {}),
      ...(type !== "stat" && dimensions.h < 2 ? { size: { w: dimensions.w, h: 2 } } : {}),
    }));
    if ((tab === "tooltips" && !supportsTooltipSettings(next)) || (tab === "options" && next.type !== "plugin")) setTab("style");
  }
  const suggestedVisualizations = result
    ? suggestVisualizations(result, definitions, draft.type === "plugin" ? `plugin:${draft.pluginId}` : draft.type, widgetKind(draft))
    : [];
  const source = preview && !error ? preview : previewRevision.widget;
  const sourceText = sourceFormat === "yaml"
    ? stringifyYaml(source, { lineWidth: 0 })
    : JSON.stringify(source, null, 2);
  const identity = <>
      {stale && (
        <div className={styles.error} role="alert">
          This widget changed on the canvas. Reload its latest settings before
          continuing the preview.
          <GammaButton
            variant="secondary"
            onClick={() => {
              setBase(widget);
              history.reset(initialDraft);
              setPendingVisualization(undefined);
              setQueryDraftValid(true);
              setEditorRevision(revision => revision + 1);
            }}
          >
            Reload widget
          </GammaButton>
        </div>
      )}
      <label className={styles.field}>
        Title
        <GammaInput
          value={draft.title}
          onBlur={() => history.endGroup()}
          aria-invalid={draft.title.length === 0 || undefined}
          aria-describedby={draft.title.length === 0 ? errorId : undefined}
          maxLength={120}
          onChange={(event) =>
            setDraft({ ...draft, title: event.target.value }, "chart:title")
          }
        />
      </label>
      <label className={styles.field}>
        Visualization
        <GammaSelect
          aria-label="Visualization"
          searchable
          value={
            draft.type === "plugin" ? `plugin:${draft.pluginId}` : draft.type
          }
          onValueChange={(value) => chooseVisualization(value)}
          options={[
            ...definitions.map((definition) => ({
              value: visualizationValue(definition),
              label: definition.label,
              description: definition.description,
              ...(definition.type === "heatmap" ? { keywords: ["heatmap"] } : {}),
            })),
            // An unlisted plugin is absent from the list but still registered, so it keeps its own label.
            ...(draft.type === "plugin" && !definitions.some((definition) => definition.type === "plugin" && definition.id === draft.pluginId)
              ? [
                  {
                    value: `plugin:${draft.pluginId}`,
                    label: getWidgetDefinition(draft)?.label ?? `Unavailable plugin · ${draft.pluginId}`,
                    description: getWidgetDefinition(draft)?.description,
                  },
                ]
              : []),
          ]}
        />
      </label>
      {suggestedVisualizations.length > 0 && <div role="group" aria-label="Suggested for this data" className={styles.row}>
        <span className={styles.hint}>Suggested for this data</span>
        {suggestedVisualizations.map((value) => {
          const suggestion = definitions.find((definition) => visualizationValue(definition) === value);
          return suggestion && <GammaButton key={value} type="button" variant="quiet" size="sm" onClick={() => chooseVisualization(value)}>
            {suggestion.label}
          </GammaButton>;
        })}
      </div>}
      {pendingDefinition && <div className={styles.stack} role="status">
        {pendingQueryLoss && <p className={styles.hint}>{draft.queryRef
          ? "This visualization uses a different data kind. The saved query connection and its mappings will be removed, and the current query will be replaced with a new query."
          : "This visualization uses a different data kind. The current query will be replaced with a new query."}</p>}
        {pendingEventLoss && <p className={styles.hint}>This visualization cannot show the configured event query. To switch, the event query will be removed from this draft.</p>}
        <p className={styles.hint}>The dashboard is not saved until you save it.</p>
        <div className={styles.row}>
          <GammaButton variant="secondary" size="sm" onClick={() => chooseVisualization(pendingVisualization!, true)}>{pendingQueryLoss ? "Replace query and switch" : "Remove event query and switch"}</GammaButton>
          <GammaButton variant="quiet" size="sm" onClick={() => setPendingVisualization(undefined)}>Keep current visualization</GammaButton>
        </div>
      </div>}
      {draft.options?.tooltipView && !supportsTooltipView(draft.type, draft.pluginId) && (
        <div className={styles.stack} role="status">
          <p className={styles.hint}>The configured tooltip widget is inactive for this visualization. Switch back to a supported visualization to use it, or remove it from this draft.</p>
          <GammaButton variant="secondary" size="sm" onClick={() => {
            setDraft({ ...draft, options: { ...draft.options, tooltipView: undefined } });
            setTooltipPluginConfig("{}");
          }}>Remove inactive tooltip widget</GammaButton>
        </div>
      )}
  </>;
  const tabs = [
          {
            id: "query",
            title: "Question",
            content: (
              <QuestionTab
                draft={draft}
                setDraft={setDraft}
                onQueryOf={(query) => history.update(current => current.draft.query === query ? current : { ...current, draft: { ...current.draft, query } }, { group: "chart:query" })}
                library={library}
                linkedQuery={linkedQuery}
                compatible={compatible}
                sourceStatus={sourceStatus}
                starters={startersOffered ? starterChips : []}
                onStarter={applyStarter}
                pluginConfig={pluginConfig}
                setPluginConfig={setPluginConfig}
                editorRevision={editorRevision}
                onValidityChange={setQueryDraftValid}
                providers={providers}
                client={client}
                range={range}
                queryFetcher={queryFetcher}
              />
            ),
          },
          ...(draft.type === "plugin" ? [{
            id: "options",
            title: "Reading",
            content: (
              <PluginConfigEditor
                definition={getWidgetDefinition(draft)}
                value={pluginConfig}
                onChange={setPluginConfig}
                queryFields={queryFields}
                result={result}
                widgetUnit={draft.unit}
                onAcceptConversion={(_role, candidate) => {
                  if (candidate.conversion) {
                    setDraft({ ...draft, unit: candidate.conversion.toUnit });
                  }
                }}
              />
            ),
          }] : []),
          {
            id: "style",
            title: "Look",
            content: (
              <StyleEditor
                widget={draft}
                result={result}
                onChange={setDraft}
                onConfigureTooltips={() => {
                  setTab("tooltips");
                  editorRef.current
                    ?.querySelector<HTMLButtonElement>(
                      '[role="tab"][id$="-tab-tooltips"]',
                    )
                    ?.focus();
                }}
              />
            ),
          },
          ...(supportsTooltipSettings(draft)
            ? [
                {
                  id: "tooltips",
                  title: "When you point",
                  content: (
              <TooltipsTab
                draft={draft}
                setDraft={setDraft}
                providers={providers}
                client={client}
                queryFields={queryFields}
                pluginConfig={tooltipPluginConfig}
                onPluginConfigChange={setTooltipPluginConfig}
              />
                  ),
                },
              ]
            : []),
          {
            id: "layout",
            title: "Size and place",
            content: (
              <PlaceTab
                draft={draft}
                setDraft={setDraft}
                onFieldEnd={() => history.endGroup()}
                dimensions={dimensions}
                setSize={setSize}
                position={position}
                blockedMoves={blockedMoves}
                move={move}
                canvasMode={workspace.canvasMode}
              />
            ),
          },
          {
            id: "links",
            title: "Links",
            content: (
              <><SelectionEditor widget={draft} onChange={setDraft} queryFields={queryFields} /><DrilldownEditor
                widget={draft}
                dashboards={dashboards}
                queryFields={queryFields}
                onChange={setDraft}
              /></>
            ),
          },
          {
            id: "source",
            title: "Source",
            content: (
              <div className={styles.stack}>
                <p className={styles.hint}>Inspect the current widget, including unsaved preview changes.</p>
                {error && <p className={styles.notice}>Showing the last valid widget. Fix the draft to inspect its changes.</p>}
                <label className={styles.field}>
                  Format
                  <GammaSelect aria-label="Widget source format" value={sourceFormat} onValueChange={setSourceFormat}
                    options={[{ value: "json", label: "JSON" }, { value: "yaml", label: "YAML" }]} />
                </label>
                <label className={styles.field}>
                  Widget {sourceFormat.toUpperCase()}
                  <GammaTextarea aria-label={`Widget ${sourceFormat.toUpperCase()}`} className={`${styles.codeInput} ${styles.sourceInput}`} value={sourceText} readOnly rows={18} spellCheck={false} />
                </label>
              </div>
            ),
          },
        ];
  const settingsTabs = tabs.filter(item => item.id !== "query" && item.id !== "source")
    .sort((a, b) => ["style", "options", "tooltips", "links", "layout"].indexOf(a.id) - ["style", "options", "tooltips", "links", "layout"].indexOf(b.id));
  // Undo may restore a visualization without the currently selected settings.
  const settingsTab = settingsTabs.some(item => item.id === tab) ? tab : "style";
  const draftError = error && <pre id={errorId} className={styles.error} role="alert">{error}</pre>;
  return (
    <section ref={editorRef} className={`${styles.editor} ${styles.focusEditor}`} aria-label="Widget editor">
      <PageHead
        line={false}
        className={styles.focusHeader}
        title={draft.title || "Untitled chart"}
        say={
          <>
            <span role="status">{error ? "Draft needs attention" : dirty ? "Unapplied changes" : "Editing chart"}</span>
            <span> on {workspace.dashboardTitle}, {gridPlacement({ ...position, ...dimensions })}.{workspace.dashboardDirty ? " The dashboard has unsaved changes." : ""}</span>
          </>
        }
        actions={
          <>
            <GammaButton variant="quiet" size="sm" iconOnly onClick={onClose} aria-label="Back to dashboard" title="Back to dashboard">
              <ArrowLeft size={16} aria-hidden="true" />
            </GammaButton>
            <GammaButton className={styles.historyAction} variant="quiet" size="sm" iconOnly aria-label="Undo chart change" aria-keyshortcuts={ariaKeyshortcutsFor("undo")} title={hintFor("undo", applePlatform)} disabled={!history.canUndo} onClick={() => travel("undo")}><Undo2 size={16} /></GammaButton>
            <GammaButton className={styles.historyAction} variant="quiet" size="sm" iconOnly aria-label="Redo chart change" aria-keyshortcuts={ariaKeyshortcutsFor("redo")} title={hintFor("redo", applePlatform)} disabled={!history.canRedo} onClick={() => travel("redo")}><Redo2 size={16} /></GammaButton>
            <GammaActionMenu label="Chart actions" trigger={<MoreHorizontal size={18} aria-hidden="true" />} items={[
              { id: "duplicate", label: "Duplicate chart", icon: <Copy size={14} />, disabled: stale || !!error, onSelect: onDuplicate },
              { id: "apply-save", label: "Apply and save dashboard", icon: <Save size={14} />, disabled: applySaveDisabled, onSelect: () => apply({ save: true }) },
              { id: "remove", label: "Remove chart", icon: <Trash2 size={14} />, onSelect: onDelete },
            ]} />
            <GammaButton variant="quiet" size="sm" onClick={workspace.onDiscard}>Discard</GammaButton>
            {dirty ? (
              <GammaButton className={styles.applySaveAction} variant="secondary" size="sm" aria-keyshortcuts={ariaKeyshortcutsFor("applyAndSave")} title={hintFor("applyAndSave", applePlatform)} disabled={applySaveDisabled} onClick={() => apply({ save: true })}>Apply and save</GammaButton>
            ) : (
              <GammaButton className={styles.applySaveAction} variant="secondary" size="sm" aria-keyshortcuts={ariaKeyshortcutsFor("save")} title={hintFor("save", applePlatform)} disabled={!workspace.dashboardDirty || workspace.saveBusy} onClick={workspace.onSaveDashboard}>Save dashboard</GammaButton>
            )}
            <GammaButton variant="primary" size="sm" aria-keyshortcuts={ariaKeyshortcutsFor("apply")} title={hintFor("apply", applePlatform)} disabled={stale || !!error} onClick={() => apply()}>Apply changes</GammaButton>
          </>
        }
      />
      <nav className={styles.editorSections} aria-label="Chart editor sections">
        <GammaButton variant="quiet" size="sm" onClick={() => jumpTo(previewRef.current)}>Preview</GammaButton>
        <GammaButton variant="quiet" size="sm" onClick={() => jumpTo(queryRef.current)}>Question</GammaButton>
        <GammaButton variant="quiet" size="sm" onClick={() => jumpTo(settingsRef.current)}>Settings</GammaButton>
      </nav>
      <div className={styles.chartIdentity}>{identity}</div>
      <LineRule />
      <div className={styles.focusBody}>
        <section ref={previewRef} tabIndex={-1} className={styles.chartPreview} aria-label="Chart preview">
          <PreviewPane
            preview={workspace.preview}
            footprints={workspace.previewFootprints}
            status={error ? "Last valid chart" : "Live preview"}
          />
        </section>
        <section ref={queryRef} tabIndex={-1} className={styles.queryWorkspace} aria-label="Chart data">
          <GammaTabs variant="underline" label="Chart data" value={queryTab} onChange={setQueryTab} tabs={tabs.filter(item => item.id === "query" || item.id === "source")} />
        </section>
        <aside ref={settingsRef} tabIndex={-1} className={styles.chartSettings} aria-label="Chart settings">
          {draftError}
          <GammaTabs variant="underline" label="Widget settings" value={settingsTab} onChange={setTab} tabs={settingsTabs} />
          <p className={styles.focusSaveHint}>Apply changes to this chart on the dashboard. Save the dashboard to keep them.</p>
        </aside>
      </div>
    </section>
  );
}
