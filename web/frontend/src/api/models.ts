import { launcherFetch } from "@/api/http"

export const purposes = [
  "chat",
  "vision",
  "image_generation",
  "transcription",
  "tts",
  "video",
] as const
export type Purpose = (typeof purposes)[number]
export type Params = Record<string, number | string | boolean | null>
export interface Account {
  provider_id: string
  name: string
  protocol: string
  api_base: string
  auth_type: "api_key" | "none" | "oauth"
  configured: boolean
  model_count: number
  enabled_count: number
  can_fetch: boolean
}
export interface ModelInfo {
  model_id: string
  provider_id: string
  provider_name: string
  protocol: string
  auth_type: Account["auth_type"]
  upstream_id: string
  name: string
  enabled: boolean
  missing?: boolean
  eligible: Purpose[]
  problems: Partial<Record<Purpose, string>>
  upstream_evidence?: Partial<Record<Purpose, boolean>>
  gateway_evidence?: Partial<Record<Purpose, boolean>>
  declarations?: Partial<Record<Purpose, { document: string }>>
  params: Params
  effective_params: Params
  parameters: string[]
  parameter_rules: Record<
    string,
    {
      source: "default" | "global" | "model"
      minimum?: number
      maximum?: number
      choices?: string[]
    }
  >
  fallbacks?: string[]
}

export interface ModelProviderOption {
  id: string
  display_name?: string
  icon_slug?: string
  domain?: string
  default_api_base: string
  empty_api_key_allowed: boolean
  create_allowed: boolean
  default_model_allowed: boolean
  supports_fetch?: boolean
  default_auth_method?: string
  auth_method_locked?: boolean
  local?: boolean
  priority?: number
  common_models?: string[]
  aliases?: string[]
}

export interface DefaultChain {
  default_model: string
  fallback_chain: string[]
}
export interface ModelsListResponse extends DefaultChain {
  models: ModelInfo[]
  etag: string
}
export interface Registry extends ModelsListResponse {
  accounts: Account[]
  protocols: ModelProviderOption[]
  secure_storage: boolean
  global: Params
  vision: string
  image: string
  generate: boolean
}
export interface Impact {
  preview_id?: string
  model_count: number
  references: { model_id: string; purpose: string; path: string }[]
}
interface Operation {
  status: string
  operation_id: string
  error?: string
}
interface ConfigRead {
  config: {
    model_registry: { global_params: Params }
    agents: { defaults: { auxiliary?: { vision?: string } } }
    tools: { image_generate?: { enabled?: boolean; model_name?: string } }
  }
  operation?: Operation
}

export class RegistryError extends Error {
  readonly status: number
  readonly code: string
  readonly paths: string[]
  constructor(status: number, code: string, paths: string[] = []) {
    super([code, ...paths].join(" · "))
    this.status = status
    this.code = code
    this.paths = paths
  }
}
export async function registryRequest<T>(
  route: string,
  method = "GET",
  body?: unknown,
  etag?: string,
) {
  const res = await launcherFetch("/api/" + route, {
    method,
    headers: {
      ...(body !== undefined ? { "Content-Type": "application/json" } : {}),
      ...(etag ? { "If-Match": etag } : {}),
    },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  if (!res.ok) {
    const problem = await res.json().catch(() => ({}))
    throw new RegistryError(
      res.status,
      problem.error || "request_failed",
      problem.references?.map((r: { path: string }) => r.path) ??
        (problem.field ? [problem.field] : []),
    )
  }
  return {
    value: res.status === 204 ? (undefined as T) : ((await res.json()) as T),
    etag: res.headers.get("ETag") || "",
    status: res.status,
  }
}

function requireSameRevision(...tags: string[]) {
  if (!tags[0] || tags.some((tag) => tag !== tags[0]))
    throw new RegistryError(412, "config_changed")
  return tags[0]
}

export function eligibleModels(models: ModelInfo[], purpose: Purpose) {
  return models.filter((m) => m.enabled && m.eligible.includes(purpose))
}
export function modelLabel(m: ModelInfo) {
  return m.provider_name + " · " + m.upstream_id + " · " + m.model_id.slice(-6)
}
export async function getModels(): Promise<ModelsListResponse> {
  const [models, chain] = await Promise.all([
    registryRequest<ModelInfo[]>("models"),
    registryRequest<DefaultChain>("models/default-chain"),
  ])
  return {
    ...chain.value,
    models: models.value,
    etag: requireSameRevision(models.etag, chain.etag),
  }
}
export async function getRegistry(): Promise<Registry> {
  const [models, accounts, protocols, config] = await Promise.all([
    getModels(),
    registryRequest<Account[]>("providers"),
    registryRequest<Pick<Registry, "protocols" | "secure_storage">>(
      "model-protocols",
    ),
    registryRequest<ConfigRead>("settings/config"),
  ])
  requireSameRevision(models.etag, accounts.etag, config.etag)
  const value = config.value.config
  return {
    ...models,
    accounts: accounts.value,
    ...protocols.value,
    global: value.model_registry.global_params,
    vision: value.agents.defaults.auxiliary?.vision ?? "",
    image: value.tools.image_generate?.model_name ?? "",
    generate: value.tools.image_generate?.enabled ?? false,
  }
}
export async function waitForOperation(operation?: Operation) {
  let op = operation
  const deadline = Date.now() + 60000
  while (op && (op.status === "applying" || op.status === "restoring")) {
    if (Date.now() > deadline) throw new RegistryError(504, "apply_unknown")
    await new Promise((resolve) => setTimeout(resolve, 250))
    op = (
      await registryRequest<Operation>(
        "config/operations/" + encodeURIComponent(op.operation_id),
      )
    ).value
  }
  if (op && !["applied", "pending_start"].includes(op.status))
    throw new RegistryError(409, op.error ?? op.status)
  return op?.status
}
export async function writeRegistry(
  route: string,
  method: string,
  body: unknown,
  etag: string,
) {
  if (!etag) throw new RegistryError(428, "config_revision_required")
  const reply = await registryRequest<ConfigRead>(route, method, body, etag)
  return waitForOperation(reply.value?.operation)
}
export async function setDefaultModel(id: string, etag: string) {
  return writeRegistry("models/default", "POST", { model_id: id }, etag)
}
export function updateDefaultChain(
  primary: string,
  ids: string[],
  etag: string,
) {
  return writeRegistry(
    "models/default-chain",
    "PUT",
    {
      default_model: primary,
      fallback_chain: primary ? ids.filter((id) => id !== primary) : [],
    },
    etag,
  )
}
