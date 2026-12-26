import { render, screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { describe, expect, it } from "vitest"
import { Application } from "@/gen/paprika/v1/api_pb"
import { ApplicationSLOs } from "./application-slos"
import { safeOperationalLink } from "./application-operations"

describe("availability objectives", () => {
  it("shows a window that is not full yet without inventing a figure", () => {
    const app = new Application({healthCheckDefinitions:[{name:"deepcheck",interval:"30s",slo:{targetPercentage:99.9,window:"30d"}}]})
    render(<ApplicationSLOs application={app} />)
    expect(screen.getByText("99.9%")).toBeInTheDocument()
    expect(screen.getByText("No observations yet")).toBeInTheDocument()
    expect(screen.getByText(/Still collecting the full 30d/)).toBeInTheDocument()
    expect(screen.queryByText(/probes failed/)).not.toBeInTheDocument()
  })
  it("shows one goal at a time when several checks have one", async () => {
    const slo = {targetPercentage:99.9,window:"30d"}
    render(<ApplicationSLOs application={new Application({healthCheckDefinitions:[{name:"front",slo},{name:"queue",slo:{...slo,window:"7d"}}]})} />)
    expect(screen.getByRole("group",{name:"30d uptime history"})).toBeInTheDocument()
    await userEvent.click(screen.getByRole("button",{name:"queue"}))
    expect(screen.getByRole("group",{name:"7d uptime history"})).toBeInTheDocument()
  })
  it("renders failures, missing intervals and a stale monitor in the health evidence", async () => {
    const app = new Application({healthCheckDefinitions:[{name:"deepcheck",slo:{targetPercentage:99.9,window:"30d"}}],healthChecks:[{name:"deepcheck",slo:{state:"Stale",healthy:BigInt(9),unhealthy:BigInt(1),unknown:BigInt(2),availabilityPercentage:90,coveragePercentage:83.333,windowCoveragePercentage:0.01,burnRate:100,errorBudgetRemainingPercentage:98,timeline:[{startedAt:BigInt(1800000000),healthy:BigInt(9),unhealthy:BigInt(1),unknown:BigInt(2)}]}}]})
    render(<ApplicationSLOs application={app} />)
    expect(screen.getByText("Stale")).toBeInTheDocument()
    expect(screen.getByText(/9 good, 1 failed, 2 missed or invalid/)).toBeInTheDocument()
    expect(screen.getByText(/The monitor stopped reporting/)).toBeInTheDocument()
    await userEvent.click(screen.getByText("How we count"))
    expect(screen.getByRole("table",{name:"Availability observations grouped by time"})).toBeVisible()
  })
  it("counts how far past the goal it is instead of a share below zero", () => {
    render(<ApplicationSLOs application={new Application({healthCheckDefinitions:[{name:"deepcheck",slo:{targetPercentage:99.9,window:"24h"}}],healthChecks:[{name:"deepcheck",slo:{state:"Collecting",healthy:BigInt(92),unhealthy:BigInt(28),availabilityPercentage:76.667,errorBudgetRemainingPercentage:-872.222}}]})} />)
    expect(screen.getByText(/The room for failure is used up, 9.7 times over\. 28 of 120 probes failed/)).toBeInTheDocument()
    expect(screen.queryByText(/-872/)).not.toBeInTheDocument()
  })
  it("rejects unsafe operational link schemes and credentials",()=>{
    expect(safeOperationalLink("https://grafana.example/d/sfh")).toBe(true)
    expect(safeOperationalLink("javascript:alert(1)")).toBe(false)
    expect(safeOperationalLink("https://user:password@example.com")).toBe(false)
  })
})
