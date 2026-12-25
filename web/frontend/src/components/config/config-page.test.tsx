import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react"
import { toast } from "sonner"
import { beforeEach, describe, expect, it, vi } from "vitest"

import { getAppConfig, patchAppConfig, resetAppConfig } from "@/api/channels"
import { launcherFetch } from "@/api/http"
import { postLauncherDashboardSetup } from "@/api/launcher-auth"
import { getModels } from "@/api/models"
import {
  getAutoStartStatus,
  getLauncherConfig,
  getSystemVersionInfo,
  setAutoStartEnabled,
  setLauncherConfig,
} from "@/api/system"
import { refreshGatewayState } from "@/store/gateway"

import { ConfigPage } from "./config-page"
import { ExecSection } from "./config-sections"
import { EMPTY_FORM } from "./form-model"
import { RawConfigPage } from "./raw-config-page"

vi.mock("react-i18next", () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}))
vi.mock("@tanstack/react-router", () => ({
  Link: ({ children }: { children?: React.ReactNode }) => <a>{children}</a>,
}))
vi.mock("sonner", () => ({
  toast: {
    error: vi.fn(),
    success: vi.fn(),
    info: vi.fn(),
  },
}))
vi.mock("@/api/channels", () => ({
  getAppConfig: vi.fn(),
  patchAppConfig: vi.fn(),
  resetAppConfig: vi.fn(),
}))
vi.mock("@/api/http", () => ({
  launcherFetch: vi.fn(),
}))
vi.mock("@/api/launcher-auth", () => ({
  postLauncherDashboardSetup: vi.fn(),
}))
vi.mock("@/api/models", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/api/models")>()
  return {
    ...actual,
    getModels: vi.fn(),
  }
})
vi.mock("@/api/system", () => ({
  getAutoStartStatus: vi.fn(),
  getLauncherConfig: vi.fn(),
  getSystemVersionInfo: vi.fn(),
  setAutoStartEnabled: vi.fn(),
  setLauncherConfig: vi.fn(),
}))
vi.mock("@/store/gateway", () => ({
  refreshGatewayState: vi.fn(),
}))
vi.mock("@/lib/restart-required", () => ({
  showSaveSuccessOrRestartToast: vi.fn(),
}))
vi.mock("@/components/page-header", () => ({
  PageHeader: ({ children }: { children?: React.ReactNode }) => (
    <div>{children}</div>
  ),
}))

const BASE_CONFIG = {
  agents: {
    defaults: {
      workspace: "~/.picoclaw/workspace",
      max_tokens: 32768,
      context_window: 131072,
      max_tool_iterations: 50,
      summarize_message_threshold: 0,
      summarize_token_percent: 75,
    },
  },
  session: { dm_scope: "per-channel-peer" },
  heartbeat: { enabled: true, interval: 30 },
  tools: {
    cron: { allow_command: true, exec_timeout_minutes: 5 },
    exec: { enabled: true, timeout_seconds: 0 },
  },
  devices: { enabled: false, monitor_usb: true },
  evolution: {
    enabled: false,
    mode: "observe",
    min_task_count: 2,
    min_success_ratio: 0.7,
    cold_path_trigger: "after_turn",
  },
}

const BASE_LAUNCHER = {
  port: 18800,
  public: false,
  allowed_cidrs: [],
  allow_localhost_bypass: true,
  trusted_proxy_cidrs: [],
}

function renderConfigPage() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <QueryClientProvider client={client}>
      <ConfigPage />
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  vi.clearAllMocks()
  vi.mocked(launcherFetch).mockResolvedValue(
    new Response(JSON.stringify(BASE_CONFIG), {
      status: 200,
      headers: { "Content-Type": "application/json", ETag: "config-v1" },
    }),
  )
  vi.mocked(getAppConfig).mockResolvedValue(BASE_CONFIG)
  vi.mocked(patchAppConfig).mockResolvedValue({ status: "ok" })
  vi.mocked(resetAppConfig).mockResolvedValue({ status: "ok" })
  vi.mocked(getLauncherConfig).mockResolvedValue(BASE_LAUNCHER)
  vi.mocked(setLauncherConfig).mockResolvedValue(BASE_LAUNCHER)
  vi.mocked(postLauncherDashboardSetup).mockResolvedValue({ ok: true })
  vi.mocked(getModels).mockResolvedValue({
    default_model: "",
    etag: "fixture",
    fallback_chain: [],
    models: [],
  })
  vi.mocked(getSystemVersionInfo).mockResolvedValue({
    version: "1.0.0",
    go_version: "1.24",
  } as never)
  vi.mocked(getAutoStartStatus).mockResolvedValue({
    enabled: false,
    supported: true,
  } as never)
  vi.mocked(setAutoStartEnabled).mockResolvedValue({
    enabled: true,
    supported: true,
  } as never)
  vi.mocked(refreshGatewayState).mockResolvedValue({
    status: "running",
    canStart: true,
    restartRequired: false,
  })
})

