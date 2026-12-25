import { afterEach, describe, expect, it, vi } from "vitest"

import { getChannelConfig, patchAppConfig } from "./channels"
import { getMCPDashboard, updateMCPServerSettings } from "./mcp"
import { clearSharedConfigRevision, isSettingsConflict } from "./settings"
import { type SubagentDashboard, updateSubagents } from "./subagents"
import { setToolState } from "./tools"

afterEach(() => {
  clearSharedConfigRevision()
  vi.unstubAllGlobals()
})

function jsonResponse(body: unknown, etag?: string, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: {
      "content-type": "application/json",
      ...(etag ? { ETag: etag } : {}),
    },
  })
}

describe("shared configuration ETag synchronization", () => {
  it("shares the latest ETag across channels, config patches, MCP, and tools", async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        jsonResponse(
          { config: {}, configured_secrets: [], config_key: "telegram" },
          '"rev-1"',
        ),
      )
      .mockResolvedValueOnce(jsonResponse({ status: "ok" }, '"rev-2"'))
      .mockResolvedValueOnce(
        jsonResponse(
          { enabled: true, runtime_available: true, servers: [] },
          '"rev-2"',
        ),
      )
      .mockResolvedValueOnce(jsonResponse({ status: "ok" }, '"rev-3"'))
      .mockResolvedValueOnce(jsonResponse({ status: "ok" }, '"rev-4"'))
    vi.stubGlobal("fetch", fetchMock)

    await getChannelConfig("telegram")
    const patchRes = await patchAppConfig({
      channel_list: { telegram: { enabled: true } },
    })
    expect(patchRes.etag).toBe('"rev-2"')
    expect(
      new Headers((fetchMock.mock.calls[1]?.[1] as RequestInit).headers).get(
        "If-Match",
      ),
    ).toBe('"rev-1"')

    await getMCPDashboard()
    await updateMCPServerSettings("demo", { enabled: false })
    expect(
      new Headers((fetchMock.mock.calls[3]?.[1] as RequestInit).headers).get(
        "If-Match",
      ),
    ).toBe('"rev-2"')

    await setToolState("exec", true)
    expect(
      new Headers((fetchMock.mock.calls[4]?.[1] as RequestInit).headers).get(
        "If-Match",
      ),
    ).toBe('"rev-3"')
  })

  it("reloads GET /api/agents/subagents when PUT returns HTTP 200 with a ConfigEnvelope", async () => {
    const dashboard: SubagentDashboard = {
      tools: { subagent: true, spawn: true, spawn_status: true },
      limits: {
        max_depth: 2,
        max_concurrent: 4,
        concurrency_timeout_sec: 30,
        default_timeout_minutes: 10,
        default_token_budget: 0,
      },
      agents: [
        {
          id: "main",
          default: true,
          workspace: "~/.picoclaw/workspace",
          allow_agents: [],
        },
      ],
      configured: true,
    }
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(jsonResponse({}, '"sub-v1"'))
      .mockResolvedValueOnce(
        jsonResponse(
          {
            config: {},
            etag: '"sub-v2"',
            version: 2,
            operation: { status: "applied" },
          },
          '"sub-v2"',
          200,
        ),
      )
      .mockResolvedValueOnce(jsonResponse(dashboard, '"sub-v2"', 200))
    vi.stubGlobal("fetch", fetchMock)

    const result = await updateSubagents({
      tools: dashboard.tools,
      limits: dashboard.limits,
      agents: [{ id: "main", allow_agents: [] }],
    })

    expect(result.agents).toHaveLength(1)
    expect(result.agents[0]?.id).toBe("main")
    expect(fetchMock.mock.calls[2]?.[0]).toBe("/api/agents/subagents")
  })

  it("marks MCP PATCH 412 errors as settings conflicts", async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(jsonResponse({}, '"mcp-v1"'))
      .mockResolvedValueOnce(
        jsonResponse({ error: "config_changed" }, '"mcp-v2"', 412),
      )
    vi.stubGlobal("fetch", fetchMock)

    let caught: unknown
    try {
      await updateMCPServerSettings("demo", { enabled: true })
    } catch (err) {
      caught = err
    }
    expect(isSettingsConflict(caught)).toBe(true)
  })
})
