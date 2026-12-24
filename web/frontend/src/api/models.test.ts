import { afterEach, describe, expect, it, vi } from "vitest"

import {
  type ModelInfo,
  eligibleModels,
  getModels,
  modelLabel,
  updateDefaultChain,
  writeRegistry,
} from "./models"
import { settingsClient } from "./settings"

const item = {
  provider_id: "p-A",
  model_id: "m-first",
  provider_name: "Account",
  upstream_id: "Org/Model",
  enabled: true,
  eligible: ["chat"],
  upstream_evidence: { vision: false },
  params: {},
  effective_params: {},
  parameters: [],
  parameter_rules: {},
  problems: { vision: "capability_denied" },
  name: "One",
  auth_type: "api_key",
  protocol: "openai",
} satisfies ModelInfo
const json = (data: unknown, tag = "A", status = 200) =>
  new Response(JSON.stringify(data), {
    status,
    headers: { "Content-Type": "application/json", ETag: tag },
  })

afterEach(() => vi.unstubAllGlobals())

describe("account-scoped model management", () => {
  it("uses stable IDs and excludes disabled, unknown and text-only models from vision", () => {
    const b = { ...item, model_id: "m-second", provider_id: "p-B" }
    const vision: ModelInfo = {
      ...b,
      upstream_evidence: {},
      eligible: ["vision"],
    }
    expect(eligibleModels([item, b], "chat").map((m) => m.model_id)).toEqual([
      "m-first",
      "m-second",
    ])
    expect(modelLabel(item)).not.toBe(modelLabel(b))
    expect(
      eligibleModels(
        [item, vision, { ...vision, enabled: false }, { ...b, eligible: [] }],
        "vision",
      ),
    ).toEqual([vision])
  })
  it("rejects inconsistent snapshots without combining registries and references", async () => {
    const fn = vi
      .fn()
      .mockResolvedValueOnce(json([item], "A"))
      .mockResolvedValueOnce(
        json({ default_model: "", fallback_chain: [] }, "B"),
      )
    vi.stubGlobal("fetch", fn)
    await expect(getModels()).rejects.toMatchObject({ status: 412 })
  })
  it("clears the entire chain in a single versioned request", async () => {
    const fn = vi
      .fn()
      .mockResolvedValue(json({ operation: { status: "applied" } }))
    vi.stubGlobal("fetch", fn)
    await updateDefaultChain("", ["m-first"], "version")
    const [path, init] = fn.mock.calls[0]
    expect(path).toBe("/api/models/default-chain")
    expect(new Headers(init.headers).get("If-Match")).toBe("version")
    expect(JSON.parse(init.body)).toEqual({
      default_model: "",
      fallback_chain: [],
    })
  })
  it("does not resend stale changes", async () => {
    const fn = vi
      .fn()
      .mockResolvedValue(json({ error: "config_changed" }, "new", 412))
    vi.stubGlobal("fetch", fn)
    await expect(
      writeRegistry("models/by-id/m-first", "PATCH", { enabled: false }, "old"),
    ).rejects.toMatchObject({ status: 412 })
    expect(fn).toHaveBeenCalledOnce()
  })
  it("keeps separate revisions for editors, including overlapping writes", async () => {
    const a = settingsClient(),
      b = settingsClient()
    const fn = vi
      .fn()
      .mockResolvedValueOnce(json({}, "first"))
      .mockResolvedValueOnce(json({}, "second"))
      .mockResolvedValueOnce(json({}, "latest", 412))
    vi.stubGlobal("fetch", fn)
    await a("/api/config")
    await b("/api/config")
    const result = await a("/api/config", { method: "PATCH", body: "{}" })
    expect(result.status).toBe(412)
    expect(new Headers(fn.mock.calls[2][1].headers).get("If-Match")).toBe(
      "first",
    )
  })
  it("does not report a rolled back revision as applied", async () => {
    const fn = vi
      .fn()
      .mockResolvedValueOnce(
        json(
          { operation: { status: "applying", operation_id: "change" } },
          "B",
          202,
        ),
      )
      .mockResolvedValueOnce(
        json({ status: "rolled_back", error: "reload_failed" }),
      )
    vi.stubGlobal("fetch", fn)
    await expect(
      writeRegistry("providers", "POST", { name: "X" }, "A"),
    ).rejects.toMatchObject({ code: "reload_failed" })
    expect(fn.mock.calls[1][0]).toBe("/api/config/operations/change")
  })
})
