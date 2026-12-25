import { act, renderHook, waitFor } from "@testing-library/react"
import { toast } from "sonner"
import { beforeEach, describe, expect, it, vi } from "vitest"

import {
  type ModelInfo,
  RegistryError,
  getModels,
  setDefaultModel,
} from "@/api/models"
import { showSaveSuccessOrRestartToast } from "@/lib/restart-required"
import { refreshGatewayState } from "@/store/gateway"

import { useChatModels } from "./use-chat-models"

vi.mock("react-i18next", () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}))
vi.mock("sonner", () => ({
  toast: {
    error: vi.fn(),
    success: vi.fn(),
  },
}))
vi.mock("@/api/models", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/api/models")>()
  return {
    ...actual,
    getModels: vi.fn(),
    setDefaultModel: vi.fn(),
  }
})
vi.mock("@/store/gateway", () => ({
  refreshGatewayState: vi.fn(),
}))
vi.mock("@/lib/restart-required", () => ({
  showSaveSuccessOrRestartToast: vi.fn(),
}))

const MODEL_A: ModelInfo = {
  model_id: "mdl_alpha_111111",
  provider_id: "prov_1",
  provider_name: "OpenAI",
  protocol: "openai",
  auth_type: "api_key",
  upstream_id: "gpt-4o",
  name: "GPT-4o",
  enabled: true,
  eligible: ["chat"],
  problems: {},
  params: {},
  effective_params: {},
  parameters: [],
  parameter_rules: {},
}

const MODEL_B: ModelInfo = {
  ...MODEL_A,
  model_id: "mdl_beta_222222",
  upstream_id: "gpt-4.1",
  name: "GPT-4.1",
}

beforeEach(() => {
  vi.clearAllMocks()
  vi.mocked(refreshGatewayState).mockResolvedValue({
    status: "running",
    canStart: true,
    restartRequired: false,
  })
})

describe("useChatModels", () => {
  it("shows modelLabel instead of opaque model_id in the success toast", async () => {
    vi.mocked(getModels)
      .mockResolvedValueOnce({
        default_model: MODEL_A.model_id,
        fallback_chain: [],
        models: [MODEL_A, MODEL_B],
        etag: "rev-1",
      })
      .mockResolvedValueOnce({
        default_model: MODEL_B.model_id,
        fallback_chain: [],
        models: [MODEL_A, MODEL_B],
        etag: "rev-2",
      })
    vi.mocked(setDefaultModel).mockResolvedValueOnce("applied")

    const { result } = renderHook(() => useChatModels({ isConnected: true }))
    await waitFor(() => {
      expect(result.current.defaultModelName).toBe(MODEL_A.model_id)
    })

    await act(async () => {
      await result.current.handleSetDefault(MODEL_B.model_id)
    })

    expect(showSaveSuccessOrRestartToast).toHaveBeenCalledWith(
      expect.any(Function),
      "models.defaultChangeSuccess",
      "OpenAI · gpt-4.1 · 222222",
      false,
    )
  })

  it("refreshes models and ETag after a 412 conflict so the user can retry", async () => {
    vi.mocked(getModels)
      .mockResolvedValueOnce({
        default_model: MODEL_A.model_id,
        fallback_chain: [],
        models: [MODEL_A, MODEL_B],
        etag: "rev-stale",
      })
      .mockResolvedValueOnce({
        default_model: MODEL_A.model_id,
        fallback_chain: [],
        models: [MODEL_A, MODEL_B],
        etag: "rev-fresh",
      })
      .mockResolvedValueOnce({
        default_model: MODEL_B.model_id,
        fallback_chain: [],
        models: [MODEL_A, MODEL_B],
        etag: "rev-next",
      })
    vi.mocked(setDefaultModel)
      .mockRejectedValueOnce(new RegistryError(412, "config_changed"))
      .mockResolvedValueOnce("applied")

    const { result } = renderHook(() => useChatModels({ isConnected: true }))
    await waitFor(() => {
      expect(result.current.defaultModelName).toBe(MODEL_A.model_id)
    })

    await act(async () => {
      await result.current.handleSetDefault(MODEL_B.model_id)
    })
    expect(toast.error).toHaveBeenCalledWith("registry.conflict")

    // Wait for the conflict-triggered reload to finish before retrying.
    await waitFor(() => {
      expect(getModels).toHaveBeenCalledTimes(2)
    })

    await act(async () => {
      await result.current.handleSetDefault(MODEL_B.model_id)
    })
    expect(setDefaultModel).toHaveBeenLastCalledWith(
      MODEL_B.model_id,
      "rev-fresh",
    )
  })
})
