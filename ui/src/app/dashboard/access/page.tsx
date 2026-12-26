import type { Metadata } from "next"

import { AccessView } from "@/app/dashboard/access/access-view"

export const metadata: Metadata = {
  title: "Your access",
}

export default function AccessPage() {
  return <AccessView />
}
