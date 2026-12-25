import { launcherFetch } from "@/api/http"
import { configFetch } from "@/api/settings"

export type ChannelConfig = Record<string, unknown>
export type AppConfig = Record<string, unknown>

export interface SupportedChannel {
  name: string
  display_name?: string
  config_key: string
  variant?: string
}

export interface ChannelConfigResponse {
  config: ChannelConfig
  configured_secrets: string[]
  config_key: string
  variant?: string
}

interface ChannelsCatalogResponse {
  channels: SupportedChannel[]
}

interface ConfigActionResponse {
  status: string
  errors?: string[]
  etag?: string
}

const BASE_URL = ""

function usesConfigRevision(path: string): boolean {
  return (
    path.startsWith("/api/config") ||
    (path.startsWith("/api/channels/") && path.endsWith("/config"))
  )
}

async function requestWithResponse<T>(
  path: string,
  options?: RequestInit,
): Promise<{ data: T; response: Response }> {
  const res = await (usesConfigRevision(path) ? configFetch : launcherFetch)(
    `${BASE_URL}${path}`,
    options,
  )
  if (!res.ok) {
    let message = `API error: ${res.status} ${res.statusText}`
    try {
      const body = (await res.json()) as {
        error?: string
        errors?: string[]
        status?: string
      }
      if (Array.isArray(body.errors) && body.errors.length > 0) {
        message = body.errors.join("; ")
      } else if (typeof body.error === "string" && body.error.trim() !== "") {
        message = body.error
      }
    } catch {
      // Keep default fallback message if response body is not JSON.
    }
    throw Object.assign(new Error(message), { status: res.status })
  }
  return { data: (await res.json()) as T, response: res }
}

async function request<T>(path: string, options?: RequestInit): Promise<T> {
  const { data } = await requestWithResponse<T>(path, options)
  return data
}

export async function getChannelsCatalog(): Promise<ChannelsCatalogResponse> {
  return request<ChannelsCatalogResponse>("/api/channels/catalog")
}

export async function getAppConfig(): Promise<AppConfig> {
  return request<AppConfig>("/api/config")
}

export async function getChannelConfig(
  channelName: string,
): Promise<ChannelConfigResponse> {
  return request<ChannelConfigResponse>(
    `/api/channels/${encodeURIComponent(channelName)}/config`,
  )
}

export async function patchAppConfig(
  patch: Record<string, unknown>,
  revision?: string,
): Promise<ConfigActionResponse> {
  const { data, response } = await requestWithResponse<ConfigActionResponse>(
    "/api/config",
    {
      method: "PATCH",
      headers: {
        "Content-Type": "application/json",
        ...(revision ? { "If-Match": revision } : {}),
      },
      body: JSON.stringify(patch),
    },
  )
  const etag =
    response.headers.get("ETag") ||
    (typeof data.etag === "string" && data.etag ? data.etag : undefined)
  return etag ? { ...data, etag } : data
}

export async function resetAppConfig(
  revision?: string,
): Promise<ConfigActionResponse> {
  const { data, response } = await requestWithResponse<ConfigActionResponse>(
    "/api/config/reset",
    {
      method: "POST",
      headers: revision ? { "If-Match": revision } : undefined,
    },
  )
  const etag =
    response.headers.get("ETag") ||
    (typeof data.etag === "string" && data.etag ? data.etag : undefined)
  return etag ? { ...data, etag } : data
}

// WeChat QR login flow API

export interface WeixinFlowResponse {
  flow_id: string
  status: "wait" | "scaned" | "confirmed" | "expired" | "error"
  qr_data_uri?: string
  account_id?: string
  error?: string
}

export interface WecomFlowResponse {
  flow_id: string
  status: "wait" | "scaned" | "confirmed" | "expired" | "error"
  qr_data_uri?: string
  bot_id?: string
  error?: string
}

export async function startWeixinFlow(): Promise<WeixinFlowResponse> {
  return request<WeixinFlowResponse>("/api/weixin/flows", { method: "POST" })
}

export async function pollWeixinFlow(
  flowID: string,
): Promise<WeixinFlowResponse> {
  return request<WeixinFlowResponse>(
    `/api/weixin/flows/${encodeURIComponent(flowID)}`,
  )
}

export async function startWecomFlow(): Promise<WecomFlowResponse> {
  return request<WecomFlowResponse>("/api/wecom/flows", { method: "POST" })
}

export async function pollWecomFlow(
  flowID: string,
): Promise<WecomFlowResponse> {
  return request<WecomFlowResponse>(
    `/api/wecom/flows/${encodeURIComponent(flowID)}`,
  )
}

export type { ChannelsCatalogResponse, ConfigActionResponse }
