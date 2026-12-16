import { describe, expect, it } from "vitest"

import { isExecApprovalReply } from "./approval"

describe("isExecApprovalReply", () => {
  it.each(["approve", "DENY", "/approve", "  /deny  "])(
    "only treats %s as a short reply while an approval is open",
    (text) => {
      const request = {
        id: "1",
        role: "assistant" as const,
        content: "",
        timestamp: 1,
        approval: { token: "a" },
      }
      expect(isExecApprovalReply(text)).toBe(false)
      expect(isExecApprovalReply(text, [request])).toBe(true)
      expect(
        isExecApprovalReply(text, [
          { ...request, approval: { token: "a", status: "approved" } },
          { ...request, approval: { token: "b", expiresAt: 1 } },
        ]),
      ).toBe(false)
    },
  )

  it("accepts a tokenized reply, including a leading mention", () => {
    expect(
      isExecApprovalReply("approve 0123456789abcdef0123456789abcdef"),
    ).toBe(true)
    expect(
      isExecApprovalReply("@picoclaw deny 0123456789abcdef0123456789abcdef"),
    ).toBe(true)
  })

  it("rejects ordinary chat and malformed tokens", () => {
    expect(isExecApprovalReply("")).toBe(false)
    expect(isExecApprovalReply("approve later")).toBe(false)
    expect(isExecApprovalReply("approve 1234")).toBe(false)
    expect(isExecApprovalReply("please approve")).toBe(false)
    expect(
      isExecApprovalReply("approve 0123456789abcdef0123456789abcdeZ"),
    ).toBe(false)
  })
})
