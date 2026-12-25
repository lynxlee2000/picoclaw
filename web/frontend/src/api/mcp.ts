import { launcherFetch } from "@/api/http"
import { configFetch } from "@/api/settings"

export type MCPConnectionStatus =
  "connected" | "error" | "disconnected" | "connecting" | "idle" | "disabled"

export interface MCPToolParameter {
  name: string
  type?: string
  required: boolean
  description?: string
}

export interface MCPTool {
  name: string
  description?: string
  parameters: MCPToolParameter[]
}

export interface MCPServer {
  oauth_enabled?: boolean
  oauth_saved?: boolean
  name: string
  enabled: boolean
  configured_enabled: boolean
  deferred: boolean
  transport: string
  status: MCPConnectionStatus
  command?: string
  launch_command?: string
  args: string[]
  error?: string
  tool_count: number
  tools: MCPTool[]
}

export interface MCPDashboardResponse {
  enabled: boolean
  runtime_available: boolean
  servers: MCPServer[]
}

const REDACTED = "********"

export function redactMCPText(value: string | undefined): string {
  if (!value) return ""
  return value
    .replace(
      /((?:api[_-]?key|token|secret|auth(?:orization)?|pass(?:word)?|pwd|credential|dsn|database[_-]?url|db[_-]?(?:url|uri)|connection[_-]?(?:string|uri)|postgres(?:ql)?[_-]?url|mongo(?:db)?[_-]?uri|redis[_-]?url)\s*[=:]\s*)([^\s,;&]+)/gi,
      `$1${REDACTED}`,
    )
    .replace(
      /(--[^\s=]*(?:key|token|secret|auth|pass|pwd|credential|dsn|database[_-]?url|db[_-]?(?:url|uri)|connection[_-]?(?:string|uri)|postgres(?:ql)?[_-]?url|mongo(?:db)?[_-]?uri|redis[_-]?url)[^\s=]*(?:=|\s+))([^\s]+)/gi,
      `$1${REDACTED}`,
    )
    .replace(
      /\b(?:sk-[a-z0-9_-]{4,}|gh[pousr]_[a-z0-9_]{8,}|bearer\s+[a-z0-9._~+/=-]{8,})\b/gi,
      REDACTED,
    )
    .replace(
      /(?:jdbc:)?(?:postgres(?:ql)?|mysql|mariadb|mongodb(?:\+srv)?|redis|rediss|mssql|sqlserver):\/\/[^\s]+/gi,
      REDACTED,
    )
}

function sanitizeResponse(data: MCPDashboardResponse): MCPDashboardResponse {
  return {
    ...data,
    servers: (data.servers ?? []).map((server) => ({
      ...server,
      transport: redactMCPText(server.transport),
      command: redactMCPText(server.command),
      launch_command: redactMCPText(server.launch_command),
      args: (server.args ?? []).map(redactMCPText),
      error: redactMCPText(server.error),
      tools: (server.tools ?? []).map((tool) => ({
        ...tool,
        name: redactMCPText(tool.name),
        description: redactMCPText(tool.description),
        parameters: (tool.parameters ?? []).map((parameter) => ({
          ...parameter,
          name: redactMCPText(parameter.name),
          type: redactMCPText(parameter.type),
          description: redactMCPText(parameter.description),
        })),
      })),
    })),
  }
}

export async function getMCPDashboard(): Promise<MCPDashboardResponse> {
  const response = await configFetch("/api/agents/mcp")
  if (!response.ok) {
    throw new Error(`API error: ${response.status} ${response.statusText}`)
  }
  return sanitizeResponse((await response.json()) as MCPDashboardResponse)
}

async function patchMCPConfig(patch: object): Promise<void> {
  const response = await configFetch("/api/config", {
    method: "PATCH",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ tools: { mcp: patch } }),
  })
  if (response.ok) return

  let message = `API error: ${response.status} ${response.statusText}`
  const detail = await response.text().catch(() => "")
  if (detail.trim()) {
    try {
      const body = JSON.parse(detail) as {
        error?: string
        errors?: string[]
      }
      if (Array.isArray(body.errors) && body.errors.length > 0) {
        message = body.errors.join("; ")
      } else if (typeof body.error === "string" && body.error.trim() !== "") {
        message = body.error
      } else {
        message = detail.trim()
      }
    } catch {
      message = detail.trim()
    }
  }
  throw Object.assign(new Error(message), { status: response.status })
}

async function patchMCPServers(
  servers: Record<string, unknown>,
): Promise<void> {
  return patchMCPConfig({ servers })
}

export type MCPServerTransport = "stdio" | "http" | "sse"

export interface MCPServerConfigInput {
  enabled: boolean
  deferred?: boolean
  type: MCPServerTransport
  command?: string
  args?: string[]
  env?: Record<string, string>
  env_file?: string
  inherit_env?: boolean
  url?: string
  headers?: Record<string, string>
}

export interface MCPDiscoverySettings {
  enabled: boolean
  ttl?: number
  max_search_results?: number
}

export interface MCPRuntimeSettings {
  enabled: boolean
  discovery: MCPDiscoverySettings
}

export function installMCPServer(
  name: string,
  server: MCPServerConfigInput,
): Promise<void> {
  return patchMCPConfig({ enabled: true, servers: { [name]: server } })
}

export function updateMCPRuntimeSettings(
  settings: MCPRuntimeSettings,
): Promise<void> {
  return patchMCPConfig(settings)
}

export function updateMCPServer(
  name: string,
  server: Record<string, unknown>,
): Promise<void> {
  return patchMCPServers({ [name]: server })
}

export function updateMCPServerSettings(
  name: string,
  settings: { enabled?: boolean; deferred?: boolean | null },
): Promise<void> {
  return updateMCPServer(name, settings)
}

export function removeMCPServer(name: string): Promise<void> {
  return patchMCPServers({ [name]: null })
}

export async function reconnectMCPServer(name: string): Promise<void> {
  const response = await launcherFetch("/api/agents/mcp/reconnect", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ server: name }),
  })
  if (response.ok) return

  const detail = await response.text().catch(() => "")
  throw new Error(
    detail.trim() || `API error: ${response.status} ${response.statusText}`,
  )
}

export interface MCPLogin {
  flow_id: string
  status: "pending" | "success" | "error" | "cancelled"
  auth_url?: string
}

export class MCPOAuthError extends Error {
  status: number
  code: string
  constructor(status: number, code: string, message: string) {
    super(message)
    this.status = status
    this.code = code
  }
}

export async function mcpOAuth(
  server: string,
  action: "login" | "logout" | "poll" | "cancel",
  flow_id?: string,
  callback?: string,
  signal?: AbortSignal,
): Promise<MCPLogin> {
  const res = await launcherFetch("/api/oauth/mcp/" + action, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ server, flow_id, callback, client: "web" }),
    signal,
  })
  if (!res.ok) {
    const body = (await res.json().catch(() => null)) as {
      error?: string
      message?: string
    } | null
    const code = body?.error ?? ""
    const msg = body?.message || code || `MCP OAuth failed (${res.status})`
    throw new MCPOAuthError(res.status, code, msg)
  }
  return res.json()
}
