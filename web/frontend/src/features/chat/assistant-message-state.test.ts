import { expect, it } from "vitest"

import {
  applyText,
  parseApproval,
  parseModelFailover,
} from "./assistant-message-state"

it("preserves whitespace in deltas and replaces snapshots, including empty text", () => {
  expect(applyText("a", { delta: " b" })).toBe("a b")
  expect(applyText("a", { delta: "", snapshot: true })).toBe("")
})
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
