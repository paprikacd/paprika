import type { Metadata } from "next"

import { AgentsView } from "@/app/dashboard/agents/agents-view"

export const metadata: Metadata = {
  title: "Connected agents",
}

export default function AgentsPage() {
  return <AgentsView />
}
