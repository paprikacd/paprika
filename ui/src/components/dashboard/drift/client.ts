import type {
  GetApplicationResponse,
  GetDataSourcesResponse,
  GetResourceResponse,
  IgnoreDriftedFieldResponse,
  ListDriftDetailsResponse,
  SyncResourcesResponse,
} from "@/gen/paprika/v1/api_pb"
import {
  getFleetClient,
  queryApplications,
  type FleetApplicationsPage,
} from "@/lib/fleet-client"
import type { FleetQueryState } from "@/lib/fleet-query"

interface IgnoreFieldRequest {
  namespace: string
  name: string
  group: string
  kind: string
  resourceName: string
  resourceNamespace: string
  jsonPointers: string[]
  reason: string
  remove?: boolean
}

interface SyncResourcesRequestShape {
  namespace: string
  name: string
  resources: {
    group: string
    version: string
    kind: string
    name: string
    namespace: string
  }[]
  confirm: boolean
  reason: string
}

export interface SyncDiffWorkbenchClient {
  getDataSources: () => Promise<GetDataSourcesResponse>
  queryApplications: (state: FleetQueryState) => Promise<FleetApplicationsPage>
  getApplication: (request: {
    namespace: string
    name: string
  }) => Promise<GetApplicationResponse>
  listDriftDetails: (request: {
    namespace: string
    application: string
    includeFields: boolean
    pageSize: number
  }) => Promise<ListDriftDetailsResponse>
  getResource: (request: {
    applicationNamespace: string
    applicationName: string
    resourceKind: string
    resourceName: string
    resourceNamespace: string
  }) => Promise<GetResourceResponse>
  ignoreDriftedField: (request: IgnoreFieldRequest) => Promise<IgnoreDriftedFieldResponse>
  syncResources: (request: SyncResourcesRequestShape) => Promise<SyncResourcesResponse>
}

export const defaultDriftClient: SyncDiffWorkbenchClient = {
  getDataSources: () => getFleetClient().getDataSources({}),
  queryApplications: (state) => queryApplications(state),
  getApplication: (request) => getFleetClient().getApplication(request),
  listDriftDetails: (request) => getFleetClient().listDriftDetails(request),
  getResource: (request) => getFleetClient().getResource(request),
  ignoreDriftedField: (request) => getFleetClient().ignoreDriftedField(request),
  syncResources: (request) => getFleetClient().syncResources(request),
}
