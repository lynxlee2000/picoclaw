import type { ActionMessage, AgentToRendererMessage } from "@a2ui/web_core/v1_0"

export const basicID =
  "https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json"
export const legacyCustomID = "https://picoclaw.io/a2ui/v1/catalog.json"
export const customID = "https://picoclaw.io/a2ui/v2/catalog.json"
export const mcpID =
  "https://a2ui.org/specification/v1_0/catalogs/mcp/catalog.json"
export const capabilities = {
  "1.0": { supportedCatalogIds: [basicID, customID, mcpID, legacyCustomID] },
}
export type SurfaceVersion = {
  revision: string
  a2ui_operations: AgentToRendererMessage[]
}
export type SurfaceContent = SurfaceVersion & {
  versions?: SurfaceVersion[]
  pendingActions?: string[]
  fallback?: string
}
export type SurfaceAction = ActionMessage

// Routing guard only. MessageProcessor validates the complete message and
// catalog before mounting any components.
export function surfaceOperation(id: string, content: SurfaceContent) {
  const ops = content?.a2ui_operations
  if (!Array.isArray(ops) || !ops.length || !content.revision) return
  let index = 0
  for (const op of ops) {
    if (op?.version !== "1.0") return
    if ("deleteSurface" in op)
      return ops.length === 1 && "surface:" + op.deleteSurface?.surfaceId === id
        ? "delete"
        : undefined
    const payload =
      index++ === 0
        ? "createSurface" in op && op.createSurface
        : "updateDataModel" in op
          ? op.updateDataModel
          : "updateComponents" in op && op.updateComponents
    if (!payload || !payload.surfaceId || "surface:" + payload.surfaceId !== id)
      return
  }
  return "replace"
}