describe("ConfigPage save contract", () => {
  it("validates launcher port BEFORE calling patchAppConfig so invalid launcher settings never cause partial config writes", async () => {
    renderConfigPage()
    const workspaceInput = await screen.findByDisplayValue(
      "~/.picoclaw/workspace",
    )
    const portInput = await screen.findByDisplayValue("18800")

    fireEvent.change(workspaceInput, { target: { value: "/tmp/new-ws" } })
    fireEvent.change(portInput, { target: { value: "99999" } })

    fireEvent.click(screen.getByRole("button", { name: "common.save" }))

    await waitFor(() => {
      expect(toast.error).toHaveBeenCalledWith("Service port must be <= 65535.")
    })
    expect(patchAppConfig).not.toHaveBeenCalled()
    expect(setLauncherConfig).not.toHaveBeenCalled()
  })

  it("keeps dashboardPassword intact and still refreshes gateway state when patchAppConfig succeeds but postLauncherDashboardSetup fails", async () => {
    vi.mocked(setLauncherConfig).mockResolvedValueOnce({
      ...BASE_LAUNCHER,
      port: 19900,
    })
    vi.mocked(postLauncherDashboardSetup).mockResolvedValueOnce({
      ok: false,
      error: "setup failed",
    })

    renderConfigPage()
    const workspaceInput = await screen.findByDisplayValue(
      "~/.picoclaw/workspace",
    )
    const portInput = await screen.findByDisplayValue("18800")
    const passwordInput = screen.getByPlaceholderText(
      "pages.config.dashboard_password_placeholder",
    )

    fireEvent.change(workspaceInput, { target: { value: "/tmp/updated-ws" } })
    fireEvent.change(portInput, { target: { value: "19900" } })
    fireEvent.change(passwordInput, { target: { value: "supersecret1" } })

    const confirmInput = await screen.findByPlaceholderText(
      "pages.config.dashboard_password_confirm_placeholder",
    )
    fireEvent.change(confirmInput, { target: { value: "supersecret1" } })

    fireEvent.click(screen.getByRole("button", { name: "common.save" }))

    await waitFor(() => {
      expect(toast.error).toHaveBeenCalledWith("setup failed")
    })

    // patchAppConfig succeeded -> gateway state MUST still be refreshed.
    expect(patchAppConfig).toHaveBeenCalledOnce()
    expect(refreshGatewayState).toHaveBeenCalledWith({ force: true })

    // Password fields must NOT have been wiped before postLauncherDashboardSetup succeeded.
    expect(passwordInput).toHaveValue("supersecret1")
    expect(confirmInput).toHaveValue("supersecret1")
  })

  it("clears dashboardPassword after postLauncherDashboardSetup succeeds", async () => {
    renderConfigPage()
    await screen.findByDisplayValue("~/.picoclaw/workspace")
    const passwordInput = screen.getByPlaceholderText(
      "pages.config.dashboard_password_placeholder",
    )

    fireEvent.change(passwordInput, { target: { value: "supersecret1" } })
    const confirmInput = await screen.findByPlaceholderText(
      "pages.config.dashboard_password_confirm_placeholder",
    )
    fireEvent.change(confirmInput, { target: { value: "supersecret1" } })

    fireEvent.click(screen.getByRole("button", { name: "common.save" }))

    await waitFor(() => {
      expect(postLauncherDashboardSetup).toHaveBeenCalledWith(
        "supersecret1",
        "supersecret1",
      )
      expect(passwordInput).toHaveValue("")
    })
  })

  it("reports factory reset reload errors through getAppConfig instead of blindly parsing JSON", async () => {
    vi.mocked(getAppConfig).mockRejectedValueOnce(new Error("reload failed"))
    renderConfigPage()
    await screen.findByDisplayValue("~/.picoclaw/workspace")

    fireEvent.click(
      screen.getByRole("button", { name: "pages.config.factory_reset" }),
    )
    fireEvent.click(
      await screen.findByRole("button", {
        name: "pages.config.factory_reset_confirm",
      }),
    )

    await waitFor(() => {
      expect(getAppConfig).toHaveBeenCalledOnce()
      expect(toast.error).toHaveBeenCalledWith("reload failed")
    })
  })

  it("submits model_id values (not display labels) for auxiliary compaction, vision, and image generation selects", async () => {
    if (!HTMLElement.prototype.hasPointerCapture) {
      HTMLElement.prototype.hasPointerCapture = () => false
    }
    if (!HTMLElement.prototype.scrollIntoView) {
      HTMLElement.prototype.scrollIntoView = () => {}
    }

    vi.mocked(getModels).mockResolvedValueOnce({
      default_model: "mdl_primary_000",
      etag: "fixture",
      fallback_chain: [],
      models: [
        {
          model_id: "mdl_chat_001",
          provider_id: "prov_1",
          provider_name: "OpenAI",
          protocol: "openai",
          auth_type: "api_key",
          upstream_id: "gpt-4o-mini",
          name: "GPT-4o Mini",
          enabled: true,
          eligible: ["chat"],
          problems: {},
          params: {},
          effective_params: {},
          parameters: [],
          parameter_rules: {},
        },
        {
          model_id: "mdl_vis_002",
          provider_id: "prov_1",
          provider_name: "OpenAI",
          protocol: "openai",
          auth_type: "api_key",
          upstream_id: "gpt-4o",
          name: "GPT-4o",
          enabled: true,
          eligible: ["chat", "vision"],
          problems: {},
          params: {},
          effective_params: {},
          parameters: [],
          parameter_rules: {},
        },
        {
          model_id: "mdl_img_003",
          provider_id: "prov_1",
          provider_name: "OpenAI",
          protocol: "openai",
          auth_type: "api_key",
          upstream_id: "gpt-image-1",
          name: "GPT Image 1",
          enabled: true,
          eligible: ["image_generation"],
          problems: {},
          params: {},
          effective_params: {},
          parameters: [],
          parameter_rules: {},
        },
      ],
    })

    renderConfigPage()
    await screen.findByDisplayValue("~/.picoclaw/workspace")

    const chooseOption = async (triggerLabel: string, optionText: string) => {
      const trigger = screen.getByRole("combobox", { name: triggerLabel })
      fireEvent.keyDown(trigger, { key: "ArrowDown" })
      const option = await screen.findByRole("option", { name: optionText })
      fireEvent.click(option)
    }

    await chooseOption(
      "pages.config.auxiliary_compaction",
      "OpenAI · gpt-4o-mini · at_001",
    )
    await chooseOption(
      "pages.config.auxiliary_vision",
      "OpenAI · gpt-4o · is_002",
    )
    await chooseOption(
      "pages.config.image_generate_model",
      "OpenAI · gpt-image-1 · mg_003",
    )

    expect(
      screen.queryByText("pages.config.auxiliary_missing_warning"),
    ).not.toBeInTheDocument()
    expect(
      screen.queryByText("pages.config.image_generate_missing_warning"),
    ).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole("button", { name: "common.save" }))

    await waitFor(() => {
      expect(patchAppConfig).toHaveBeenCalledOnce()
    })

    const [patch] = vi.mocked(patchAppConfig).mock.calls[0] as [
      {
        agents: {
          defaults: { auxiliary: { compaction: string; vision: string } }
        }
        tools: { image_generate: { model_name: string } }
      },
      string,
    ]
    expect(patch.agents.defaults.auxiliary.compaction).toBe("mdl_chat_001")
    expect(patch.agents.defaults.auxiliary.vision).toBe("mdl_vis_002")
    expect(patch.tools.image_generate.model_name).toBe("mdl_img_003")
  })

  it("immediately updates baseRevision from patchAppConfig ETag so rapid consecutive saves do not send stale If-Match", async () => {
    vi.mocked(launcherFetch)
      .mockResolvedValueOnce(
        new Response(JSON.stringify(BASE_CONFIG), {
          status: 200,
          headers: { "Content-Type": "application/json", ETag: "config-v1" },
        }),
      )
      // Keep the background refetch pending so the second save runs before refetch resolves.
      .mockImplementation(() => new Promise(() => {}))
    vi.mocked(patchAppConfig)
      .mockResolvedValueOnce({ status: "ok", etag: "config-v2" })
      .mockResolvedValueOnce({ status: "ok", etag: "config-v3" })

    renderConfigPage()
    const workspaceInput = await screen.findByDisplayValue(
      "~/.picoclaw/workspace",
    )

    fireEvent.change(workspaceInput, { target: { value: "/tmp/ws-1" } })
    fireEvent.click(screen.getByRole("button", { name: "common.save" }))

    await waitFor(() => {
      expect(patchAppConfig).toHaveBeenCalledTimes(1)
    })
    expect(vi.mocked(patchAppConfig).mock.calls[0]?.[1]).toBe("config-v1")

    fireEvent.change(workspaceInput, { target: { value: "/tmp/ws-2" } })
    fireEvent.click(screen.getByRole("button", { name: "common.save" }))

    await waitFor(() => {
      expect(patchAppConfig).toHaveBeenCalledTimes(2)
    })
    expect(vi.mocked(patchAppConfig).mock.calls[1]?.[1]).toBe("config-v2")
  })
})

