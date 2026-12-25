import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { act, fireEvent, render, screen } from "@testing-library/react"
import { toast } from "sonner"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import {
  type ModelInfo,
  type Registry,
  getRegistry,
  registryRequest,
} from "@/api/models"

import { ModelsPage } from "./models-page"
import { RegistryEditor } from "./registry-editor"

vi.mock("@/api/models", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/api/models")>()
  return {
    ...actual,
    getRegistry: vi.fn(),
    registryRequest: vi.fn(),
  }
})
vi.mock("sonner", () => ({
  toast: {
    error: vi.fn(),
    success: vi.fn(),
    info: vi.fn(),
  },
}))
vi.mock("react-i18next", () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}))
vi.mock("@/components/page-header", () => ({
  PageHeader: ({ children }: { children?: React.ReactNode }) => (
    <div>{children}</div>
  ),
}))

const SAMPLE_REGISTRY: Registry = {
  etag: "reg-v1",
  default_model: "",
  fallback_chain: [],
  models: [],
  accounts: [
    {
      provider_id: "prov_oauth",
      name: "OpenAI OAuth",
      protocol: "openai",
      api_base: "https://api.openai.com/v1",
      auth_type: "oauth",
      configured: false,
      model_count: 0,
      enabled_count: 0,
      can_fetch: false,
    },
  ],
  protocols: [],
  secure_storage: true,
  global: {},
  vision: "",
  image: "",
  generate: false,
}

beforeEach(() => {
  vi.clearAllMocks()
  vi.mocked(getRegistry).mockResolvedValue(SAMPLE_REGISTRY)
})

afterEach(() => {
  vi.useRealTimers()
})

describe("ModelsPage provider OAuth auto-polling", () => {
  it("automatically polls oauth flow using server interval and cleans up on completion", async () => {
    vi.mocked(registryRequest)
      .mockResolvedValueOnce({
        value: {
          flow_id: "flow-42",
          status: "pending",
          verify_url: "https://auth.example.org/device",
          user_code: "ABCD-1234",
          interval: 3,
        },
        etag: "reg-v1",
        status: 201,
      })
      .mockResolvedValueOnce({
        value: {
          flow_id: "flow-42",
          status: "success",
        },
        etag: "reg-v2",
        status: 200,
      })

    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    render(
      <QueryClientProvider client={client}>
        <ModelsPage />
      </QueryClientProvider>,
    )

    const loginBtn = await screen.findByRole("button", {
      name: "registry.login",
    })
    vi.useFakeTimers()

    await act(async () => {
      fireEvent.click(loginBtn)
      await Promise.resolve()
    })

    expect(screen.getByText("ABCD-1234")).toBeInTheDocument()
    expect(screen.getByText("registry.oauthPending")).toBeInTheDocument()

    // Should not poll before the 3-second server interval.
    await act(async () => {
      await vi.advanceTimersByTimeAsync(2000)
    })
    expect(registryRequest).toHaveBeenCalledTimes(1)

    // Poll triggers at 3 seconds and completes the flow.
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1100)
    })

    expect(registryRequest).toHaveBeenCalledTimes(2)
    expect(registryRequest).toHaveBeenLastCalledWith(
      "oauth/flows/flow-42/poll",
      "POST",
      undefined,
      undefined,
      expect.any(AbortSignal),
    )
    expect(toast.success).toHaveBeenCalledWith("registry.saved")
  })

  it("aborts auto-polling when the OAuth dialog is closed", async () => {
    vi.mocked(registryRequest).mockResolvedValueOnce({
      value: {
        flow_id: "flow-cancel",
        status: "pending",
        verify_url: "https://auth.example.org/device",
        user_code: "WXYZ-9999",
        interval: 2,
      },
      etag: "reg-v1",
      status: 201,
    })

    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    render(
      <QueryClientProvider client={client}>
        <ModelsPage />
      </QueryClientProvider>,
    )

    const loginBtn = await screen.findByRole("button", {
      name: "registry.login",
    })
    vi.useFakeTimers()

    await act(async () => {
      fireEvent.click(loginBtn)
      await Promise.resolve()
    })
    expect(screen.getByText("WXYZ-9999")).toBeInTheDocument()

    // Close dialog via Escape key before timer fires.
    await act(async () => {
      fireEvent.keyDown(document, { key: "Escape" })
      await vi.advanceTimersByTimeAsync(5000)
    })
    expect(registryRequest).toHaveBeenCalledTimes(1)
  })
})

describe("RegistryEditor translated labels", () => {
  it("uses registry.oauthToken instead of hardcoded text for token login", () => {
    render(
      <RegistryEditor
        registry={SAMPLE_REGISTRY}
        edit={{ kind: "login", account: SAMPLE_REGISTRY.accounts[0]! }}
        busy={false}
        close={vi.fn()}
        apply={vi.fn()}
      />,
    )
    expect(screen.getByLabelText("registry.oauthToken")).toBeInTheDocument()
  })

  it("translates all extended parameter labels", () => {
    const model: ModelInfo = {
      model_id: "m1",
      provider_id: "prov_oauth",
      provider_name: "OpenAI OAuth",
      protocol: "openai",
      auth_type: "oauth",
      upstream_id: "gpt-4o",
      name: "GPT-4o",
      enabled: true,
      eligible: ["chat"],
      problems: {},
      params: {},
      effective_params: {},
      parameters: [
        "request_timeout",
        "rpm",
        "streaming",
        "thinking_level",
        "max_tokens_field",
        "tool_schema_transform",
      ],
      parameter_rules: {
        streaming: { source: "default", choices: ["true", "false"] },
        thinking_level: { source: "default", choices: ["low", "high"] },
      },
    }
    render(
      <RegistryEditor
        registry={SAMPLE_REGISTRY}
        edit={{ kind: "params", model }}
        busy={false}
        close={vi.fn()}
        apply={vi.fn()}
      />,
    )
    for (const param of [
      "request_timeout",
      "rpm",
      "streaming",
      "thinking_level",
      "max_tokens_field",
      "tool_schema_transform",
    ]) {
      expect(screen.getByText(`registry.${param}`)).toBeInTheDocument()
    }
  })
})
