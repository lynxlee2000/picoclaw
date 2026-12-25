import {
  type RevisionStore,
  clearSharedConfigRevision,
  getSharedConfigRevision,
  recordConfigRevision,
  sharedConfigRevision,
} from "@/api/config-revision"
import { launcherFetch } from "@/api/http"
import { waitForOperation } from "@/api/models"

export {
  clearSharedConfigRevision,
  getSharedConfigRevision,
  recordConfigRevision,
}

function createSettingsClient(
  readPath = "/api/config",
  store: RevisionStore = { revision: "", generation: 0 },
) {
  return async function settingsFetch(
    path: string,
    init?: RequestInit,
  ): Promise<Response> {
    const method = (init?.method ?? "GET").toUpperCase()
    const write = method !== "GET"
    const headers = new Headers(init?.headers)
    if (write && !headers.has("If-Match")) {
      if (!store.revision) {
        const before = await launcherFetch(readPath)
        if (!before.ok) return before
        store.revision = before.headers.get("ETag") ?? ""
      }
      if (store.revision) headers.set("If-Match", store.revision)
    }
    const request = ++store.generation
    const response = await launcherFetch(path, { ...init, headers })
    if (response.ok) {
      const tag = response.headers.get("ETag")
      if (tag && request === store.generation) store.revision = tag
      if (write && response.status === 202) {
        const payload = (await response
          .clone()
          .json()
          .catch(() => ({}))) as {
          operation?: Parameters<typeof waitForOperation>[0]
        }
        if (payload.operation) {
          try {
            await waitForOperation(payload.operation)
          } catch (err) {
            if (request === store.generation) store.revision = ""
            throw err
          }
        }
      }
    }
    return response
  }
}

// Each editor keeps the revision it actually loaded. A conflict requires
// another read by that editor, never a blind resubmission with a fresh ETag.
export function settingsClient(readPath = "/api/config") {
  return createSettingsClient(readPath)
}

export const configFetch = createSettingsClient(
  "/api/config",
  sharedConfigRevision,
)

// A value and its version are one immutable editor baseline. Keep this pair
// in the query cache, never put the version in user-editable JSON.
export async function readEditorConfig(signal?: AbortSignal) {
  const response = await launcherFetch("/api/config", { signal })
  if (!response.ok) throw new Error("Failed to read configuration")
  const etag = response.headers.get("ETag")
  if (!etag) throw new Error("Missing configuration revision")
  recordConfigRevision(etag)
  return { value: (await response.json()) as Record<string, unknown>, etag }
}

export function isSettingsConflict(error: unknown) {
  return (
    error instanceof Error &&
    "status" in error &&
    (error.status === 412 || error.status === 428)
  )
}
