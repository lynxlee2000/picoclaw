import { expect, it } from "vitest"

import { parseApproval, parseModelFailover } from "./assistant-message-state"

it("parses interactive approvals", () => {
  expect(
    parseApproval({
      token: " go ",
      status: "canceled",
      command: "ls",
      expiresAt: 123,
    }),
  ).toEqual({ token: "go", status: "cancelled", command: "ls", expiresAt: 123 })
  expect(parseApproval({ token: " " })).toBeUndefined()
})
it("keeps model failover diagnostics", () => {
  expect(
    parseModelFailover({
      failures: [{ model: "primary", reason: "timeout" }],
      fallback_model: "second",
    }),
  ).toMatchObject({
    failures: [{ model: "primary", reason: "timeout" }],
    fallback_model: "second",
  })
})
