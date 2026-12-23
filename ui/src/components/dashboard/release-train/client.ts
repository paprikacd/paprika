import { createPromiseClient } from "@connectrpc/connect"

import { PaprikaService } from "@/gen/paprika/v1/api_connect"
import type {
  Application,
  FleetObjectKey,
  ReleaseTrainCompatibilityInput,
  ReleaseTrainPlanDetail,
  ReleaseTrainPlanSummary,
} from "@/gen/paprika/v1/api_pb"
import { createTransport } from "@/lib/transport"

export interface ReleaseTrainPlanClient {
  listReleaseTrainPlans: (req: { namespace?: string; project?: string }) => Promise<{
    plans: ReleaseTrainPlanSummary[]
    planningOnlyNotice: string
  }>
  getReleaseTrainPlan: (req: { namespace: string; name: string; project?: string }) => Promise<{
    plan?: ReleaseTrainPlanDetail
  }>
  reviewReleaseTrainPlan: (req: {
    namespace: string
    name: string
    project: string
    description: string
    members: FleetObjectKey[]
    compatibilityAssumptions: ReleaseTrainCompatibilityInput[]
  }) => Promise<{ plan?: ReleaseTrainPlanDetail }>
  saveReleaseTrainPlan: (req: {
    namespace: string
    name: string
    project: string
    description: string
    members: FleetObjectKey[]
    compatibilityAssumptions: ReleaseTrainCompatibilityInput[]
    expectedRevision: number
  }) => Promise<{
    plan?: ReleaseTrainPlanDetail
    revisionCreated: boolean
    unchangedNoop: boolean
  }>
  listApplications: (req: { namespace?: string }) => Promise<{ applications: Application[] }>
}

let cachedClient: ReleaseTrainPlanClient | null = null

export function defaultPlanClient(): ReleaseTrainPlanClient {
  if (!cachedClient) {
    cachedClient = createPromiseClient(PaprikaService, createTransport())
  }
  return cachedClient
}
