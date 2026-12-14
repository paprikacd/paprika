import { describe, it, expect, vi, beforeEach } from "vitest"
import { render, screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"

import {
  ApplyPipelineYAMLResponse,
  Pipeline,
  PipelineExecutionWave,
  PipelineValidationIssue,
  ValidatePipelineYAMLResponse,
} from "@/gen/paprika/v1/api_pb"

const mockClient = vi.hoisted(() => ({
  validatePipelineYAML: vi.fn(),
  applyPipelineYAML: vi.fn(),
}))

vi.mock("@/app/dashboard/pipelines/pipeline-data", () => ({
  pipelineApi: () => mockClient,
}))

import { PipelineYAMLEditor, rewriteClonedPipelineName } from "../pipeline-yaml-editor"

describe("PipelineYAMLEditor", () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it("rewrites metadata.name cleanly when cloning a pipeline", () => {
    const out = rewriteClonedPipelineName(
      "metadata:\n  name: deploy-web\n  namespace: prod\n",
      "deploy-web",
      "rerun-abc12"
    )
    expect(out).toContain("name: deploy-web-rerun-abc12")
  })

  it("validates YAML, previews DAG waves, computes dry-run diff, and applies only after confirm", async () => {
    const user = userEvent.setup()

    const validResp = new ValidatePipelineYAMLResponse({
      valid: true,
      pipelineName: "build-and-verify",
      pipelineNamespace: "default",
      maxParallel: 2,
      waves: [
        new PipelineExecutionWave({ waveIndex: 1, stepNames: ["checkout"] }),
        new PipelineExecutionWave({ waveIndex: 2, stepNames: ["lint", "test"] }),
        new PipelineExecutionWave({ waveIndex: 3, stepNames: ["package"] }),
      ],
    })

    mockClient.validatePipelineYAML.mockResolvedValue(validResp)
    mockClient.applyPipelineYAML
      .mockResolvedValueOnce(
        new ApplyPipelineYAMLResponse({
          applied: false,
          dryRun: true,
          action: "create",
          validation: validResp,
          diff: "--- live\n+++ proposed\n@@ -0,0 +1,2 @@\n+name: build-and-verify",
        })
      )
      .mockResolvedValueOnce(
        new ApplyPipelineYAMLResponse({
          applied: true,
          dryRun: false,
          action: "create",
          validation: validResp,
          pipeline: new Pipeline({ name: "build-and-verify", namespace: "default" }),
        })
      )

    render(<PipelineYAMLEditor />)

    await user.click(screen.getByRole("button", { name: /Validate & preview DAG/i }))
    expect(await screen.findByText("Wave 1")).toBeInTheDocument()
    expect(screen.getByText("Wave 2")).toBeInTheDocument()
    expect(screen.getByText("parallel")).toBeInTheDocument()

    await user.click(screen.getByRole("button", { name: /Dry-run diff/i }))
    expect(await screen.findByLabelText("Pipeline YAML unified diff")).toBeInTheDocument()
    expect(mockClient.applyPipelineYAML).toHaveBeenCalledWith(
      expect.objectContaining({ confirm: false })
    )

    const confirmBtn = screen.getByRole("button", { name: /Confirm & apply Pipeline/i })
    expect(confirmBtn).toBeEnabled()
    await user.click(confirmBtn)

    await waitFor(() =>
      expect(mockClient.applyPipelineYAML).toHaveBeenLastCalledWith(
        expect.objectContaining({ confirm: true })
      )
    )
    expect(await screen.findByRole("link", { name: /Open Pipeline detail/i })).toHaveAttribute(
      "href",
      "/dashboard/pipelines/detail?namespace=default&name=build-and-verify"
    )
  })

  it("displays field validation errors and disables apply when invalid", async () => {
    const user = userEvent.setup()
    mockClient.applyPipelineYAML.mockResolvedValue(
      new ApplyPipelineYAMLResponse({
        applied: false,
        dryRun: true,
        action: "invalid",
        validation: new ValidatePipelineYAMLResponse({
          valid: false,
          issues: [
            new PipelineValidationIssue({
              field: "spec.steps",
              severity: "error",
              message: "cycle detected involving step \"a\"",
            }),
          ],
        }),
      })
    )

    render(<PipelineYAMLEditor />)
    await user.click(screen.getByRole("button", { name: /Dry-run diff/i }))
    expect(await screen.findByText(/cycle detected/)).toBeInTheDocument()
    expect(screen.getByRole("button", { name: /Confirm & apply Pipeline/i })).toBeDisabled()
  })
})
