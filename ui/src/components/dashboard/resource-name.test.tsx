import { render, screen } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { nameEnd, ResourceName } from "./resource-name"

describe("ResourceName", () => {
  it("keeps the part that sets one pod apart from the next", () => {
    expect(nameEnd("checkout-api-7f8c9b4d5-a1x2")).toBe("-a1x2")
    expect(nameEnd("checkout-api-canary-6d9a2e1f8")).toBe("-6d9a2e1f8")
    expect(nameEnd("nohyphenshereatall")).toBe("eatall")
    expect(nameEnd("trailing-hyphen-")).toBe("yphen-")
  })
  it("is read out once and whole", () => {
    render(<ResourceName name="checkout-api-7f8c9b4d5-a1x2" />)
    expect(screen.getByText("checkout-api-7f8c9b4d5-a1x2")).toHaveClass("sr-only")
    expect(screen.getByText("checkout-api-7f8c9b4d5")).toHaveAttribute("aria-hidden", "true")
    expect(screen.getByText("-a1x2")).toHaveAttribute("aria-hidden", "true")
  })
  it("leaves a short name in one piece", () => {
    render(<ResourceName name="web-api" />)
    expect(screen.getByText("web-api")).not.toHaveAttribute("aria-hidden")
  })
})
