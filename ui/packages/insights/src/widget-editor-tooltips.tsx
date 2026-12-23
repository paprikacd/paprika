import { supportsTooltipView, type Provider, type Widget, type WidgetOptions } from "./schema";
import { capabilitiesOf, getWidgetDefinition } from "./widget-registry";
import type { InsightsClient } from "./client";
import { GammaSwitch } from "./gamma/switch";
import { GammaInput } from "./gamma/input";
import { GammaSelect } from "./gamma/select";
import { TooltipEditor } from "./tooltip-editor";
import "./lazy-style-boundary.css?editor";
import styles from "./editor.module.css";

export function tooltipPresentation(options?: WidgetOptions): Partial<WidgetOptions> {
  return {
    ...(options?.tooltipTitle !== undefined ? { tooltipTitle: options.tooltipTitle } : {}),
    ...(options?.tooltipValueLabel !== undefined ? { tooltipValueLabel: options.tooltipValueLabel } : {}),
    ...(options?.tooltipShowUnit !== undefined ? { tooltipShowUnit: options.tooltipShowUnit } : {}),
    ...(options?.tooltipDecimals !== undefined ? { tooltipDecimals: options.tooltipDecimals } : {}),
    ...(options?.tooltipPlacement !== undefined ? { tooltipPlacement: options.tooltipPlacement } : {}),
    ...(options?.tooltipOffset !== undefined ? { tooltipOffset: options.tooltipOffset } : {}),
    ...(options?.tooltipMaxWidth !== undefined ? { tooltipMaxWidth: options.tooltipMaxWidth } : {}),
    ...(options?.tooltipMaxHeight !== undefined ? { tooltipMaxHeight: options.tooltipMaxHeight } : {}),
  };
}

/** Tooltip settings also belong to renderers that do not support embedded tooltip widgets. */
export function supportsTooltipSettings(widget: Pick<Widget, "type" | "pluginId">): boolean {
  return widget.type !== "plugin" ||
    getWidgetDefinition(widget.type, widget.pluginId)?.styleControls?.includes("tooltips") === true;
}

/** Widgets whose observation inspector reads tooltipPlacement, tooltipOffset, tooltipMaxWidth and tooltipMaxHeight. */
function rendersInspectorPlacement(widget: Widget): boolean {
  return widget.type === "timeseries" || widget.type === "bar" || capabilitiesOf(widget).inspectorPlacement === true;
}

/** Where the observation inspector opens, and how large it may grow. Unset values keep the renderer's defaults. */
function TooltipPlacementEditor({ options, onChange }: {
  options: WidgetOptions;
  onChange: (options: Partial<WidgetOptions>) => void;
}) {
  const bounded = (label: string, field: "tooltipOffset" | "tooltipMaxWidth" | "tooltipMaxHeight", min: number, max: number) => (
    <label className={styles.field}>{label}
      <GammaInput type="number" min={min} max={max} step={1} aria-label={label} value={options[field] ?? ""} placeholder="Default"
        onChange={(event) => onChange({ [field]: event.target.value === "" ? undefined : Number(event.target.value) })} />
    </label>
  );
  return <fieldset className={styles.thresholds}>
    <legend>Inspector placement</legend>
    <p className={styles.hint}>Where the reading opens beside its point. The viewport still limits it, and values outside these ranges are refused.</p>
    <div className={styles.row}>
      <label className={styles.field}>Preferred side
        <GammaSelect aria-label="Inspector side" value={options.tooltipPlacement ?? "auto"}
          onValueChange={(value) => onChange({ tooltipPlacement: value === "auto" ? undefined : value as WidgetOptions["tooltipPlacement"] })}
          options={[{ value: "auto", label: "Automatic" }, { value: "top", label: "Above" }, { value: "right", label: "Right" }, { value: "bottom", label: "Below" }, { value: "left", label: "Left" }]} />
      </label>
      {bounded("Gap (px)", "tooltipOffset", 0, 40)}
      {bounded("Maximum width (px)", "tooltipMaxWidth", 220, 640)}
      {bounded("Maximum height (px)", "tooltipMaxHeight", 160, 800)}
    </div>
  </fieldset>;
}

