import { Code, ConnectError } from "@connectrpc/connect"
import { describe, expect, it } from "vitest"

import { AccessRefusal } from "@/gen/paprika/v1/api_pb"

import { plainRefusal } from "./transport"

describe("plainRefusal", () => {
  it("shows a refusal by roles without the code before it", () => {
    const sentence = "You're a Viewer on application prod/web. Syncing needs Deployer."
    const refusal = new ConnectError(sentence, Code.PermissionDenied, undefined, [new AccessRefusal({ role: "deployer" })])
    expect(plainRefusal(refusal)).toBe(refusal)
    expect(refusal.message).toBe(sentence)
  })

  it("leaves every other error alone", () => {
    const denied = new ConnectError("unauthorized", Code.PermissionDenied)
    expect((plainRefusal(denied) as Error).message).toBe("[permission_denied] unauthorized")
    const broken = new Error("boom")
    expect(plainRefusal(broken)).toBe(broken)
  })
})
