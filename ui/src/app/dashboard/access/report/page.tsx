import type { Metadata } from "next"

import { ReportView } from "@/app/dashboard/access/report/report-view"

export const metadata: Metadata = {
  title: "What roles would refuse",
}

export default function AccessReportPage() {
  return <ReportView />
}
