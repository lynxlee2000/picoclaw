import { launcherFetch } from "@/api/http"
import { waitForOperation } from "@/api/models"

// Each editor keeps the revision it actually loaded. A conflict requires
// another read by that editor, never a blind resubmission with a fresh ETag.
export function settingsClient(readPath = "/api/config") {
  let revision = ""
  let generation = 0
  return async function settingsFetch(
    path: string,
    init?: RequestInit,
  ): Promise<Response> {
    const method = (init?.method ?? "GET").toUpperCase()
    const write = method !== "GET"
    const headers = new Headers(init?.headers)
    if (write && !headers.has("If-Match")) {
      if (!revision) {
        const before = await launcherFetch(readPath)
        if (!before.ok) return before
        revision = before.headers.get("ETag") ?? ""
      }
      if (revision) headers.set("If-Match", revision)
    }
    const request = ++generation
    const response = await launcherFetch(path, { ...init, headers })
    if (response.ok) {
      const tag = response.headers.get("ETag")
      if (tag && request === generation) revision = tag
      if (write && response.status === 202) {
        const { operation } = await response.clone().json()
        if (operation) await waitForOperation(operation)
      }
    }
    return response
  }
}
export const configFetch = settingsClient()

// A value and its version are one immutable editor baseline. Keep this pair
// in the query cache, never put the version in user-editable JSON.
export async function readEditorConfig(signal?: AbortSignal) {
  const response = await launcherFetch("/api/config", { signal })
  if (!response.ok) throw new Error("Failed to read configuration")
  const etag = response.headers.get("ETag")
  if (!etag) throw new Error("Missing configuration revision")
  return { value: (await response.json()) as Record<string, unknown>, etag }
}

export function isSettingsConflict(error: unknown) {
  return (
    error instanceof Error &&
    "status" in error &&
    (error.status === 412 || error.status === 428)
  )
}
