import type { Metadata } from "next"

import { UsageDashboard } from "./usage-dashboard"

export const metadata: Metadata = { title: "tautau | Observability" }

export default function TautauObservabilityPage() {
  return <UsageDashboard />
}
