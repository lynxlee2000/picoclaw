import { configFetch } from "@/api/settings"

export interface ToolSupportItem {
  name: string
  description: string
  category: string
  config_key: string
  status: "enabled" | "disabled" | "blocked"
  reason_code?: string
  read_only?: boolean
  write_enabled?: boolean
}

interface ToolsResponse {
  tools: ToolSupportItem[]
}

interface ToolActionResponse {
  status: string
}

export interface WebSearchProviderOption {
  id: string
  label: string
  configured: boolean
  current: boolean
  requires_auth: boolean
}

export interface WebSearchProviderConfig {
  enabled: boolean
  max_results: number
  base_url?: string
  api_key?: string
  api_keys?: string[]
  model?: string
  api_key_set?: boolean
}

export interface WebSearchConfigResponse {
  provider: string
  current_service: string
  multi_concurrency: number
  prefer_native: boolean
  proxy?: string
  providers: WebSearchProviderOption[]
  settings: Record<string, WebSearchProviderConfig>
}

async function requestResponse(
  path: string,
  options?: RequestInit,
): Promise<Response> {
  const res = await configFetch(path, options)
  if (!res.ok) {
    let message = `API error: ${res.status} ${res.statusText}`
    try {
      const body = (await res.json()) as {
        error?: string
        errors?: string[]
      }
      if (Array.isArray(body.errors) && body.errors.length > 0) {
        message = body.errors.join("; ")
      } else if (typeof body.error === "string" && body.error.trim() !== "") {
        message = body.error
      }
    } catch {
      // ignore invalid body
    }
    throw Object.assign(new Error(message), { status: res.status })
  }
  return res
}

async function request<T>(path: string, options?: RequestInit): Promise<T> {
  const res = await requestResponse(path, options)
  return res.json() as Promise<T>
}

export async function getTools(): Promise<ToolsResponse> {
  return request<ToolsResponse>("/api/tools")
}

export async function setToolState(
  name: string,
  enabled: boolean,
  write?: boolean,
): Promise<ToolActionResponse> {
  const body: { enabled: boolean; write?: boolean } = { enabled }
  if (write !== undefined) {
    body.write = write
  }
  const res = await requestResponse(
    `/api/tools/${encodeURIComponent(name)}/state`,
    {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    },
  )
  return (await res
    .json()
    .catch(() => ({ status: "ok" }))) as ToolActionResponse
}

export async function getWebSearchConfig(): Promise<WebSearchConfigResponse> {
  return request<WebSearchConfigResponse>("/api/tools/web-search-config")
}

export async function updateWebSearchConfig(
  payload: WebSearchConfigResponse,
): Promise<WebSearchConfigResponse> {
  const res = await requestResponse("/api/tools/web-search-config", {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(payload),
  })
  const body = (await res.json().catch(() => null)) as
    (WebSearchConfigResponse & Record<string, unknown>) | null
  if (
    res.status === 202 ||
    !body ||
    typeof body !== "object" ||
    !("settings" in body)
  ) {
    return getWebSearchConfig()
  }
  return body
}
