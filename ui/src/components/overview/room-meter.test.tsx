import { render, screen } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { DataState, ResourceMeter, ResourceUnit } from "@/gen/paprika/v1/api_pb"

import { RoomMeter } from "./room-meter"

const meter = (overrides: Partial<ResourceMeter> = {}) =>
  new ResourceMeter({
    unit: ResourceUnit.MILLICORES,
    usedState: DataState.OK,
    used: 7_500,
    requestedState: DataState.OK,
    requested: 16_600,
    allocatableState: DataState.OK,
    allocatable: 22_400,
    ...overrides,
  })

describe("RoomMeter", () => {
  it("counts what is free against what is reserved, not what is in use", () => {
    render(<RoomMeter label="Processor" meter={meter()} />)
    expect(screen.getByText("5.8 cores free")).toBeInTheDocument()
    expect(screen.getByText("7.5 in use, 16.6 reserved, of 22.4")).toBeInTheDocument()
    expect(screen.getByRole("meter")).toHaveAttribute("aria-valuenow", "33")
  })

  it("names a missing part instead of drawing it as zero", () => {
    render(
      <RoomMeter
        label="Processor"
        meter={meter({ usedState: DataState.NOT_AVAILABLE, used: 0 })}
      />
    )
    expect(screen.getByText(/^use not reported, 16.6 reserved/)).toBeInTheDocument()
    expect(screen.getByRole("meter")).not.toHaveAttribute("aria-valuenow")
  })

  it("claims no room when the size of the cluster is not known", () => {
    render(
      <RoomMeter
        label="Memory"
        meter={meter({ allocatableState: DataState.NOT_AVAILABLE })}
      />
    )
    expect(screen.getByText("Not reported")).toBeInTheDocument()
    expect(screen.queryByText(/free/)).not.toBeInTheDocument()
  })

  it("says when nearly everything is reserved", () => {
    render(<RoomMeter label="Processor" meter={meter({ requested: 20_000 })} />)
    expect(screen.getByText(/nearly full/)).toBeInTheDocument()
  })
})
