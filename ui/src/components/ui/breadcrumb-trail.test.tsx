import { render, screen } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { BreadcrumbTrail } from "@/components/ui/breadcrumb-trail"

describe("BreadcrumbTrail", () => {
  it("links ancestors and marks only the last crumb as current", () => {
    render(
      <BreadcrumbTrail
        items={[
          { label: "Applications", href: "/dashboard/applications/" },
          {
            label: "payments/core",
            href: "/dashboard/applications/?project=payments%2Fcore",
          },
          { label: "checkout-api" },
        ]}
      />
    )

    expect(
      screen.getByRole("navigation", { name: "Breadcrumb" })
    ).toBeInTheDocument()
    expect(
      screen.getByRole("link", { name: "Applications" })
    ).toHaveAttribute("href", "/dashboard/applications")
    expect(
      screen.getByRole("link", { name: "payments/core" })
    ).toHaveAttribute(
      "href",
      "/dashboard/applications?project=payments%2Fcore"
    )
    expect(screen.getByText("checkout-api")).toHaveAttribute(
      "aria-current",
      "page"
    )
    expect(
      screen.getByRole("link", { name: "Applications" })
    ).not.toHaveAttribute("aria-current")
  })

  it("renders a single current crumb without a link", () => {
    render(<BreadcrumbTrail items={[{ label: "Overview" }]} />)
    expect(screen.getByText("Overview")).toHaveAttribute(
      "aria-current",
      "page"
    )
    expect(screen.queryByRole("link")).not.toBeInTheDocument()
    expect(screen.getByRole("listitem").className).not.toContain("max-sm:")
  })

  it("keeps one readable step back on a phone, and the current page for a screen reader", () => {
    render(
      <BreadcrumbTrail
        items={[
          { label: "Overview", href: "/dashboard/" },
          { label: "Applications", href: "/dashboard/applications/" },
          { label: "checkout-api" },
          { label: "Health" },
        ]}
      />
    )
    const [first, parent, unlinked, current] = screen.getAllByRole("listitem")
    expect(first).toHaveClass("max-sm:hidden")
    expect(unlinked).toHaveClass("max-sm:hidden")
    expect(parent.className).not.toContain("max-sm:")
    expect(current).toHaveClass("max-sm:sr-only")
  })
})
