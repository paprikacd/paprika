import { changeQueryEditor, readQueryEditor } from "./query-code-editor.test-utils";
import { useState } from "react";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { parse as parseYaml } from "yaml";
import { fireEvent, render, screen, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { WidgetEditor } from "./widget-editor";
import { SavedQueryLibraryProvider } from "./saved-query-context";
import { registerWidgetPlugin } from "./widget-registry";
import { registerDefaultWidgetPlugins } from "./plugins/threshold-gauge";
import { registerSloSummaryPlugin, SLO_DEFAULT_CONFIG } from "./plugins/slo-summary";
import { compileSloQuery } from "./slo";
import type { Dashboard, Provider, Widget, SavedQuery } from "./schema";
import { editorProps, providers, widget } from "./widget-editor.test-utils";

function choose(label: string, option: RegExp | string) {
  const trigger = screen.getByRole("combobox", { name: label });
  fireEvent.click(trigger);
  fireEvent.click(screen.getByRole("option", { name: option }));
  expect(trigger).toHaveFocus();
  expect(trigger).toHaveAttribute("aria-expanded", "false");
}

describe("widget inspector", () => {
  it("keeps a visible settings tab when undo changes the visualization", () => {
    registerDefaultWidgetPlugins();
    render(<WidgetEditor {...editorProps()} onPreview={vi.fn()} />);
    choose("Visualization", /^Threshold gauge/);
    fireEvent.click(screen.getByRole("tab", { name: "Reading" }));
    fireEvent.click(screen.getByRole("button", { name: "Undo chart change" }));
    expect(screen.queryByRole("tab", { name: "Reading" })).not.toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "Look" })).toHaveAttribute("aria-selected", "true");
    expect(screen.getByRole("button", { name: "Clean line" })).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Redo chart change" }));
    expect(screen.getByRole("tab", { name: "Reading" })).toHaveAttribute("aria-selected", "true");
    expect(screen.getByLabelText("Meter label")).toBeVisible();
  });
  it("undoes a burst of chart title typing in one step", () => {
    render(<WidgetEditor {...editorProps()} onPreview={vi.fn()} />);
    const original = (screen.getByLabelText("Title") as HTMLInputElement).value;
    fireEvent.change(screen.getByLabelText("Title"), { target: { value: `${original} a` } });
    fireEvent.change(screen.getByLabelText("Title"), { target: { value: `${original} ab` } });
    fireEvent.change(screen.getByLabelText("Title"), { target: { value: `${original} abc` } });
    fireEvent.click(screen.getByRole("button", { name: "Undo chart change" }));
    expect(screen.getByLabelText("Title")).toHaveValue(original);
    expect(screen.getByRole("button", { name: "Undo chart change" })).toBeDisabled();
  });
  it("undoes a burst of chart description typing in one step", () => {
    render(<WidgetEditor {...editorProps()} onPreview={vi.fn()} />);
    fireEvent.click(screen.getByRole("tab", { name: "Size and place" }));
    const description = () => screen.getByLabelText("Description");
    const original = (description() as HTMLInputElement).value;
    fireEvent.change(description(), { target: { value: `${original}a` } });
    fireEvent.change(description(), { target: { value: `${original}ab` } });
    fireEvent.change(description(), { target: { value: `${original}abc` } });
    fireEvent.click(screen.getByRole("button", { name: "Undo chart change" }));
    expect(description()).toHaveValue(original);
    expect(screen.getByRole("button", { name: "Undo chart change" })).toBeDisabled();
  });
  it("undoes a burst of query text edits in one step", () => {
    render(<WidgetEditor {...editorProps()} onPreview={vi.fn()} />);
    const query = () => screen.getByRole("textbox", { name: "PromQL query" });
    const original = readQueryEditor(query());
    changeQueryEditor(query(), `${original} `);
    changeQueryEditor(query(), `${original} or`);
    changeQueryEditor(query(), `${original} or vector(0)`);
    fireEvent.click(screen.getByRole("button", { name: "Undo chart change" }));
    expect(readQueryEditor(query())).toBe(original);
    expect(screen.getByRole("button", { name: "Undo chart change" })).toBeDisabled();
  });
  it("stages layout moves with the chart and restores them through local undo", () => {
    const callbacks = editorProps(), onPreview = vi.fn();
    const below = { ...widget, id: "below", title: "Below", layout: { ...widget.layout, y: 4 } };
    render(<WidgetEditor {...callbacks} onPreview={onPreview}
      workspace={{ preview: null, dashboardTitle: "Operations", dashboardDirty: false, saveBusy: false, onSaveDashboard: vi.fn(), onDiscard: vi.fn(), widgets: [widget, below] }} />);
    fireEvent.click(screen.getByRole("tab", { name: "Size and place" }));
    fireEvent.click(screen.getByRole("button", { name: "Move widget down" }));
    expect(onPreview).toHaveBeenLastCalledWith(expect.objectContaining({ layout: expect.objectContaining({ y: 4 }) }));
    expect(callbacks.onApply).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "Undo chart change" }));
    expect(onPreview).toHaveBeenLastCalledWith(expect.objectContaining({ layout: expect.objectContaining({ y: 0 }) }));
    fireEvent.click(screen.getByRole("button", { name: "Redo chart change" }));
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    expect(callbacks.onApply).toHaveBeenCalledWith(expect.objectContaining({ layout: expect.objectContaining({ y: 4 }) }),
      expect.arrayContaining([expect.objectContaining({ i: "below", y: 0 })]));
  });
  it("Apply and save hands the save request to onApply only while the chart draft is dirty", () => {
    const callbacks = editorProps(), onSaveDashboard = vi.fn();
    const workspace = { preview: null, dashboardTitle: "Operations", dashboardDirty: true, saveBusy: false, onSaveDashboard, onDiscard: vi.fn(), widgets: [widget] };
    const { unmount } = render(<WidgetEditor {...callbacks} workspace={workspace} />);
    fireEvent.change(screen.getByLabelText("Title"), { target: { value: "Saved chart" } });
    fireEvent.click(screen.getByRole("button", { name: "Apply and save" }));
    expect(callbacks.onApply).toHaveBeenLastCalledWith(expect.objectContaining({ title: "Saved chart" }), undefined, { save: true });
    expect(onSaveDashboard).not.toHaveBeenCalled();
    unmount();
  });
  it("offers Save dashboard, not Apply and save, when the chart draft is clean", () => {
    const callbacks = editorProps(), onSaveDashboard = vi.fn();
    render(<WidgetEditor {...callbacks}
      workspace={{ preview: null, dashboardTitle: "Operations", dashboardDirty: true, saveBusy: false, onSaveDashboard, onDiscard: vi.fn(), widgets: [widget] }} />);
    expect(screen.queryByRole("button", { name: "Apply and save" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Save dashboard" }));
    expect(onSaveDashboard).toHaveBeenCalledOnce();
    expect(callbacks.onApply).not.toHaveBeenCalled();
  });
  it("disables Save dashboard when the dashboard has nothing to save, and marks an unsaved dashboard in the identity line", () => {
    const callbacks = editorProps();
    const { unmount } = render(<WidgetEditor {...callbacks}
      workspace={{ preview: null, dashboardTitle: "Operations", dashboardDirty: false, saveBusy: false, onSaveDashboard: vi.fn(), onDiscard: vi.fn(), widgets: [widget] }} />);
    expect(screen.getByRole("button", { name: "Save dashboard" })).toBeDisabled();
    expect(screen.getByText(/on Operations, row 1, columns/)).not.toHaveTextContent("unsaved changes");
    unmount();
    render(<WidgetEditor {...callbacks}
      workspace={{ preview: null, dashboardTitle: "Operations", dashboardDirty: true, saveBusy: false, onSaveDashboard: vi.fn(), onDiscard: vi.fn(), widgets: [widget] }} />);
    expect(screen.getByText(/on Operations, .*The dashboard has unsaved changes\./)).toBeInTheDocument();
  });
  it("says in Size and place that positions refer to the wide grid on screens below wide", () => {
    const callbacks = editorProps();
    const base = { preview: null, dashboardTitle: "Operations", dashboardDirty: false, saveBusy: false, onSaveDashboard: vi.fn(), onDiscard: vi.fn(), widgets: [widget] };
    const { unmount } = render(<WidgetEditor {...callbacks} workspace={{ ...base, canvasMode: "compact" }} />);
    fireEvent.click(screen.getByRole("tab", { name: "Size and place" }));
    expect(screen.getByText("Positions refer to the wide layout. On this screen widgets follow reading order.")).toBeInTheDocument();
    unmount();
    render(<WidgetEditor {...callbacks} workspace={{ ...base, canvasMode: "wide" }} />);
    fireEvent.click(screen.getByRole("tab", { name: "Size and place" }));
    expect(screen.queryByText(/Positions refer to the wide layout/)).not.toBeInTheDocument();
  });
  it("stages focused edits, keeps the last valid preview, and applies only on request", () => {
    const callbacks = editorProps(), onPreview = vi.fn(), onDirtyChange = vi.fn(), discard = vi.fn();
    render(<WidgetEditor {...callbacks} onPreview={onPreview} onDirtyChange={onDirtyChange}
      workspace={{ preview: <div>Canonical chart preview</div>, dashboardTitle: "Operations", dashboardDirty: false, saveBusy: false, onSaveDashboard: vi.fn(), onDiscard: discard, widgets: [widget] }} />);
    expect(screen.getByRole("region", { name: "Chart preview" })).toHaveTextContent("Canonical chart preview");
    // Edits to one field less than a second apart share an undo step, so the pause between them is explicit.
    const clock = vi.spyOn(Date, "now").mockReturnValue(1_000);
    fireEvent.change(screen.getByLabelText("Title"), { target: { value: "Staged chart" } });
    expect(onPreview).toHaveBeenLastCalledWith(expect.objectContaining({ title: "Staged chart" }));
    expect(callbacks.onApply).not.toHaveBeenCalled();
    expect(onDirtyChange).toHaveBeenLastCalledWith(true);
    clock.mockReturnValue(3_000);
    fireEvent.change(screen.getByLabelText("Title"), { target: { value: "" } });
    clock.mockRestore();
    expect(screen.getByRole("button", { name: "Apply changes" })).toBeDisabled();
    expect(onPreview).toHaveBeenLastCalledWith(expect.objectContaining({ title: "Staged chart" }));
    fireEvent.click(screen.getByRole("tab", { name: "Source" }));
    expect(JSON.parse((screen.getByRole("textbox", { name: "Widget JSON" }) as HTMLTextAreaElement).value).title).toBe("Staged chart");
    fireEvent.click(screen.getByRole("button", { name: "Undo chart change" }));
    expect(screen.getByLabelText("Title")).toHaveValue("Staged chart");
    expect(screen.getByRole("button", { name: "Apply changes" })).toBeEnabled();
    fireEvent.click(screen.getByRole("button", { name: "Undo chart change" }));
    expect(screen.getByLabelText("Title")).toHaveValue("Requests");
    expect(onDirtyChange).toHaveBeenLastCalledWith(false);
    fireEvent.click(screen.getByRole("button", { name: "Redo chart change" }));
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    expect(callbacks.onApply).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ title: "Staged chart" }));
    fireEvent.click(screen.getByRole("button", { name: "Discard" }));
    expect(discard).toHaveBeenCalledOnce();
    expect(callbacks.onApply).toHaveBeenCalledTimes(1);
  });

  it.each(["Clean line", "Soft area", "Compare"])("previews %s while retaining source, analytical settings and metric colours", name => {
    const callbacks = editorProps();
    const source: Widget = { ...widget, color: "#7c58ad", options: { min: 10, max: 250, curve: "step", decimals: 3, timeAxis: "calendar", thresholds: [{ value: 180, color: "#bb5037" }], seriesColors: [{ label: "quantile", value: "p95", color: "#7c58ad" }] } };
    render(<WidgetEditor {...callbacks} widget={source} />);
    fireEvent.click(screen.getByRole("tab", { name: "Look" }));
    fireEvent.click(screen.getByRole("button", { name }));
    const changed = callbacks.onApply.mock.lastCall![0] as Widget;
    expect(changed).toMatchObject(source);
    expect(changed.options).toMatchObject({ display: name === "Soft area" ? "area" : "line", gridX: name === "Compare", showLegend: true });
    expect(screen.getByRole("button", { name })).toHaveAttribute("aria-pressed", "true");
    fireEvent.change(screen.getByLabelText("Line width", { exact: true }), { target: { value: "3" } });
    expect(screen.getByRole("button", { name })).toHaveAttribute("aria-pressed", "false");
    expect(callbacks.onApply.mock.lastCall![0].options?.lineWidth).toBe(3);
  });
  it("offers threshold guides for time series in the style editor", () => {
    const callbacks = editorProps();
    render(<WidgetEditor {...callbacks} />);
    fireEvent.click(screen.getByRole("tab", { name: "Look" }));
    expect(screen.getByRole("group", { name: "Value thresholds" })).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Add threshold" }));
    expect(callbacks.onApply).toHaveBeenLastCalledWith(expect.objectContaining({options: expect.objectContaining({thresholds:[{value:0,status:"ok"}]})}));
  });
  it("previews title, style and dimensions without Apply and inspects the same unsaved JSON/YAML", () => {
    const callbacks = editorProps();
    let working = widget;
    function Host() {
      const [value, setValue] = useState(widget);
      working = value;
      return <WidgetEditor {...callbacks} widget={value} onApply={next => { callbacks.onApply(next); setValue(next); }} />;
    }
    render(<Host />);
    fireEvent.change(screen.getByLabelText("Title"), { target: { value: "Unsaved preview" } });
    expect(working.title).toBe("Unsaved preview");
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "Look" }));
    fireEvent.click(screen.getByRole("switch", { name: "Show legend" }));
    expect(working.options?.showLegend).toBe(false);
    fireEvent.click(screen.getByRole("tab", { name: "Size and place" }));
    choose("Width", "8 columns");
    expect(working.layout.w).toBe(8);
    fireEvent.click(screen.getByRole("tab", { name: "Source" }));
    const json = screen.getByRole("textbox", { name: "Widget JSON" });
    expect(json).toHaveAttribute("readonly");
    expect(JSON.parse((json as HTMLTextAreaElement).value)).toEqual(working);
    choose("Widget source format", "YAML");
    expect(parseYaml((screen.getByRole("textbox", { name: "Widget YAML" }) as HTMLTextAreaElement).value)).toEqual(working);
    expect(screen.getByRole("button", { name: "Apply changes" })).toBeEnabled();
  });

  it("keeps the last valid preview while invalid plugin JSON blocks saving and recovers immediately", () => {
    registerDefaultWidgetPlugins();
    const callbacks = editorProps(), validity = vi.fn();
    let working: Widget = { ...widget, type: "plugin", pluginId: "threshold-gauge", dataKind: "metrics", config: {} };
    function Host() {
      const [value, setValue] = useState(working);
      working = value;
      return <WidgetEditor {...callbacks} widget={value} onDraftValidityChange={validity} onApply={setValue} />;
    }
    render(<Host />);
    fireEvent.click(screen.getByRole("tab", { name: "Reading" }));
    const field = screen.getByRole("textbox", { name: "Plugin configuration" });
    fireEvent.change(field, { target: { value: '{"label":' } });
    expect(validity).toHaveBeenLastCalledWith(false);
    expect(working.config).toEqual({});
    fireEvent.click(screen.getByRole("tab", { name: "Source" }));
    expect(screen.getByText(/Showing the last valid widget/)).toBeVisible();
    expect(JSON.parse((screen.getByRole("textbox", { name: "Widget JSON" }) as HTMLTextAreaElement).value).config).toEqual({});
    fireEvent.click(screen.getByRole("tab", { name: "Reading" }));
    fireEvent.change(field, { target: { value: '{"label":"Preview gauge"}' } });
    expect(validity).toHaveBeenLastCalledWith(true);
    expect(working.config).toEqual({ label: "Preview gauge" });
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("applies an optional sparkline for a single value and resets it with appearance", () => {
    const callbacks = editorProps();
    render(<WidgetEditor {...callbacks} widget={{ ...widget, type: "stat" }} />);
    fireEvent.click(screen.getByRole("tab", { name: "Look" }));
    const toggle = screen.getByRole("switch", { name: "Show sparkline" });
    expect(toggle).not.toBeChecked();
    fireEvent.click(toggle);
    choose("Sparkline placement", "Beside value");
    choose("Stat icon", "Network");
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    expect(callbacks.onApply).toHaveBeenLastCalledWith(expect.objectContaining({ options: expect.objectContaining({ showSparkline: true, sparklinePlacement: "side", statIcon: "network" }) }));
    fireEvent.click(screen.getByRole("button", { name: "Reset appearance" }));
    expect(toggle).not.toBeChecked();
  });
  it("offers a comparison with an earlier window only on stats, and saves its direction as better or worse", () => {
    const callbacks = editorProps();
    const { unmount } = render(<WidgetEditor {...callbacks} widget={{ ...widget, type: "timeseries" }} />);
    fireEvent.click(screen.getByRole("tab", { name: "Look" }));
    expect(screen.queryByRole("combobox", { name: "Compare with" })).not.toBeInTheDocument();
    unmount();
    render(<WidgetEditor {...callbacks} widget={{ ...widget, type: "stat" }} />);
    fireEvent.click(screen.getByRole("tab", { name: "Look" }));
    choose("Compare with", "1 day earlier");
    choose("Higher is", "Worse");
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    expect(callbacks.onApply).toHaveBeenLastCalledWith(expect.objectContaining({ options: expect.objectContaining({ compare: { window: "1d", good: "down" } }) }));
    choose("Compare with", "Off");
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    expect(callbacks.onApply).toHaveBeenLastCalledWith(expect.objectContaining({ options: expect.not.objectContaining({ compare: expect.anything() }) }));
  });
  it("drops a stat's comparison when the visualization changes, so the change still applies", () => {
    const callbacks = editorProps();
    render(<WidgetEditor {...callbacks} widget={{ ...widget, type: "stat", options: { compare: { window: "1d" } } }} />);
    choose("Visualization", /^Time series/);
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    const applied = callbacks.onApply.mock.calls.at(-1)![0];
    expect(applied.type).toBe("timeseries");
    expect(applied.options?.compare).toBeUndefined();
  });
  it("does not invent bar bounds: it focuses the minimum and explains what is missing in plain words", () => {
    const callbacks = editorProps();
    render(<WidgetEditor {...callbacks} widget={{ ...widget, type: "stat" }} />);
    fireEvent.click(screen.getByRole("tab", { name: "Look" }));
    fireEvent.click(screen.getByRole("switch", { name: /^Show value bar/ }));
    const minimum = screen.getByLabelText("Bar minimum") as HTMLInputElement;
    const maximum = screen.getByLabelText("Bar maximum") as HTMLInputElement;
    expect(minimum).toHaveFocus();
    expect(minimum.value).toBe("");
    expect(maximum.value).toBe("");
    expect(minimum).not.toHaveAttribute("placeholder", "Auto");
    expect(maximum).not.toHaveAttribute("placeholder", "Auto");
    for (const input of [minimum, maximum]) {
      expect(input).toBeRequired();
      expect(input).toHaveAttribute("aria-invalid", "true");
    }
    expect(minimum).toHaveAccessibleDescription("Enter the minimum for the bar.");
    expect(maximum).toHaveAccessibleDescription("Enter the maximum for the bar.");
    expect(screen.getAllByRole("alert").some(alert => alert.textContent?.includes("A stat bar requires explicit minimum and maximum values"))).toBe(true);
    expect(screen.getAllByRole("alert").every(alert => !alert.textContent?.includes("options."))).toBe(true);
    expect(screen.getByRole("button", { name: "Apply changes" })).toBeDisabled();
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    expect(callbacks.onApply).not.toHaveBeenCalled();
    fireEvent.change(minimum, { target: { value: "0" } });
    fireEvent.change(maximum, { target: { value: "100" } });
    expect(minimum).not.toBeInvalid();
    expect(maximum).not.toHaveAttribute("aria-invalid");
    expect(screen.queryAllByRole("alert").some(alert => alert.textContent?.includes("explicit minimum"))).toBe(false);
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    expect(callbacks.onApply).toHaveBeenLastCalledWith(expect.objectContaining({ options: expect.objectContaining({ showStatBar: true, min: 0, max: 100 }) }));
  });

  it("focuses the maximum when only the maximum is missing", () => {
    render(<WidgetEditor {...editorProps()} widget={{ ...widget, type: "stat", options: { min: 5 } }} />);
    fireEvent.click(screen.getByRole("tab", { name: "Look" }));
    fireEvent.click(screen.getByRole("switch", { name: /^Show value bar/ }));
    expect(screen.getByLabelText("Bar maximum")).toHaveFocus();
    expect(screen.getByLabelText("Bar minimum")).toHaveValue(5);
    expect(screen.getByLabelText("Bar minimum")).not.toBeRequired();
  });

  it("keeps focus on the switch when bounds already exist, and switching the bar off yields a valid draft", () => {
    const callbacks = editorProps();
    render(<WidgetEditor {...callbacks} widget={{ ...widget, type: "stat", options: { showStatBar: true, min: 0, max: 10 } }} />);
    fireEvent.click(screen.getByRole("tab", { name: "Look" }));
    const toggle = screen.getByRole("switch", { name: /^Show value bar/ });
    toggle.focus();
    fireEvent.click(toggle);
    expect(toggle).toHaveFocus();
    expect(screen.queryByRole("switch", { name: /^Show value bar/ })).not.toBeChecked();
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    expect(callbacks.onApply).toHaveBeenLastCalledWith(expect.objectContaining({ options: expect.objectContaining({ showStatBar: false }) }));
  });

  it("configures an explicit single-value bar scale", () => {
    const callbacks = editorProps();
    render(<WidgetEditor {...callbacks} widget={{ ...widget, type: "stat" }} />);
    fireEvent.click(screen.getByRole("tab", { name: "Look" }));
    fireEvent.click(screen.getByRole("switch", { name: /^Show value bar/ }));
    fireEvent.change(screen.getByLabelText("Bar minimum"), { target: { value: "10" } });
    fireEvent.change(screen.getByLabelText("Bar maximum"), { target: { value: "200" } });
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    expect(callbacks.onApply).toHaveBeenLastCalledWith(expect.objectContaining({ options: expect.objectContaining({ showStatBar: true, min: 10, max: 200 }) }));
  });

  it("offers one-row stats and grows them when changing to a chart", () => {
    const callbacks = editorProps();
    let working: Widget = { ...widget, type: "stat", layout: { ...widget.layout, h: 1 } };
    function Host() {
      const [value, setValue] = useState(working);
      working = value;
      return <WidgetEditor {...callbacks} widget={value} onApply={setValue} />;
    }
    render(<Host />);
    fireEvent.click(screen.getByRole("tab", { name: "Size and place" }));
    expect(screen.getByRole("combobox", { name: "Height" })).toHaveTextContent("1 row");
    choose("Visualization", /^Time series/);
    expect(screen.getByRole("combobox", { name: "Height" })).toHaveTextContent("2 rows");
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    expect(working.type).toBe("timeseries");
    expect(working.layout.h).toBe(2);
  });

  it("links a saved query with dashboard mappings and restores the custom draft explicitly", () => {
    const callbacks = editorProps();
    const saved: SavedQuery = {
      schemaVersion: 1,
      id: "shared",
      name: "Shared requests",
      providerId: "staging",
      kind: "metrics",
      query: "up{env={{environment}}}",
      parameters: [{ name: "environment", type: "string" }],
    };
    render(
      <SavedQueryLibraryProvider
        queries={[saved]}
        variables={[{ name: "environment", label: "Environment" }]}
        values={{ environment: "prod" }}
      >
        <WidgetEditor {...callbacks} />
      </SavedQueryLibraryProvider>,
    );
    choose("Widget query source", "Saved query");
    choose("Saved query", /^Shared requests/);
    expect(screen.getByLabelText("Saved query template")).toHaveAttribute(
      "readonly",
    );
    choose("Value for environment from", "Dashboard variable");
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    expect(callbacks.onApply).toHaveBeenLastCalledWith(
      expect.objectContaining({
        providerId: "staging",
        query: "up",
        queryRef: {
          id: "shared",
          bindings: [
            {
              parameter: "environment",
              source: "variable",
              variable: "environment",
            },
          ],
        },
      }),
    );
    fireEvent.click(screen.getByRole("button", { name: "Use custom query" }));
    expect(readQueryEditor(screen.getByRole("textbox", { name: /PromQL query/ }))).toBe(
      "up",
    );
  });
  it("does not apply an unavailable saved reference or silently substitute its retained custom query", () => {
    const callbacks = editorProps();
    render(
      <WidgetEditor
        {...callbacks}
        widget={{ ...widget, queryRef: { id: "missing" } }}
      />,
    );
    expect(
      screen.getByRole("combobox", { name: "Saved query" }),
    ).toHaveTextContent("Unavailable saved query");
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    expect(screen.getByRole("alert")).toHaveTextContent(/unavailable/);
    expect(callbacks.onApply).not.toHaveBeenCalled();
  });

  it.each(["heatmap", "timeseries", "bar", "table"] as const)(
    "makes tooltip setup discoverable for %s and preserves the configured widget",
    (type) => {
      const callbacks = editorProps();
      render(<WidgetEditor {...callbacks} widget={{ ...widget, type }} />);
      const tooltipTab = screen.getByRole("tab", { name: "When you point" });
      fireEvent.click(screen.getByRole("tab", { name: "Look" }));
      fireEvent.click(
        screen.getByRole("button", { name: "Configure tooltips" }),
      );
      expect(tooltipTab).toHaveFocus();
      expect(tooltipTab).toHaveAttribute("aria-selected", "true");
      expect(
        screen.getByRole("switch", { name: "Show tooltips" }),
      ).toBeChecked();
      fireEvent.click(
        screen.getByRole("button", { name: "Add tooltip widget" }),
      );
      choose("Tooltip visualization", "Single value");
      fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
      expect(callbacks.onApply).toHaveBeenCalledWith(
        expect.objectContaining({
          type,
          options: { tooltipView: { type: "stat" } },
        }),
      );
    },
  );

  it("keeps Tooltips selected when switching to a reading-only inspector", () => {
    render(<WidgetEditor {...editorProps()} />);
    fireEvent.click(screen.getByRole("tab", { name: "When you point" }));
    choose("Visualization", /^Single value/);
    expect(
      screen.queryByRole("button", { name: "Add tooltip widget" }),
    ).not.toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "When you point" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(screen.getByRole("switch", { name: "Show tooltips" })).toBeVisible();
    expect(screen.getByLabelText("Tooltip heading")).toBeVisible();
    expect(screen.queryByRole("combobox", { name: "Inspector side" })).not.toBeInTheDocument();
  });

  it("offers trace visibility in Tooltips without embedded widgets or placement controls", () => {
    const callbacks = editorProps();
    render(<WidgetEditor {...callbacks} widget={{ ...widget, type: "traces", providerId: "tempo", query: "{}" }} />);
    fireEvent.click(screen.getByRole("tab", { name: "Look" }));
    fireEvent.click(screen.getByRole("button", { name: "Configure tooltips" }));
    expect(screen.getByRole("tab", { name: "When you point" })).toHaveFocus();
    expect(screen.queryByRole("button", { name: "Add tooltip widget" })).not.toBeInTheDocument();
    expect(screen.queryByRole("combobox", { name: "Inspector side" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("switch", { name: "Show tooltips" }));
    expect(callbacks.onApply).toHaveBeenLastCalledWith(expect.objectContaining({ type: "traces", providerId: "tempo", query: "{}", options: { showTooltip: false } }));
  });

  it("returns to Style if the next plugin does not declare tooltip support", () => {
    const dispose = registerWidgetPlugin({ id: "no-inspector", label: "No inspector", description: "Test", dataKind: "metrics", render: () => null });
    try {
      render(<WidgetEditor {...editorProps()} />);
      fireEvent.click(screen.getByRole("tab", { name: "When you point" }));
      choose("Visualization", /^No inspector/);
      expect(screen.queryByRole("tab", { name: "When you point" })).not.toBeInTheDocument();
      expect(screen.getByRole("tab", { name: "Look" })).toHaveAttribute("aria-selected", "true");
    } finally {
      dispose();
    }
  });

  it("requires an explicit choice before a visualization change removes an event query", () => {
    const callbacks = editorProps();
    const eventSource = { queryRef: { id: "events" }, timestampColumn: "date", labelColumn: "label" };
    render(<WidgetEditor {...callbacks} widget={{ ...widget, annotationSource: eventSource }} />);
    choose("Visualization", /^Bar chart/);
    expect(screen.getByRole("combobox", { name: "Visualization" })).toHaveTextContent("Time series");
    expect(screen.getByText(/event query.*removed from this draft/i)).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Keep current visualization" }));
    expect(screen.queryByRole("button", { name: "Remove event query and switch" })).not.toBeInTheDocument();
    expect(callbacks.onApply).not.toHaveBeenCalled();
    choose("Visualization", /^Bar chart/);
    fireEvent.click(screen.getByRole("button", { name: "Remove event query and switch" }));
    expect(screen.getByRole("combobox", { name: "Visualization" })).toHaveTextContent("Bar chart");
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    expect(callbacks.onApply).toHaveBeenLastCalledWith(expect.objectContaining({ type: "bar" }));
    expect(callbacks.onApply.mock.calls.at(-1)![0].annotationSource).toBeUndefined();
  });

  it("keeps a configured tooltip when switching to a plugin with defaults, and makes its inactive state removable", () => {
    registerDefaultWidgetPlugins();
    const callbacks = editorProps();
    render(<WidgetEditor {...callbacks} widget={{ ...widget, options: { tooltipView: { type: "stat" }, showTooltip: false } }} />);
    choose("Visualization", /^SLO objective/);
    expect(screen.getByText(/tooltip widget is inactive/i)).toBeVisible();
    expect(screen.getByRole("button", { name: "Remove inactive tooltip widget" })).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    expect(callbacks.onApply).toHaveBeenLastCalledWith(expect.objectContaining({ options: expect.objectContaining({ tooltipView: { type: "stat" }, showTooltip: false }) }));
    choose("Visualization", /^Time series/);
    fireEvent.click(screen.getByRole("tab", { name: "When you point" }));
    expect(screen.getByRole("switch", { name: "Show tooltips" })).not.toBeChecked();
    fireEvent.click(screen.getByRole("switch", { name: "Show tooltips" }));
    expect(screen.getByRole("button", { name: "Remove tooltip widget" })).toBeVisible();
    choose("Visualization", /^SLO objective/);
    fireEvent.click(screen.getByRole("button", { name: "Remove inactive tooltip widget" }));
    expect(screen.queryByText(/tooltip widget is inactive/i)).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    expect(callbacks.onApply.mock.calls.at(-1)![0].options?.tooltipView).toBeUndefined();
  });

  it("offers query-backed tooltips for geographic hexes without implying recorded history", () => {
    registerDefaultWidgetPlugins();
    render(<WidgetEditor {...editorProps()} widget={{ ...widget, type: "plugin", pluginId: "geo-heatmap", dataKind: "records", config: { mode: "map" } }} />);
    fireEvent.click(screen.getByRole("tab", { name: "When you point" }));
    expect(screen.getByText(/hex has no history or timestamp/i)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Add tooltip widget" }));
    expect(screen.getByRole("combobox", { name: "Tooltip data source" })).toHaveTextContent("Provider query");
    fireEvent.click(screen.getByRole("combobox", { name: "Tooltip data source" }));
    expect(screen.getByRole("option", { name: "Hovered series" })).toHaveAttribute("aria-disabled", "true");
    fireEvent.keyDown(screen.getByRole("combobox", { name: "Tooltip data source" }), { key: "Escape" });
    choose("Tooltip visualization", "Records table");
    expect(screen.getByText(/bounded to 10 rows, not only the selected hex/i)).toBeInTheDocument();
    choose("Tooltip data source", "All existing widget records");
    expect(screen.getByRole("combobox", { name: "Tooltip data source" })).toHaveTextContent("All existing widget records");
  });

  it("validates numeric tooltip placeholders as numbers and keeps bindings typed on Apply", () => {
    const callbacks = editorProps();
    const view = render(
      <WidgetEditor
        {...callbacks}
        widget={{
          ...widget,
          options: {
            tooltipView: {
              type: "bar",
              source: {
                type: "query",
                providerId: "production",
                query: "up @ {{time}} > {{value}}",
                bindings: [
                  { variable: "time", field: "timestamp" },
                  { variable: "value", field: "value" },
                ],
              },
            },
          },
        }}
      />,
    );
    fireEvent.click(screen.getByRole("tab", { name: "When you point" }));
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    expect(callbacks.onApply).toHaveBeenCalledWith(
      expect.objectContaining({
        options: {
          tooltipView: {
            type: "bar",
            source: {
              type: "query",
              providerId: "production",
              query: "up @ {{time}} > {{value}}",
              bindings: [
                { variable: "time", field: "timestamp" },
                { variable: "value", field: "value" },
              ],
            },
          },
        },
      }),
    );
    view.rerender(
      <WidgetEditor
        {...callbacks}
        widget={callbacks.onApply.mock.calls[0][0]}
      />,
    );
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("keeps the Links tab useful when no destination dashboards were supplied", () => {
    render(<WidgetEditor {...editorProps()} />);
    fireEvent.click(screen.getByRole("tab", { name: "Links" }));
    expect(
      screen.getByRole("button", { name: "Add dashboard link" }),
    ).toBeDisabled();
    expect(
      screen.getByText("Create a dashboard before adding a link."),
    ).toBeVisible();
  });

  it("applies links authored in the Links tab with the widget draft", () => {
    const callbacks = editorProps();
    const target: Dashboard = {
      schemaVersion: 1,
      id: "service-detail",
      title: "Service detail",
      timeRange: "1h",
      refreshInterval: 0,
      widgets: [],
    };
    render(<WidgetEditor {...callbacks} dashboards={[target]} />);
    fireEvent.click(screen.getByRole("tab", { name: "Links" }));
    fireEvent.click(screen.getByRole("button", { name: "Add dashboard link" }));
    fireEvent.change(screen.getByLabelText("Link 1 title"), {
      target: { value: "Investigate service" },
    });
    fireEvent.click(screen.getByRole("switch", { name: /^Carry time range/ }));
    expect(callbacks.onApply).toHaveBeenLastCalledWith(expect.objectContaining({ drilldowns: [expect.objectContaining({ title: "Investigate service", carryTimeRange: false })] }));
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    expect(callbacks.onApply).toHaveBeenCalledWith(
      expect.objectContaining({
        id: widget.id,
        drilldowns: [
          expect.objectContaining({
            title: "Investigate service",
            dashboardId: "service-detail",
            carryTimeRange: false,
          }),
        ],
      }),
    );
  });

  it("uses keyboard selections for style and dimensions and preserves the selected data source", () => {
    const callbacks = editorProps();
    const { container } = render(<WidgetEditor {...callbacks} />);
    expect(container.querySelector("select")).toBeNull();
    choose("Data source", "Staging Prometheus");
    fireEvent.click(screen.getByRole("tab", { name: "Look" }));
    const display = screen.getByRole("combobox", { name: "Display" });
    fireEvent.keyDown(display, { key: "ArrowDown" });
    fireEvent.keyDown(display, { key: "ArrowDown" });
    fireEvent.keyDown(display, { key: "Enter" });
    expect(display).toHaveTextContent("Area");
    choose("Curve", "Smooth");
    fireEvent.click(screen.getByRole("tab", { name: "Size and place" }));
    choose("Width", "8 columns");
    const height = screen.getByRole("combobox", { name: "Height" });
    fireEvent.keyDown(height, { key: "Enter" });
    fireEvent.keyDown(height, { key: "End" });
    fireEvent.keyDown(height, { key: "Enter" });
    expect(height).toHaveTextContent("12 rows");
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    expect(callbacks.onApply).toHaveBeenCalledWith(
      expect.objectContaining({
        providerId: "staging",
        options: { display: "area", curve: "monotone" },
        layout: { x: 0, y: 0, w: 8, h: 12 },
      }),
    );
  });

  it("keeps pending text edits when a staged move is applied with the draft", () => {
    const callbacks = editorProps();
    const { rerender } = render(<WidgetEditor {...callbacks} />);
    fireEvent.change(screen.getByLabelText("Title"), {
      target: { value: "My request chart" },
    });
    fireEvent.click(screen.getByRole("tab", { name: "Size and place" }));
    fireEvent.click(screen.getByRole("button", { name: "Move widget right" }));
    expect(screen.getByLabelText("Title")).toHaveValue("My request chart");
    // The host echoes a position-only change. Position is not content, so the draft stays live.
    rerender(
      <WidgetEditor
        {...callbacks}
        widget={{ ...widget, layout: { ...widget.layout, x: 1 } }}
      />,
    );
    expect(screen.getByLabelText("Title")).toHaveValue("My request chart");
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Apply changes" })).toBeEnabled();
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    expect(callbacks.onApply).toHaveBeenCalledWith(
      expect.objectContaining({
        title: "My request chart",
        layout: { x: 1, y: 0, w: 6, h: 4 },
      }),
      expect.anything(),
    );
  });

  it("a blocked Layout move is disabled with its reason and a staged move is applied with Apply changes", () => {
    const callbacks = editorProps(), onPreview = vi.fn();
    render(<WidgetEditor {...callbacks} onPreview={onPreview} />);
    fireEvent.click(screen.getByRole("tab", { name: "Size and place" }));
    const down = screen.getByRole("button", { name: "Move widget down" });
    expect(down).toBeDisabled();
    expect(down).toHaveAttribute("title", "Nothing below this widget in its columns");
    expect(screen.getByRole("button", { name: "Move widget right" })).toBeEnabled();
    fireEvent.click(screen.getByRole("button", { name: "Move widget right" }));
    expect(onPreview).toHaveBeenLastCalledWith(expect.objectContaining({ layout: expect.objectContaining({ x: 1 }) }));
    expect(callbacks.onApply).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    expect(callbacks.onApply).toHaveBeenCalledWith(
      expect.objectContaining({ layout: expect.objectContaining({ x: 1 }) }),
      expect.anything(),
    );
  });

  it("protects a resized widget from stale dimensions after external Undo", () => {
    const callbacks = editorProps();
    const { rerender } = render(<WidgetEditor {...callbacks} />);
    fireEvent.click(screen.getByRole("tab", { name: "Size and place" }));
    choose("Width", "8 columns");
    const resized = callbacks.onApply.mock.calls.at(-1)![0] as Widget;
    rerender(<WidgetEditor {...callbacks} widget={resized} />);
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    rerender(<WidgetEditor {...callbacks} widget={widget} />);
    expect(screen.getByRole("alert")).toHaveTextContent("changed on the canvas");
    callbacks.onApply.mockClear();
    fireEvent.change(screen.getByLabelText("Title"), { target: { value: "Later title" } });
    expect(callbacks.onApply).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "Reload widget" }));
    expect(screen.getByRole("combobox", { name: "Width" })).toHaveTextContent("6 columns");
    fireEvent.change(screen.getByLabelText("Title"), { target: { value: "Fresh title" } });
    expect(callbacks.onApply).toHaveBeenLastCalledWith(expect.objectContaining({ title: "Fresh title", layout: { ...widget.layout, w: 6 } }));
  });

  it("cannot overwrite newer canvas settings until reloaded", () => {
    const callbacks = editorProps();
    const { rerender } = render(<WidgetEditor {...callbacks} />);
    rerender(
      <WidgetEditor
        {...callbacks}
        widget={{ ...widget, query: "rate(requests_total[5m])" }}
      />,
    );
    expect(screen.getByRole("button", { name: "Apply changes" })).toBeDisabled();
    fireEvent.click(screen.getByRole("button", { name: "Reload widget" }));
    expect(readQueryEditor(screen.getByLabelText("PromQL query"))).toBe(
      "rate(requests_total[5m])",
    );
    expect(screen.getByRole("button", { name: "Apply changes" })).toBeEnabled();
  });

  it("preserves a compatible provider when changing visualization", () => {
    const callbacks = editorProps();
    render(<WidgetEditor {...callbacks} />);
    choose("Visualization", /^Bar chart/);
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    expect(callbacks.onApply).toHaveBeenCalledWith(
      expect.objectContaining({
        type: "bar",
        providerId: "production",
        query: "up",
      }),
    );
  });

  it("removes the event reference only after confirming a change away from a stacked chart", () => {
    registerDefaultWidgetPlugins();
    const callbacks = editorProps();
    const stacked: Widget = { ...widget, type: "plugin", pluginId: "stacked-timeseries", dataKind: "metrics", config: {}, annotationSource: { queryRef: { id: "events" }, timestampColumn: "date", labelColumn: "label" } };
    render(<WidgetEditor {...callbacks} widget={stacked} />);
    choose("Visualization", /^Bar chart/);
    fireEvent.click(screen.getByRole("button", { name: "Remove event query and switch" }));
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    expect(callbacks.onApply).toHaveBeenCalled();
    expect(callbacks.onApply.mock.lastCall?.[0]).not.toHaveProperty("annotationSource");
  });

  it("retains an event reference when switching between supported time-based charts", () => {
    registerDefaultWidgetPlugins();
    const stacked: Widget = { ...widget, type: "plugin", pluginId: "stacked-timeseries", dataKind: "metrics", config: {}, annotationSource: { queryRef: { id: "events" }, timestampColumn: "date", labelColumn: "label" } };
    const saved: SavedQuery = { schemaVersion: 1, id: "events", name: "Events", providerId: "records", kind: "records", query: "SELECT date, label FROM events" };
    render(<SavedQueryLibraryProvider queries={[saved]} variables={[]} values={{}}><WidgetEditor {...editorProps()} providers={[...providers, { id: "records", name: "Records", type: "postgresql", capabilities: ["records"] }]} widget={stacked} /></SavedQueryLibraryProvider>);
    choose("Visualization", /^Time series/);
    fireEvent.click(screen.getByRole("tab", { name: "Source" }));
    const json = JSON.parse((screen.getByRole("textbox", { name: "Widget JSON" }) as HTMLTextAreaElement).value);
    expect(json.type).toBe("timeseries");
    expect(json.annotationSource).toEqual(stacked.annotationSource);
  });

  it("selects a trace provider and query language when crossing capabilities", () => {
    const callbacks = editorProps();
    render(<WidgetEditor {...callbacks} />);
    choose("Visualization", /^Trace explorer/);
    expect(screen.getByText(/current query will be replaced/i)).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Keep current visualization" }));
    expect(screen.getByRole("combobox", { name: "Visualization" })).toHaveTextContent("Time series");
    choose("Visualization", /^Trace explorer/);
    fireEvent.click(screen.getByRole("button", { name: "Replace query and switch" }));
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    expect(callbacks.onApply).toHaveBeenCalledWith(
      expect.objectContaining({
        type: "traces",
        providerId: "tempo",
        query: "{}",
      }),
    );
  });
  it("crosses to traces on a real trace provider even when a synthetic one is listed first", () => {
    const callbacks = editorProps({
      providers: [
        { id: "synthetic-traces", name: "Synthetic traces", type: "mock", capabilities: ["traces"] },
        ...providers,
      ],
    });
    render(<WidgetEditor {...callbacks} />);
    choose("Visualization", /^Trace explorer/);
    fireEvent.click(screen.getByRole("button", { name: "Replace query and switch" }));
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    expect(callbacks.onApply).toHaveBeenCalledWith(expect.objectContaining({ type: "traces", providerId: "tempo" }));
  });
  it("explains both saved-query and event-query removal before a cross-kind switch", () => {
    const callbacks = editorProps();
    const eventSource = { queryRef: { id: "events" }, timestampColumn: "date", labelColumn: "label" };
    const rate: SavedQuery = { schemaVersion: 1, id: "rate", name: "Rate", providerId: "production", kind: "metrics", query: "up" };
    const events: SavedQuery = { schemaVersion: 1, id: "events", name: "Events", providerId: "records", kind: "records", query: "SELECT date, label FROM events" };
    const original: Widget = { ...widget, queryRef: { id: "rate" }, annotationSource: eventSource };
    render(<SavedQueryLibraryProvider queries={[rate, events]} variables={[]} values={{}}><WidgetEditor {...callbacks} providers={[...providers, { id: "records", name: "Records", type: "postgresql", capabilities: ["records"] }]} widget={original} /></SavedQueryLibraryProvider>);
    choose("Visualization", /^Trace explorer/);
    expect(screen.getByText(/saved query connection.*removed/i)).toBeVisible();
    expect(screen.getByText(/event query.*removed from this draft/i)).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Keep current visualization" }));
    fireEvent.click(screen.getByRole("tab", { name: "Source" }));
    const retained = JSON.parse((screen.getByRole("textbox", { name: "Widget JSON" }) as HTMLTextAreaElement).value);
    expect(retained.queryRef).toEqual(original.queryRef);
    expect(retained.annotationSource).toEqual(eventSource);
    choose("Visualization", /^Trace explorer/);
    fireEvent.click(screen.getByRole("button", { name: "Replace query and switch" }));
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    const next = callbacks.onApply.mock.lastCall?.[0];
    expect(next).toMatchObject({ type: "traces", providerId: "tempo", query: "{}" });
    expect(next?.queryRef).toBeUndefined();
    expect(next?.annotationSource).toBeUndefined();
  });
  it("validates threshold ordering and retains appearance choices in the document", () => {
    const callbacks = editorProps();
    render(<WidgetEditor {...callbacks} />);
    choose("Visualization", /^Status grid/);
    fireEvent.click(screen.getByRole("tab", { name: "Look" }));
    fireEvent.change(screen.getByLabelText("Decimal places"), {
      target: { value: "3" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Add threshold" }));
    fireEvent.click(screen.getByRole("button", { name: "Add threshold" }));
    callbacks.onApply.mockClear();
    fireEvent.change(screen.getByLabelText("Threshold 2 value"), {
      target: { value: "-1" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    expect(screen.getByRole("alert")).toHaveTextContent("strictly increasing");
    expect(callbacks.onApply).not.toHaveBeenCalled();
    fireEvent.change(screen.getByLabelText("Threshold 2 value"), {
      target: { value: "1" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    expect(callbacks.onApply).toHaveBeenCalledWith(
      expect.objectContaining({
        type: "heatmap",
        options: expect.objectContaining({
          decimals: 3,
          thresholds: [
            { value: 0, status: "ok" },
            { value: 1, status: "warning" },
          ],
        }),
      }),
    );
  });
  it("edits threshold status and hue from the picker, keeping legacy hex bands as authored", () => {
    const callbacks = editorProps();
    const heatmap: Widget = { ...widget, type: "heatmap", options: { thresholds: [{ value: 0, color: "#123456", label: "Legacy" }, { value: 5, status: "warning" }] } };
    render(<WidgetEditor {...callbacks} widget={heatmap} />);
    fireEvent.click(screen.getByRole("tab", { name: "Look" }));
    expect(screen.getByRole("combobox", { name: "Threshold 1 status" })).toHaveTextContent("Colour only");
    expect(screen.getByRole("combobox", { name: "Threshold 2 status" })).toHaveTextContent("Warning");
    expect(screen.getByRole("img", { name: "Threshold 1 drawn colour #123456" })).toBeInTheDocument();
    expect(screen.getByRole("img", { name: "Threshold 2 drawn colour #986111" })).toBeInTheDocument();
    const thresholds = () => callbacks.onApply.mock.lastCall![0].options!.thresholds!;
    const trigger = screen.getByRole("combobox", { name: "Threshold 2 status" });
    trigger.focus();
    fireEvent.keyDown(trigger, { key: "ArrowDown" });
    fireEvent.keyDown(trigger, { key: "ArrowDown" });
    fireEvent.keyDown(trigger, { key: "Enter" });
    expect(thresholds()).toEqual([{ value: 0, color: "#123456", label: "Legacy" }, { value: 5, status: "critical" }]);
    fireEvent.change(screen.getByLabelText("Threshold 1 colour"), { target: { value: "#00aa33" } });
    expect(thresholds()[0]).toEqual({ value: 0, color: "#00aa33", label: "Legacy" });
    expect(thresholds()[0]).not.toHaveProperty("status");
    fireEvent.click(screen.getByRole("button", { name: "Add threshold" }));
    expect(thresholds()[2]).toEqual({ value: 6, status: "critical" });
  });

  it("validates custom plugin configuration without offering gauge-only controls", () => {
    const dispose = registerWidgetPlugin({
      id: "test-gauge",
      label: "Test gauge",
      description: "Test",
      dataKind: "metrics",
      render: () => null,
      parseConfig: (config) => {
        if (typeof config?.label !== "string")
          throw new Error("A label is required");
        return config;
      },
    });
    try {
      const callbacks = editorProps();
      render(<WidgetEditor {...callbacks} />);
      choose("Visualization", /^Test gauge/);
      fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
      expect(screen.getByRole("alert")).toHaveTextContent(
        "A label is required",
      );
      fireEvent.change(screen.getByLabelText("Plugin configuration"), {
        target: { value: '{"label":"Worker saturation"}' },
      });
      fireEvent.click(screen.getByRole("tab", { name: "Look" }));
      expect(screen.queryByLabelText("Minimum")).not.toBeInTheDocument();
      expect(screen.queryByLabelText("Maximum")).not.toBeInTheDocument();
      expect(screen.queryByLabelText("Series color")).not.toBeInTheDocument();
      expect(
        screen.queryByRole("switch", { name: "Show legend" }),
      ).not.toBeInTheDocument();
      expect(
        screen.queryByRole("switch", { name: "Show tooltips" }),
      ).not.toBeInTheDocument();
      expect(screen.queryByRole("tab", { name: "When you point" })).not.toBeInTheDocument();
      expect(screen.queryByRole("button", { name: "Configure tooltips" })).not.toBeInTheDocument();
      expect(screen.getByLabelText("Background")).toBeVisible();
      fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
      expect(callbacks.onApply).toHaveBeenCalledWith(
        expect.objectContaining({
          type: "plugin",
          pluginId: "test-gauge",
          dataKind: "metrics",
          config: { label: "Worker saturation" },
        }),
      );
    } finally {
      dispose();
    }
  });

  it("offers the bundled gauge's range, threshold and legend controls and preserves them on apply", () => {
    registerDefaultWidgetPlugins();
    const callbacks = editorProps();
    render(
      <WidgetEditor
        {...callbacks}
        widget={{
          ...widget,
          type: "plugin",
          pluginId: "threshold-gauge",
          dataKind: "metrics",
        }}
      />,
    );
    fireEvent.click(screen.getByRole("tab", { name: "Look" }));
    // The gauge draws the second palette slot (--gamma-series-2) until it has a colour of its own.
    expect(screen.getByLabelText("Series color")).toHaveValue("#1d5583");
    expect(screen.queryByLabelText("Y minimum")).not.toBeInTheDocument();
    expect(
      screen.queryByRole("switch", { name: "Show grid" }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole("switch", { name: "Show labels" }),
    ).not.toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("Minimum"), {
      target: { value: "-20" },
    });
    fireEvent.change(screen.getByLabelText("Maximum"), {
      target: { value: "80" },
    });
    fireEvent.change(screen.getByLabelText("Text color"), {
      target: { value: "#123456" },
    });
    fireEvent.click(screen.getByRole("switch", { name: "Show legend" }));
    fireEvent.click(screen.getByRole("button", { name: "Add threshold" }));
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    expect(callbacks.onApply).toHaveBeenCalledWith(
      expect.objectContaining({
        pluginId: "threshold-gauge",
        options: expect.objectContaining({
          min: -20,
          max: 80,
          textColor: "#123456",
          showLegend: false,
          thresholds: [{ value: 0, status: "ok" }],
        }),
      }),
    );
  });

  it.each(["status-grid", "uptime-calendar", "uptime-timeline"])("edits and preserves thresholds for %s", pluginId => {
    registerDefaultWidgetPlugins();
    const callbacks = editorProps();
    render(<WidgetEditor {...callbacks} widget={{ ...widget, type: "plugin", pluginId, dataKind: "metrics", config: {} }} />);
    fireEvent.click(screen.getByRole("tab", { name: "Look" }));
    expect(screen.getByRole("group", { name: "Value thresholds" })).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Add threshold" }));
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    expect(callbacks.onApply).toHaveBeenLastCalledWith(expect.objectContaining({ pluginId, options: expect.objectContaining({ thresholds: [{ value: 0, status: "ok" }] }) }));
  });

  it("exposes calendar thresholds only when threshold colors are configured", () => {
    registerDefaultWidgetPlugins();
    const callbacks = editorProps();
    render(<WidgetEditor {...callbacks} widget={{ ...widget, type: "plugin", pluginId: "incident-calendar", providerId: "records", dataKind: "records", query: "{}", config: { value: "severity", aggregation: "max", colorMode: "thresholds" } }} providers={[{ id: "records", name: "Records", type: "uptime", capabilities: ["records"] }]} />);
    fireEvent.click(screen.getByRole("tab", { name: "Look" }));
    expect(screen.getByRole("group", { name: "Value thresholds" })).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Add threshold" }));
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    expect(callbacks.onApply).toHaveBeenLastCalledWith(expect.objectContaining({ config: expect.objectContaining({ colorMode: "thresholds" }), options: expect.objectContaining({ thresholds: [{ value: 0, status: "ok" }] }) }));
  });

  it("offers record-table colors, precision and thresholds without plot-only controls", () => {
    registerDefaultWidgetPlugins();
    const callbacks = editorProps();
    const config = { cellStyles: [{ column: "usage", display: "bar", min: 0, max: 100 }] };
    render(<WidgetEditor {...callbacks} widget={{ ...widget, type: "plugin", pluginId: "record-table", dataKind: "records", providerId: "records", query: "{}", config }}
      providers={[{ id: "records", name: "Application records", type: "uptime", capabilities: ["records"] }]} />);
    fireEvent.click(screen.getByRole("tab", { name: "Look" }));
    expect(screen.getByLabelText("Series color")).toBeInTheDocument();
    expect(screen.getByLabelText("Decimal places")).toBeInTheDocument();
    expect(screen.queryByLabelText("Y minimum")).not.toBeInTheDocument();
    expect(screen.queryByRole("switch", { name: "Show grid" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Add threshold" }));
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    expect(callbacks.onApply).toHaveBeenLastCalledWith(expect.objectContaining({ config: expect.objectContaining(config), options: expect.objectContaining({ thresholds: [{ value: 0, status: "ok" }] }) }));
  });

  it("restores registered gauge defaults when resetting its appearance", () => {
    registerDefaultWidgetPlugins();
    const callbacks = editorProps();
    render(
      <WidgetEditor
        {...callbacks}
        widget={{
          ...widget,
          type: "plugin",
          pluginId: "threshold-gauge",
          dataKind: "metrics",
          color: "#ff0000",
          options: { min: -10, max: 20, showLegend: false },
        }}
      />,
    );
    fireEvent.click(screen.getByRole("tab", { name: "Look" }));
    fireEvent.click(screen.getByRole("button", { name: "Reset appearance" }));
    expect(screen.getByLabelText("Minimum")).toHaveValue(0);
    expect(screen.getByLabelText("Maximum")).toHaveValue(100);
    expect(screen.getByRole("switch", { name: "Show legend" })).toBeChecked();
    expect(screen.getByLabelText("Threshold 3 label")).toHaveValue("Critical");
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    expect(callbacks.onApply).toHaveBeenCalledWith(
      expect.objectContaining({
        color: undefined,
        options: expect.objectContaining({
          min: 0,
          max: 100,
          decimals: 1,
          thresholds: expect.arrayContaining([
            expect.objectContaining({ value: 90, label: "Critical" }),
          ]),
        }),
      }),
    );
  });

  it("exposes area opacity only when it changes the display and retains its draft when switching to line", () => {
    const callbacks = editorProps();
    render(<WidgetEditor {...callbacks} />);
    fireEvent.click(screen.getByRole("tab", { name: "Look" }));
    expect(screen.queryByLabelText("Fill opacity")).not.toBeInTheDocument();
    // Without loaded data the swatch shows the first palette slot, the colour the first series draws in light mode.
    expect(screen.getByLabelText("Series color")).toHaveValue("#0f1115");
    choose("Display", "Area");
    fireEvent.change(screen.getByLabelText("Fill opacity"), {
      target: { value: "0.35" },
    });
    choose("Display", "Line");
    expect(screen.queryByLabelText("Fill opacity")).not.toBeInTheDocument();
    choose("Display", "Area");
    expect(screen.getByLabelText("Fill opacity")).toHaveValue(0.35);
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    expect(callbacks.onApply).toHaveBeenCalledWith(
      expect.objectContaining({
        options: { display: "area", fillOpacity: 0.35 },
      }),
    );
  });

  it("explains fixed trace duration units without offering an ineffective unit editor", () => {
    const callbacks = editorProps();
    render(
      <WidgetEditor
        {...callbacks}
        widget={{
          ...widget,
          type: "traces",
          providerId: "tempo",
          query: "{}",
          unit: "ms",
        }}
      />,
    );
    fireEvent.click(screen.getByRole("tab", { name: "Look" }));
    expect(screen.queryByLabelText("Unit")).not.toBeInTheDocument();
    expect(
      screen.getByText("Trace duration is displayed in milliseconds."),
    ).toBeVisible();
    expect(screen.queryByLabelText("Series color")).not.toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("Decimal places"), {
      target: { value: "2" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    expect(callbacks.onApply).toHaveBeenCalledWith(
      expect.objectContaining({ unit: "ms", options: { decimals: 2 } }),
    );
  });

  it("warns on explicit low-contrast colors without overwriting the author's saved choices", () => {
    const callbacks = editorProps();
    render(<WidgetEditor {...callbacks} />);
    fireEvent.click(screen.getByRole("tab", { name: "Look" }));
    fireEvent.change(screen.getByLabelText("Background"), {
      target: { value: "#102030" },
    });
    expect(screen.getByLabelText("Text color")).toHaveValue("#ffffff");
    expect(screen.queryByText(/Text contrast is/)).not.toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("Text color"), {
      target: { value: "#102030" },
    });
    expect(screen.getByText(/Text contrast is 1\.0:1/)).toBeVisible();
    expect(screen.getByText(/Text contrast is 1\.0:1/)).toHaveAttribute("role", "status");
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    expect(callbacks.onApply).toHaveBeenCalledWith(
      expect.objectContaining({
        options: { background: "#102030", textColor: "#102030" },
      }),
    );
  });

  it("checks explicit heatmap text against threshold fills only while cell text is visible", () => {
    render(
      <WidgetEditor
        {...editorProps()}
        widget={{
          ...widget,
          type: "heatmap",
          options: { textColor: "#b64a3a" },
        }}
      />,
    );
    fireEvent.click(screen.getByRole("tab", { name: "Look" }));
    expect(screen.getByText(/Text needs more contrast on a heatmap color/)).toBeVisible();
    expect(screen.getByText(/Text needs more contrast on a heatmap color/)).toHaveAttribute("role", "status");
    fireEvent.click(screen.getByRole("switch", { name: "Show labels" }));
    expect(screen.getByText(/Text needs more contrast on a heatmap color/)).toBeVisible();
    expect(screen.getByText(/Text needs more contrast on a heatmap color/)).toHaveAttribute("role", "status");
    fireEvent.click(screen.getByRole("switch", { name: "Show values" }));
    expect(
      screen.queryByText(/Text needs more contrast/),
    ).not.toBeInTheDocument();
  });

  it("warns about a status band's text in every appearance, not only the active one", () => {
    // White text is fine on the light critical mark but 1.6:1 on the dark one, so the warning must reach the dark block.
    render(
      <WidgetEditor
        {...editorProps()}
        widget={{
          ...widget,
          type: "heatmap",
          options: { background: "#000000", textColor: "#ffffff", thresholds: [{ value: 0, status: "ok" }] },
        }}
      />,
    );
    fireEvent.click(screen.getByRole("tab", { name: "Look" }));
    expect(screen.getByText(/Text needs more contrast on a heatmap color/)).toBeVisible();
    expect(screen.getByText(/Text needs more contrast on a heatmap color/)).toHaveAttribute("role", "status");
  });

  it("configures tooltip history, preserves it while hidden, and deliberately resets it", () => {
    const callbacks = editorProps();
    const view = render(
      <WidgetEditor {...callbacks} widget={{ ...widget, type: "heatmap" }} />,
    );
    fireEvent.click(screen.getByRole("tab", { name: "When you point" }));
    fireEvent.click(screen.getByRole("button", { name: "Add tooltip widget" }));
    choose("Tooltip chart height", "Expanded");
    fireEvent.click(
      screen.getByRole("switch", { name: "Show tooltip chart grid" }),
    );
    fireEvent.click(
      screen.getByRole("switch", { name: "Show tooltip chart axes" }),
    );
    fireEvent.click(screen.getByRole("switch", { name: "Show tooltips" }));
    expect(
      screen.queryByRole("combobox", { name: "Tooltip visualization" }),
    ).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    expect(callbacks.onApply).toHaveBeenLastCalledWith(
      expect.objectContaining({
        options: {
          showTooltip: false,
          tooltipView: {
            type: "timeseries",
            height: 200,
            showGrid: false,
            showAxis: false,
          },
        },
      }),
    );
    view.rerender(
      <WidgetEditor
        {...callbacks}
        widget={callbacks.onApply.mock.calls.at(-1)![0]}
      />,
    );
    fireEvent.click(screen.getByRole("switch", { name: "Show tooltips" }));
    expect(
      screen.getByRole("combobox", { name: "Tooltip chart height" }),
    ).toHaveTextContent("Expanded");
    fireEvent.click(
      screen.getByRole("button", { name: "Remove tooltip widget" }),
    );
    expect(
      screen.queryByRole("switch", { name: "Show tooltip chart grid" }),
    ).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    expect(
      callbacks.onApply.mock.calls.at(-1)![0].options?.tooltipView,
    ).toBeUndefined();
    view.rerender(
      <WidgetEditor
        {...callbacks}
        widget={callbacks.onApply.mock.calls.at(-1)![0]}
      />,
    );
    fireEvent.click(screen.getByRole("button", { name: "Add tooltip widget" }));
    choose("Tooltip chart height", "Tall");
    fireEvent.click(screen.getByRole("tab", { name: "Look" }));
    fireEvent.click(screen.getByRole("button", { name: "Reset appearance" }));
    fireEvent.click(screen.getByRole("button", { name: "Configure tooltips" }));
    expect(screen.getByRole("tab", { name: "When you point" })).toHaveFocus();
    expect(
      screen.getByRole("combobox", { name: "Tooltip chart height" }),
    ).toHaveTextContent("Tall");
  });

  it("validates queried tooltip mappings on Apply without losing an incomplete draft", () => {
    const callbacks = editorProps();
    render(
      <WidgetEditor {...callbacks} widget={{ ...widget, type: "heatmap" }} />,
    );
    fireEvent.click(screen.getByRole("tab", { name: "When you point" }));
    fireEvent.click(screen.getByRole("button", { name: "Add tooltip widget" }));
    choose("Tooltip visualization", "Bar chart");
    choose("Tooltip data source", "Provider query");
    callbacks.onApply.mockClear();
    const query = screen.getByRole("textbox", { name: "Tooltip PromQL query" });
    changeQueryEditor(query, "sum(up{service={{service}}})");
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    expect(callbacks.onApply).not.toHaveBeenCalled();
    expect(screen.getByRole("alert")).toHaveTextContent("Tooltip query:");
    expect(readQueryEditor(query)).toBe("sum(up{service={{service}}})");
    fireEvent.click(screen.getByRole("button", { name: "Add query mapping" }));
    fireEvent.change(
      screen.getByRole("textbox", { name: "Tooltip mapping 1 variable" }),
      { target: { value: "service" } },
    );
    fireEvent.change(
      screen.getByRole("combobox", { name: "Tooltip mapping 1 hovered label" }),
      { target: { value: "service_name" } },
    );
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    expect(callbacks.onApply).toHaveBeenCalledWith(
      expect.objectContaining({
        options: {
          tooltipView: {
            type: "bar",
            source: {
              type: "query",
              providerId: "production",
              query: "sum(up{service={{service}}})",
              bindings: [{ variable: "service", label: "service_name" }],
            },
          },
        },
      }),
    );
  });

  it("blocks incompatible tooltip providers and quoted placeholders while retaining authored values", () => {
    const callbacks = editorProps();
    render(
      <WidgetEditor
        {...callbacks}
        widget={{
          ...widget,
          type: "heatmap",
          options: {
            tooltipView: {
              type: "stat",
              source: {
                type: "query",
                providerId: "tempo",
                query: 'up{service="{{service}}"}',
                bindings: [{ variable: "service", label: "service" }],
              },
            },
          },
        }}
      />,
    );
    fireEvent.click(screen.getByRole("tab", { name: "When you point" }));
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    expect(callbacks.onApply).not.toHaveBeenCalled();
    expect(
      screen
        .getAllByRole("alert")
        .some((alert) =>
          alert.textContent?.includes("compatible provider for the tooltip"),
        ),
    ).toBe(true);
    choose("Tooltip provider", "Production Prometheus");
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    expect(callbacks.onApply).not.toHaveBeenCalled();
    expect(screen.getByRole("alert")).toHaveTextContent(
      "Remove the surrounding quotes",
    );
    expect(readQueryEditor(screen.getByRole("textbox", { name: "Tooltip PromQL query" }))).toBe('up{service="{{service}}"}');
  });

  it("keeps invalid tooltip plugin JSON across tabs and applies validated registered configuration", () => {
    const dispose = registerWidgetPlugin({
      id: "tooltip-editor-validation",
      label: "Validated summary",
      description: "Test tooltip",
      dataKind: "metrics",
      render: () => null,
      parseConfig: (config) => {
        if (typeof config?.caption !== "string")
          throw new Error("A caption is required");
        return config;
      },
    });
    try {
      const callbacks = editorProps();
      render(
        <WidgetEditor {...callbacks} widget={{ ...widget, type: "heatmap" }} />,
      );
      fireEvent.click(screen.getByRole("tab", { name: "When you point" }));
      fireEvent.click(
        screen.getByRole("button", { name: "Add tooltip widget" }),
      );
      choose("Tooltip visualization", "Validated summary");
      callbacks.onApply.mockClear();
      const config = screen.getByRole("textbox", {
        name: "Tooltip plugin configuration",
      });
      fireEvent.change(config, { target: { value: '{"caption":' } });
      fireEvent.click(screen.getByRole("tab", { name: "Question" }));
      fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
      expect(callbacks.onApply).not.toHaveBeenCalled();
      fireEvent.click(screen.getByRole("tab", { name: "When you point" }));
      expect(config).toHaveValue('{"caption":');
      fireEvent.change(config, { target: { value: "{}" } });
      fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
      expect(screen.getByRole("alert")).toHaveTextContent(
        "A caption is required",
      );
      fireEvent.change(config, {
        target: { value: '{"caption":"Availability"}' },
      });
      fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
      expect(callbacks.onApply).toHaveBeenCalledWith(
        expect.objectContaining({
          options: {
            tooltipView: {
              type: "plugin",
              pluginId: "tooltip-editor-validation",
              dataKind: "metrics",
              config: { caption: "Availability" },
            },
          },
        }),
      );
    } finally {
      dispose();
    }
  });

  it("offers independent label and value visibility only for heatmaps and restores saved settings", () => {
    const callbacks = editorProps();
    const { rerender } = render(<WidgetEditor {...callbacks} />);
    fireEvent.click(screen.getByRole("tab", { name: "Look" }));
    expect(
      screen.queryByRole("switch", { name: "Show labels" }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole("switch", { name: "Show values" }),
    ).not.toBeInTheDocument();
    choose("Visualization", /^Status grid/);
    const labels = screen.getByRole("switch", { name: "Show labels" });
    const values = screen.getByRole("switch", { name: "Show values" });
    expect(labels).toBeChecked();
    expect(values).toBeChecked();
    fireEvent.click(labels);
    expect(labels).not.toBeChecked();
    expect(values).toBeChecked();
    fireEvent.click(values);
    expect(labels).not.toBeChecked();
    expect(values).not.toBeChecked();
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    const saved = callbacks.onApply.mock.calls.at(-1)![0] as Widget;
    expect(saved.options).toEqual({ showLabels: false, showValues: false });
    rerender(<WidgetEditor {...callbacks} widget={saved} />);
    expect(
      screen.getByRole("switch", { name: "Show labels" }),
    ).not.toBeChecked();
    expect(
      screen.getByRole("switch", { name: "Show values" }),
    ).not.toBeChecked();
    fireEvent.click(screen.getByRole("switch", { name: "Show labels" }));
    expect(
      screen.getByRole("switch", { name: "Show values" }),
    ).not.toBeChecked();
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    expect(callbacks.onApply).toHaveBeenLastCalledWith(
      expect.objectContaining({
        options: { showLabels: true, showValues: false },
      }),
    );
    fireEvent.click(screen.getByRole("button", { name: "Reset appearance" }));
    expect(screen.getByRole("switch", { name: "Show labels" })).toBeChecked();
    expect(screen.getByRole("switch", { name: "Show values" })).toBeChecked();
  });
});

it("edits baseline tooltip presentation for stats and preserves it on appearance reset", () => {
  const callbacks = editorProps();
  render(<WidgetEditor {...callbacks} widget={{ ...widget, type: "stat", unit: "s", options: { decimals: 1 } }} />);
  fireEvent.click(screen.getByRole("tab", { name: "Look" }));
  fireEvent.click(screen.getByRole("button", { name: "Configure tooltips" }));
  fireEvent.change(screen.getByLabelText("Tooltip heading"), { target: { value: "Checkout latency" } });
  fireEvent.change(screen.getByLabelText("Tooltip value label"), { target: { value: "p95" } });
  fireEvent.change(screen.getByLabelText("Tooltip decimal places"), { target: { value: "3" } });
  fireEvent.click(screen.getByRole("switch", { name: "Show unit in tooltip reading" }));
  fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
  expect(callbacks.onApply).toHaveBeenLastCalledWith(expect.objectContaining({ query: "up", unit: "s", options: expect.objectContaining({ decimals: 1, tooltipTitle: "Checkout latency", tooltipValueLabel: "p95", tooltipDecimals: 3, tooltipShowUnit: false }) }));
  fireEvent.click(screen.getByRole("tab", { name: "Look" }));
  fireEvent.click(screen.getByRole("button", { name: "Reset appearance" }));
  fireEvent.click(screen.getByRole("tab", { name: "When you point" }));
  expect(screen.getByLabelText("Tooltip heading")).toHaveValue("Checkout latency");
  expect(screen.getByLabelText("Tooltip decimal places")).toHaveValue(3);
});

it("offers the same baseline presentation in the chart Tooltips tab", () => {
  render(<WidgetEditor {...editorProps()} />);
  fireEvent.click(screen.getByRole("tab", { name: "When you point" }));
  expect(screen.getByLabelText("Tooltip heading")).toHaveAttribute("placeholder", "Widget title");
  expect(screen.getByRole("switch", { name: "Show unit in tooltip reading" })).toBeChecked();
});

it("offers the stale-sample threshold for time series as well as single values", () => {
  const callbacks = editorProps();
  const { unmount } = render(<WidgetEditor {...callbacks} />);
  fireEvent.click(screen.getByRole("tab", { name: "Look" }));
  expect(screen.getByText(/Time series: hatch the time after the latest sample when it is older than this before the range end/)).toBeInTheDocument();
  fireEvent.change(screen.getByLabelText("Hatch after latest sample when older than (seconds)"), { target: { value: "600" } });
  fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
  expect(callbacks.onApply).toHaveBeenLastCalledWith(expect.objectContaining({ type: "timeseries", options: expect.objectContaining({ staleAfterSeconds: 600 }) }));
  unmount();
  render(<WidgetEditor {...editorProps()} widget={{ ...widget, type: "stat" }} />);
  fireEvent.click(screen.getByRole("tab", { name: "Look" }));
  expect(screen.getByLabelText("Warn when last valid sample is older than (seconds)")).toBeInTheDocument();
  expect(screen.queryByLabelText("Hatch after latest sample when older than (seconds)")).toBeNull();
});

describe("widget inspector SLO objective", () => {
  it("offers only Prometheus providers as the SLO data source", () => {
    registerDefaultWidgetPlugins();
    registerSloSummaryPlugin();
    const withTempoMetrics: Provider[] = [...providers, { id: "tempo-metrics", name: "Metrics via Tempo", type: "tempo", capabilities: ["metrics"] }];
    render(<WidgetEditor {...editorProps()} providers={withTempoMetrics} widget={{ ...widget, type: "stat", query: "up" }} />);
    choose("Visualization", /^SLO objective/);
    fireEvent.click(screen.getByRole("combobox", { name: "Data source" }));
    expect(screen.getByRole("option", { name: "Staging Prometheus" })).toBeInTheDocument();
    expect(screen.queryByRole("option", { name: "Metrics via Tempo" })).toBeNull();
  });

  it("switching to the SLO objective from a non-Prometheus provider picks a Prometheus provider", () => {
    registerDefaultWidgetPlugins();
    registerSloSummaryPlugin();
    const callbacks = editorProps();
    const withTempoMetrics: Provider[] = [{ id: "tempo-metrics", name: "Metrics via Tempo", type: "tempo", capabilities: ["metrics"] }, ...providers];
    render(<WidgetEditor {...callbacks} providers={withTempoMetrics} widget={{ ...widget, type: "stat", query: "up", providerId: "tempo-metrics" }} />);
    choose("Visualization", /^SLO objective/);
    fireEvent.change(screen.getByLabelText("Objective percent"), { target: { value: "99.5" } });
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    const applied = callbacks.onApply.mock.lastCall?.[0] as Widget;
    expect(applied.pluginId).toBe("slo-summary");
    expect(applied.providerId).toBe("staging");
  });

  it("switching a stat with bands to the SLO objective drops the bands and stores the compiled query", () => {
    registerDefaultWidgetPlugins();
    registerSloSummaryPlugin();
    const callbacks = editorProps();
    const stat: Widget = { ...widget, type: "stat", query: "up", options: { thresholds: [{ value: 180, color: "#bb5037" }] } };
    render(<WidgetEditor {...callbacks} widget={stat} />);
    choose("Visualization", /^SLO objective/);
    expect(screen.getByLabelText("Total requests selector")).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("Objective percent"), { target: { value: "99.5" } });
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    const applied = callbacks.onApply.mock.lastCall?.[0] as Widget;
    expect(applied.pluginId).toBe("slo-summary");
    expect(applied.options?.thresholds).toBeUndefined();
    expect(applied.query).toBe(compileSloQuery({ ...SLO_DEFAULT_CONFIG, objective: 99.5 }));
    expect(applied.query).not.toBe("up");
  });
});

describe("widget editor workbench shell", () => {
  it("Discard calls the workspace's onDiscard and applies nothing", () => {
    const discard = vi.fn();
    const callbacks = editorProps({
      workspace: { preview: null, dashboardTitle: "Operations", dashboardDirty: false, saveBusy: false, onSaveDashboard: vi.fn(), onDiscard: discard, widgets: [widget] },
    });
    render(<WidgetEditor {...callbacks} onPreview={vi.fn()} />);
    fireEvent.change(screen.getByLabelText("Title"), { target: { value: "Unsaved" } });
    fireEvent.click(screen.getByRole("button", { name: "Discard" }));
    expect(discard).toHaveBeenCalledOnce();
    expect(callbacks.onApply).not.toHaveBeenCalled();
  });

  it("Back to dashboard closes the editor without applying the draft", () => {
    const callbacks = editorProps();
    render(<WidgetEditor {...callbacks} />);
    fireEvent.click(screen.getByRole("button", { name: "Back to dashboard" }));
    expect(callbacks.onClose).toHaveBeenCalledOnce();
    expect(callbacks.onApply).not.toHaveBeenCalled();
  });

  it("the Chart actions menu's Duplicate and Remove call onDuplicate and onDelete", () => {
    const callbacks = editorProps();
    render(<WidgetEditor {...callbacks} />);
    fireEvent.click(screen.getByRole("button", { name: "Chart actions" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "Duplicate chart" }));
    expect(callbacks.onDuplicate).toHaveBeenCalledOnce();
    expect(callbacks.onDelete).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "Chart actions" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "Remove chart" }));
    expect(callbacks.onDelete).toHaveBeenCalledOnce();
  });

  it("lists the section navigation as Preview, Question and Settings, matching the stacked order", () => {
    render(<WidgetEditor {...editorProps()} />);
    const nav = screen.getByRole("navigation", { name: "Chart editor sections" });
    expect([...nav.querySelectorAll("button")].map(button => button.textContent)).toEqual(["Preview", "Question", "Settings"]);
    const css = readFileSync(join(process.cwd(), "src/editor.module.css"), "utf8");
    const stacked = css.slice(css.indexOf("@media (max-width: 950px)"), css.indexOf("@media (max-width: 520px)"));
    expect(stacked).toMatch(/\.chartPreview \{ order: 0;/);
    expect(stacked).toMatch(/\.queryWorkspace \{ order: 1;/);
    expect(stacked).toMatch(/\.chartSettings \{ order: 2;/);
  });

  it("keeps undo and redo as visible buttons rather than Chart actions menu items", () => {
    render(<WidgetEditor {...editorProps()} />);
    expect(screen.getByRole("button", { name: "Undo chart change" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Redo chart change" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Chart actions" }));
    expect(screen.queryByRole("menuitem", { name: "Undo chart change" })).not.toBeInTheDocument();
    expect(screen.queryByRole("menuitem", { name: "Redo chart change" })).not.toBeInTheDocument();
    expect(screen.getByRole("menuitem", { name: "Duplicate chart" })).toBeInTheDocument();
  });

  it("disables Duplicate chart while the draft is invalid", () => {
    render(<WidgetEditor {...editorProps()} />);
    fireEvent.change(screen.getByLabelText("Title"), { target: { value: "" } });
    fireEvent.click(screen.getByRole("button", { name: "Chart actions" }));
    expect(screen.getByRole("menuitem", { name: "Duplicate chart" })).toHaveAttribute("aria-disabled", "true");
  });

  it("shows a plugin's configuration under the Reading tab, not under Question", () => {
    registerDefaultWidgetPlugins();
    render(<WidgetEditor {...editorProps({ widget: { ...widget, type: "plugin", pluginId: "threshold-gauge", dataKind: "metrics", config: {} } })} />);
    fireEvent.click(screen.getByRole("tab", { name: "Question" }));
    expect(screen.queryByRole("textbox", { name: "Plugin configuration" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "Reading" }));
    expect(screen.getByRole("textbox", { name: "Plugin configuration" })).toBeInTheDocument();
  });

  it("the Chart data tablist holds exactly Question and Source", () => {
    render(<WidgetEditor {...editorProps()} />);
    const tablist = screen.getByRole("tablist", { name: "Chart data" });
    expect(within(tablist).getAllByRole("tab").map(tab => tab.textContent)).toEqual(["Question", "Source"]);
  });
});