function TooltipPresentationEditor({ options, onChange }: {
  options: WidgetOptions;
  onChange: (options: Partial<WidgetOptions>) => void;
}) {
  return <fieldset className={styles.thresholds}>
    <legend>Reading presentation</legend>
    <p className={styles.hint}>Friendly text for the reading. Original series identity, unit and sample values remain available in source details.</p>
    <label className={styles.field}>Tooltip heading
      <GammaInput value={options.tooltipTitle ?? ""} maxLength={120} placeholder="Widget title"
        onChange={(event) => onChange({ tooltipTitle: event.target.value || undefined })} />
    </label>
    <label className={styles.field}>Tooltip value label
      <GammaInput value={options.tooltipValueLabel ?? ""} maxLength={80} placeholder="Optional caption"
        onChange={(event) => onChange({ tooltipValueLabel: event.target.value || undefined })} />
    </label>
    <label className={styles.field}>Tooltip decimal places
      <GammaInput type="number" min={0} max={8} step={1} value={options.tooltipDecimals ?? ""} placeholder="Use widget precision"
        onChange={(event) => onChange({ tooltipDecimals: event.target.value === "" ? undefined : Number(event.target.value) })} />
    </label>
    <GammaSwitch label="Show unit in tooltip reading" checked={options.tooltipShowUnit !== false}
      onChange={(tooltipShowUnit) => onChange({ tooltipShowUnit })} />
  </fieldset>;
}

/** What the chart says when you point at it. */
export function TooltipsTab({ draft, setDraft, providers, client, queryFields, pluginConfig, onPluginConfigChange }: {
  draft: Widget;
  setDraft: (draft: Widget, group?: string) => void;
  providers: Provider[];
  client?: InsightsClient;
  queryFields?: import("./query-connections").QueryFields;
  pluginConfig: string;
  onPluginConfigChange: (config: string) => void;
}) {
  return (
    <div className={styles.stack}>
      <div className={styles.tooltipIntro}>
        <h3>Details on demand</h3>
        <p className={styles.hint}>
          {capabilitiesOf(draft).tooltipIntro !== undefined
            ? capabilitiesOf(draft).tooltipIntro
            : draft.type === "timeseries"
              ? "Inspect a chart point to see its value and time."
              : draft.type === "bar"
                ? "Inspect a bar to see its latest valid value."
                : draft.type === "table"
                  ? "Inspect a row to see its latest valid value and labels."
                  : draft.type === "stat"
                    ? "Inspect the sparkline to see recorded values and sample times."
                    : draft.type === "traces"
                      ? "Inspect a trace to see its duration and recorded attributes."
                      : draft.type === "plugin"
                        ? "Inspect a chart item to see its recorded values and labels."
                        : "Inspect a heatmap cell to see its value, status and labels."}
        </p>
      </div>
      <GammaSwitch
        label="Show tooltips"
        checked={draft.options?.showTooltip !== false}
        onChange={(showTooltip) =>
          setDraft({
            ...draft,
            options: { ...draft.options, showTooltip },
          })
        }
      />
      {draft.options?.showTooltip === false ? (
        <p className={styles.hint}>
          Turn on tooltips to customize their content. Your
          saved tooltip settings are kept.
        </p>
      ) : (
        <>
          <TooltipPresentationEditor
            options={draft.options ?? {}}
            onChange={(options) => setDraft({ ...draft, options: { ...draft.options, ...options } })}
          />
          {rendersInspectorPlacement(draft) && (
            <TooltipPlacementEditor
              options={draft.options ?? {}}
              onChange={(options) => setDraft({ ...draft, options: { ...draft.options, ...options } })}
            />
          )}
          {supportsTooltipView(draft.type, draft.pluginId) && (
            <>
              <label className={styles.field}>
                Details decimal places
                <GammaInput
                  type="number"
                  min={0}
                  max={8}
                  step={1}
                  value={draft.options?.decimals ?? ""}
                  placeholder="Auto"
                  onChange={(event) => setDraft({
                    ...draft,
                    options: { ...draft.options, decimals: event.target.value === "" ? undefined : Number(event.target.value) },
                  })}
                />
              </label>
              <p className={styles.hint}>
                Also sets the widget’s value precision. Query bindings
                and inspected source data keep their original values.
              </p>
              <TooltipEditor
                view={draft.options?.tooltipView}
                hostType={draft.type}
                providers={providers}
                client={client}
                parentProviderId={draft.providerId}
                parentColor={draft.color}
                parentFields={queryFields}
                parentQueryRef={draft.queryRef}
                onChange={(tooltipView) =>
                  setDraft({
                    ...draft,
                    options: { ...draft.options, tooltipView },
                  })
                }
                pluginConfig={pluginConfig}
                onPluginConfigChange={onPluginConfigChange}
              />
            </>
          )}
        </>
      )}
    </div>
  );
}
