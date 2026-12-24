// One whole example dashboard on the public Insights page: the viewer other sites embed, reading sample data in the bundle.
import { createRoot } from 'react-dom/client';
import type { InsightsClient } from '@insights/client';
import { DashboardTimeZoneProvider } from '@insights/dashboard-time-zone';
import { InsightsViewer } from '@insights/embed/viewer';
import { PortalContainerProvider } from '@insights/platform/portal-container';
import * as workspace from '@insights/repository-workspace';
import { portalFor } from './portal';
import css from './wall.module.css';

const { dashboards } = workspace.readRepositoryExampleWorkspace({ getItem: () => null });
const readOnly = () => Promise.reject(new Error('This page only reads its sample dashboards.'));

/** The example workspace behind the viewer. Nothing is sent anywhere and nothing can be saved. */
export const sampleClient: InsightsClient = {
  list: async () => dashboards,
  get: async id => {
    const dashboard = dashboards.find(item => item.id === id);
    if (!dashboard) throw new Error('This sample dashboard is not here.');
    return { dashboard };
  },
  providers: async () => workspace.repositoryWorkspaceProviders,
  providerConfigs: async () => [],
  listSavedQueries: async () => workspace.repositoryWorkspaceQueries.map(query => ({ ...query })),
  getSavedQuery: async id => {
    const query = workspace.repositoryWorkspaceQueries.find(item => item.id === id);
    if (!query) throw new Error('This sample query is not here.');
    return { query };
  },
  query: workspace.repositoryWorkspaceQuery,
  metadata: workspace.repositoryWorkspaceMetadata,
  save: readOnly,
  remove: readOnly,
  saveSavedQuery: readOnly,
  removeSavedQuery: readOnly,
  saveProvider: readOnly,
  removeProvider: readOnly,
  testProvider: readOnly,
};

/** Draws a dashboard into an element. `show` changes the dashboard or the theme. */
export function mountDashboard(element: HTMLElement, first: { id: string; theme: 'light' | 'dark' }) {
  element.classList.add(css.board);
  element.dataset.chartScope = '';
  const root = createRoot(element);
  let shown = first;
  const show = (next: Partial<typeof first>) => {
    shown = { ...shown, ...next };
    root.render(
      <DashboardTimeZoneProvider timeZone="UTC">
        <PortalContainerProvider container={portalFor(element, shown.theme)}>
          <InsightsViewer client={sampleClient} view="dashboard" dashboardId={shown.id} theme={shown.theme} />
        </PortalContainerProvider>
      </DashboardTimeZoneProvider>,
    );
  };
  show({});
  return { show, destroy: () => root.unmount() };
}
