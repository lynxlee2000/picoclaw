import { act, render, screen } from "@testing-library/react"
import { expect, it, vi } from "vitest"

import { getGatewayStatus } from "@/api/gateway"
import { TooltipProvider } from "@/components/ui/tooltip"
import { applyGatewayStatusToStore } from "@/store/gateway"

import { AppSidebarControls } from "./app-sidebar-controls"

vi.mock("react-i18next", () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}))
vi.mock("@/api/gateway", () => ({ getGatewayStatus: vi.fn() }))

it("allows stopping a standalone gateway but leaves an embedded host running", async () => {
  vi.mocked(getGatewayStatus).mockResolvedValue({
    gateway_status: "running",
    gateway_embedded: true,
    gateway_start_allowed: false,
    gateway_start_reason: "Managed by PicoBot",
  })
  render(
    <TooltipProvider>
      <AppSidebarControls />
    </TooltipProvider>,
  )
  expect(
    await screen.findByRole("button", {
      name: "header.gateway.status.embedded",
    }),
  ).toBeDisabled()
  act(() => {
    applyGatewayStatusToStore({
      gateway_status: "running",
      gateway_start_allowed: true,
    })
  })
  expect(
    screen.getByRole("button", { name: "header.gateway.action.stop" }),
  ).toBeEnabled()
})
