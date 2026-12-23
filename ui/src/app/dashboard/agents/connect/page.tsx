import type { Metadata } from "next"

import { ConnectView } from "@/app/dashboard/agents/connect/connect-view"

export const metadata: Metadata = {
  title: "Connect an agent",
}

export default function ConnectAgentPage() {
  return <ConnectView />
}
