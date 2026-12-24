// The public front page's chart wall: the product's own widgets, drawn by the product's own canvas, one for each chart
// type. The page (landing/line/wall.js) owns the layout and the controls and hands over an empty box for each chart;
// this module fills the boxes. Every chart is a widget of an example dashboard and reads sample data in the bundle.
import { useMemo, useSyncExternalStore } from 'react';
import { createPortal } from 'react-dom';
import { createRoot } from 'react-dom/client';
import { CHART_TYPE_NOTES } from '@insights/chart-browser/chart-types';
import { findSpecimen, SpecimenTile } from '@insights/chart-browser/specimen';
import { applyStyleLook, STYLE_LOOKS } from '@insights/chart-browser/style-randomizer';
import { DashboardTimeZoneProvider } from '@insights/dashboard-time-zone';
import gammaTheme from '@insights/gamma/gamma-theme.module.css';
import insightsStyles from '@insights/insights.module.css';
import { InsightsThemeLock } from '@insights/insights-theme';
import { PortalContainerProvider } from '@insights/platform/portal-container';
import { registerDefaultWidgetPlugins } from '@insights/plugins/threshold-gauge';
import * as workspace from '@insights/repository-workspace';
import { seriesHex } from '@insights/series-palette';
import './reset.css';
import '../insights-utilities.css';
import { portalFor } from './portal';
import css from './wall.module.css';

registerDefaultWidgetPlugins();

export type WallTheme = 'light' | 'dark';
export interface WallChart {
  /** The chart type, as the console's chart browser names it. */
  readonly type: string;
  /** Which of the type's examples to draw. */
  readonly example: number;
}
interface WallState {
  readonly theme: WallTheme;
  /** A look from the console's style studio, or '' for the style each widget was saved with. */
  readonly look: string;
  readonly boxes: ReadonlyMap<HTMLElement, WallChart>;
}

/** One end for every chart, so all of them agree on what "now" is. */
const END = Math.floor(Date.now() / 1000);

const specimenOf = ({ type, example }: WallChart) => {
  const specimen = CHART_TYPE_NOTES[type]?.specimens[example];
  return specimen && findSpecimen(workspace.repositoryExamples, specimen);
};

function Chart({ box, chart, theme, look }: { box: HTMLElement; chart: WallChart; theme: WallTheme; look: string }) {
  const found = useMemo(() => {
    const specimen = specimenOf(chart);
    const style = STYLE_LOOKS.find(item => item.id === look);
    return specimen && style ? { ...specimen, widget: applyStyleLook(specimen.widget, style) } : specimen;
  }, [chart, look]);
  if (!found) return null;
  return (
    <div className={`${insightsStyles.root} ${gammaTheme.scope} ${css.chart}`} data-chart-scope="" data-insights-theme={theme} data-wall-chart={chart.type}>
      <InsightsThemeLock theme={theme}>
        <PortalContainerProvider container={portalFor(box, theme)}><SpecimenTile workspace={workspace} found={found} end={END} /></PortalContainerProvider>
      </InsightsThemeLock>
    </div>
  );
}

function createStore(initial: WallState) {
  let state = initial;
  const listeners = new Set<() => void>();
  return {
    get: () => state,
    set(next: Partial<WallState>) { state = { ...state, ...next }; listeners.forEach(listener => listener()); },
    subscribe(listener: () => void) { listeners.add(listener); return () => { listeners.delete(listener); }; },
  };
}

function Wall({ store }: { store: ReturnType<typeof createStore> }) {
  const { boxes, theme, look } = useSyncExternalStore(store.subscribe, store.get);
  return [...boxes].map(([box, chart], index) => createPortal(<Chart box={box} chart={chart} theme={theme} look={look} />, box, `${index}:${chart.type}:${chart.example}`));
}

/** What the page can say about a chart: when to use it, where it comes from, and its widget as code. */
export function describe(chart: WallChart) {
  const found = specimenOf(chart);
  const note = CHART_TYPE_NOTES[chart.type];
  return found && note && {
    title: found.widget.title,
    dashboard: { id: found.dashboard.id, title: found.dashboard.title },
    goodFor: note.goodFor,
    needs: note.needs,
    examples: note.specimens.map(specimen => findSpecimen(workspace.repositoryExamples, specimen)?.widget.title ?? specimen.widget),
    source: JSON.stringify(found.widget, null, 2),
  };
}

/** The looks of the console's style studio, each with the first colours of its palette. */
export const looks = STYLE_LOOKS.map(({ id, label, patch }) => ({ id, label, colours: [0, 1, 2].map(slot => seriesHex(slot, 'light', patch.palette ?? undefined)) }));

export { mountDashboard } from './dashboard';

/** Starts an empty wall. `show` fills a box, or changes what it holds; `clear` empties it. */
export function mountWall(options: { theme: WallTheme; look?: string }) {
  const store = createStore({ theme: options.theme, look: options.look ?? '', boxes: new Map() });
  const root = createRoot(document.createElement('div'));
  root.render(<DashboardTimeZoneProvider timeZone="UTC"><Wall store={store} /></DashboardTimeZoneProvider>);
  const change = (edit: (boxes: Map<HTMLElement, WallChart>) => void) => {
    const boxes = new Map(store.get().boxes);
    edit(boxes);
    store.set({ boxes });
  };
  return {
    show: (box: HTMLElement, chart: WallChart) => change(boxes => boxes.set(box, chart)),
    clear: (box: HTMLElement) => change(boxes => boxes.delete(box)),
    setTheme: (theme: WallTheme) => store.set({ theme }),
    setLook: (look: string) => store.set({ look }),
    destroy: () => root.unmount(),
  };
}
