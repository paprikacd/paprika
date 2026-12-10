import { fireEvent, render, screen } from "@testing-library/react"
import { useState } from "react"
import { describe, expect, it } from "vitest"
import type { TraceIconMode, TraceIconRule } from "./trace-icons"
import { TraceIconConfigEditor } from "./trace-icon-config-editor"
import { TraceSpanIcon } from "./trace-span-icon"
import { TraceWaterfall } from "./trace-waterfall"

describe("trace icons & favicon config UI", () => {
  it("renders built-in Kubernetes and GitHub span icons and supports emoji and custom favicon rules", () => {
    const spans = [
      {
        spanId: "s-k8s",
        service: "kube-apiserver",
        operation: "PATCH apps/v1/deployments/checkout",
        startTime: 1000,
        durationMs: 42,
        status: "ok",
        attributes: [{ key: "rpc.system", value: "kubernetes" }],
      },
      {
        spanId: "s-gh",
        parentSpanId: "s-k8s",
        service: "github-api",
        operation: "GET api.github.com/repos/paprikacd/paprika",
        startTime: 1005,
        durationMs: 28,
        status: "ok",
        attributes: [{ key: "http.host", value: "api.github.com" }],
      },
    ]

    const { rerender, container } = render(
      <TraceWaterfall traceId="trace-icons-1" fallbackSpans={spans} iconConfig={{ mode: "auto" }} />,
    )
    expect(container.querySelector('[data-trace-icon-id="kubernetes"]')).not.toBeNull()
    expect(container.querySelector('[data-trace-icon-id="github"]')).not.toBeNull()

    rerender(
      <TraceWaterfall traceId="trace-icons-1" fallbackSpans={spans} iconConfig={{ mode: "emoji" }} />,
    )
    expect(screen.getByText("☸️")).toBeInTheDocument()
    expect(screen.getByText("🐙")).toBeInTheDocument()

    rerender(
      <TraceWaterfall
        traceId="trace-icons-1"
        fallbackSpans={spans}
        iconConfig={{
          mode: "auto",
          rules: [
            {
              match: "github",
              target: "any",
              kind: "favicon",
              value: "https://github.com/favicon.ico",
              label: "GitHub Enterprise",
            },
          ],
        }}
      />,
    )
    const img = container.querySelector('img[src="https://github.com/favicon.ico"]')
    expect(img).not.toBeNull()
    expect(img).toHaveAttribute("referrerpolicy", "no-referrer")
  })

  it("falls back cleanly from a broken favicon image to a crisp built-in icon", () => {
    const { container } = render(
      <TraceSpanIcon
        icon={{
          kind: "favicon",
          value: "https://broken.example.com/favicon.ico",
          label: "GitHub",
          category: "external",
          fallbackIcon: "github",
          source: "rule",
        }}
      />,
    )
    const img = container.querySelector("img")
    expect(img).not.toBeNull()
    fireEvent.error(img!)
    expect(container.querySelector("img")).toBeNull()
    expect(container.querySelector('[data-trace-icon-id="github"]')).not.toBeNull()
  })

  it("lets users add favicon presets, edit rules, and configure a custom favicon URL template", () => {
    function Harness() {
      const [mode, setMode] = useState<TraceIconMode>("auto")
      const [rules, setRules] = useState<TraceIconRule[]>([])
      const [template, setTemplate] = useState<string | undefined>(undefined)
      return (
        <TraceIconConfigEditor
          mode={mode}
          rules={rules}
          faviconTemplate={template}
          onChangeMode={setMode}
          onChangeRules={setRules}
          onChangeFaviconTemplate={setTemplate}
        />
      )
    }

    render(<Harness />)
    fireEvent.click(screen.getByRole("button", { name: /GitHub favicon/i }))
    expect(screen.getByDisplayValue("github")).toBeInTheDocument()
    expect(screen.getByDisplayValue("https://github.com/favicon.ico")).toBeInTheDocument()

    fireEvent.click(screen.getByRole("button", { name: /Add rule/i }))
    expect(screen.getAllByRole("button", { name: /Remove rule/i })).toHaveLength(2)

    const templateInput = screen.getByLabelText(/Favicon URL template/i)
    fireEvent.change(templateInput, { target: { value: "https://icons.internal/{domain}.png" } })
    expect(screen.getByDisplayValue("https://icons.internal/{domain}.png")).toBeInTheDocument()

    fireEvent.click(screen.getAllByRole("button", { name: /Remove rule/i })[0])
    expect(screen.getAllByRole("button", { name: /Remove rule/i })).toHaveLength(1)
  })
})