describe("ExecSection.testPatterns", () => {
  it("uses launcherFetch, checks res.ok, and reports errors instead of displaying No match", async () => {
    vi.mocked(launcherFetch).mockResolvedValueOnce(
      new Response(JSON.stringify({ error: "unauthorized" }), {
        status: 401,
        statusText: "Unauthorized",
        headers: { "Content-Type": "application/json" },
      }),
    )

    render(<ExecSection form={EMPTY_FORM} onFieldChange={vi.fn()} />)

    const input = screen.getByPlaceholderText(
      "pages.config.pattern_detector_input_placeholder",
    )
    fireEvent.change(input, { target: { value: "rm -rf /" } })
    fireEvent.click(
      screen.getByRole("button", {
        name: "pages.config.pattern_detector_test_button",
      }),
    )

    await waitFor(() => {
      expect(screen.getByRole("alert")).toHaveTextContent("unauthorized")
    })
    expect(launcherFetch).toHaveBeenCalledWith(
      "/api/config/test-command-patterns",
      expect.objectContaining({ method: "POST" }),
    )
    expect(
      screen.queryByText("pages.config.pattern_detector_result_no_match"),
    ).not.toBeInTheDocument()
  })
})

describe("configuration editor revisions", () => {
  it("keeps the original ETag through a background refresh and does not retry a stale PUT", async () => {
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    const headers = new Headers()
    vi.mocked(launcherFetch).mockImplementation(async (_url, options) => {
      if (options?.method === "PUT") {
        headers.set(
          "If-Match",
          new Headers(options.headers).get("If-Match") ?? "",
        )
        return new Response('{"error":"config_changed"}', {
          status: 412,
          headers: { ETag: "latest" },
        })
      }
      return new Response('{"value":"initial"}', {
        status: 200,
        headers: { ETag: "original" },
      })
    })
    render(
      <QueryClientProvider client={client}>
        <RawConfigPage />
      </QueryClientProvider>,
    )
    const input = await screen.findByRole("textbox")
    const draft = JSON.stringify({ value: "draft" })
    fireEvent.change(input, { target: { value: draft } })
    await act(async () => {
      client.setQueryData(["config", "editor"], {
        value: { value: "remote" },
        etag: "latest",
      })
    })
    expect(input).toHaveValue(draft)
    fireEvent.click(screen.getByRole("button", { name: "common.save" }))
    await waitFor(() =>
      expect(toast.error).toHaveBeenCalledWith("registry.conflict"),
    )
    expect(headers.get("If-Match")).toBe("original")
    expect(input).toHaveValue(draft)
    expect(
      vi
        .mocked(launcherFetch)
        .mock.calls.filter(([, init]) => init?.method === "PUT"),
    ).toHaveLength(1)
  })
})
