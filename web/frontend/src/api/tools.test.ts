import { afterEach, describe, expect, it, vi } from "vitest"

import { clearSharedConfigRevision } from "./settings"
import {
  type WebSearchConfigResponse,
  getTools,
  getWebSearchConfig,
  setToolState,
  updateWebSearchConfig,
} from "./tools"

afterEach(() => {
  clearSharedConfigRevision()
  vi.unstubAllGlobals()
})

function jsonResponse(body: unknown, etag = '"rev-1"', status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: {
      "content-type": "application/json",
      ...(etag ? { ETag: etag } : {}),
    },
  })
}

const SAMPLE_WEB_SEARCH: WebSearchConfigResponse = {
  provider: "tavily",
  current_service: "tavily",
  multi_concurrency: 2,
  prefer_native: false,
  providers: [],
  settings: {},
}

describe("tools API with ETag / If-Match", () => {
  it("reads ETag from getTools and sends If-Match with optional self write flag", async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(jsonResponse({ tools: [] }, '"tools-v1"'))
      .mockResolvedValueOnce(jsonResponse({ status: "ok" }, '"tools-v2"'))
    vi.stubGlobal("fetch", fetchMock)

    await getTools()
    await setToolState("self", true, true)

    const [url, init] = fetchMock.mock.calls[1] as [string, RequestInit]
    expect(url).toBe("/api/tools/self/state")
    expect(init.method).toBe("PUT")
    expect(new Headers(init.headers).get("If-Match")).toBe('"tools-v1"')
    expect(JSON.parse(String(init.body))).toEqual({
      enabled: true,
      write: true,
    })
  })

  it("omits write for regular tool toggles and preflights ETag when cold", async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(jsonResponse({}, '"cfg-v1"'))
      .mockResolvedValueOnce(jsonResponse({ status: "ok" }, '"cfg-v2"'))
    vi.stubGlobal("fetch", fetchMock)

    await setToolState("exec", false)

    expect(fetchMock.mock.calls[0]?.[0]).toBe("/api/config")
    const [url, init] = fetchMock.mock.calls[1] as [string, RequestInit]
    expect(url).toBe("/api/tools/exec/state")
    expect(new Headers(init.headers).get("If-Match")).toBe('"cfg-v1"')
    expect(JSON.parse(String(init.body))).toEqual({ enabled: false })
  })

  it("reads ETag from getWebSearchConfig, sends If-Match on PUT, and reloads if response is ConfigEnvelope", async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(jsonResponse(SAMPLE_WEB_SEARCH, '"ws-v1"'))
      .mockResolvedValueOnce(
        jsonResponse({ config: {}, etag: '"ws-v2"', version: 2 }, '"ws-v2"'),
      )
      .mockResolvedValueOnce(
        jsonResponse({ ...SAMPLE_WEB_SEARCH, multi_concurrency: 4 }, '"ws-v2"'),
      )
    vi.stubGlobal("fetch", fetchMock)

    await getWebSearchConfig()
    const updated = await updateWebSearchConfig({
      ...SAMPLE_WEB_SEARCH,
      multi_concurrency: 4,
    })

    const [url, init] = fetchMock.mock.calls[1] as [string, RequestInit]
    expect(url).toBe("/api/tools/web-search-config")
    expect(init.method).toBe("PUT")
    expect(new Headers(init.headers).get("If-Match")).toBe('"ws-v1"')
    expect(updated.multi_concurrency).toBe(4)
  })
})
