import { fireEvent, render, screen } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import type { ChatApproval } from "@/store/chat"

import { ApprovalMessage } from "./approval-message"

vi.mock("react-i18next", () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}))

const APPROVAL: ChatApproval = {
  token: "0123456789abcdef0123456789abcdef",
  command: '"docker ps"',
  reason: "command is not in the risk table",
  expiresAt: Date.now() + 60_000,
}

describe("ApprovalMessage", () => {
  it("renders the command and sends an approval", () => {
    const onApprove = vi.fn(() => true)
    const onDeny = vi.fn(() => true)

    render(
      <ApprovalMessage
        approval={APPROVAL}
        onApprove={onApprove}
        onDeny={onDeny}
      />,
    )

    expect(screen.getByText('"docker ps"')).toBeInTheDocument()
    expect(
      screen.getByText("command is not in the risk table"),
    ).toBeInTheDocument()

    fireEvent.click(
      screen.getByRole("button", { name: "chat.approval.approve" }),
    )

    expect(onApprove).toHaveBeenCalledOnce()
    expect(onDeny).not.toHaveBeenCalled()
    expect(screen.getByText("chat.approval.approved")).toBeInTheDocument()
  })

  it("sends a denial", () => {
    const onApprove = vi.fn(() => true)
    const onDeny = vi.fn(() => true)

    render(
      <ApprovalMessage
        approval={APPROVAL}
        onApprove={onApprove}
        onDeny={onDeny}
      />,
    )

    fireEvent.click(screen.getByRole("button", { name: "chat.approval.deny" }))

    expect(onDeny).toHaveBeenCalledOnce()
    expect(onApprove).not.toHaveBeenCalled()
    expect(screen.getByText("chat.approval.denied")).toBeInTheDocument()
  })

  it("disables both actions after the request expires", () => {
    render(
      <ApprovalMessage
        approval={{ ...APPROVAL, expiresAt: Date.now() - 1_000 }}
        onApprove={() => true}
        onDeny={() => true}
      />,
    )

    expect(
      screen.getByRole("button", { name: "chat.approval.approve" }),
    ).toBeDisabled()
    expect(
      screen.getByRole("button", { name: "chat.approval.deny" }),
    ).toBeDisabled()
    expect(screen.getByText("chat.approval.expired")).toBeInTheDocument()
  })

  it("reflects persisted/live approval.status and disables actions even after expiry", () => {
    render(
      <ApprovalMessage
        approval={{
          ...APPROVAL,
          expiresAt: Date.now() - 10_000,
          status: "approved",
        }}
        onApprove={() => true}
        onDeny={() => true}
      />,
    )

    expect(screen.getByText("chat.approval.approved")).toBeInTheDocument()
    expect(screen.queryByText("chat.approval.expired")).not.toBeInTheDocument()
    expect(
      screen.getByRole("button", { name: "chat.approval.approve" }),
    ).toBeDisabled()
    expect(
      screen.getByRole("button", { name: "chat.approval.deny" }),
    ).toBeDisabled()
  })

  it("stops the countdown interval immediately once resolved, decided, or expired", () => {
    vi.useFakeTimers()
    try {
      const setIntervalSpy = vi.spyOn(window, "setInterval")
      const clearIntervalSpy = vi.spyOn(window, "clearInterval")

      // Already-resolved card never starts an interval.
      const resolved = render(
        <ApprovalMessage
          approval={{
            ...APPROVAL,
            expiresAt: Date.now() + 60_000,
            status: "denied",
          }}
          onApprove={() => true}
          onDeny={() => true}
        />,
      )
      expect(setIntervalSpy).not.toHaveBeenCalled()
      resolved.unmount()

      // Already-expired card never starts an interval.
      const expired = render(
        <ApprovalMessage
          approval={{ ...APPROVAL, expiresAt: Date.now() - 1_000 }}
          onApprove={() => true}
          onDeny={() => true}
        />,
      )
      expect(setIntervalSpy).not.toHaveBeenCalled()
      expired.unmount()

      // Active card starts an interval and clears it immediately on click.
      const active = render(
        <ApprovalMessage
          approval={{ ...APPROVAL, expiresAt: Date.now() + 60_000 }}
          onApprove={() => true}
          onDeny={() => true}
        />,
      )
      expect(setIntervalSpy).toHaveBeenCalledTimes(1)
      fireEvent.click(
        screen.getByRole("button", { name: "chat.approval.approve" }),
      )
      expect(clearIntervalSpy).toHaveBeenCalledTimes(1)
      expect(vi.getTimerCount()).toBe(0)
      active.unmount()

      // Active card clears its interval immediately when live status arrives.
      setIntervalSpy.mockClear()
      clearIntervalSpy.mockClear()
      const live = render(
        <ApprovalMessage
          approval={{ ...APPROVAL, expiresAt: Date.now() + 60_000 }}
          onApprove={() => true}
          onDeny={() => true}
        />,
      )
      expect(setIntervalSpy).toHaveBeenCalledTimes(1)
      live.rerender(
        <ApprovalMessage
          approval={{
            ...APPROVAL,
            expiresAt: Date.now() + 60_000,
            status: "cancelled",
          }}
          onApprove={() => true}
          onDeny={() => true}
        />,
      )
      expect(clearIntervalSpy).toHaveBeenCalledTimes(1)
      expect(vi.getTimerCount()).toBe(0)
      expect(screen.getByText("chat.approval.cancelled")).toBeInTheDocument()
      live.unmount()
    } finally {
      vi.useRealTimers()
    }
  })
})
