export type Data = Record<string, unknown>
export type Action = {
  type:
    | "set"
    | "toggle"
    | "inc"
    | "batch"
    | "reset"
    | "openUrl"
    | "openStage"
    | "submit"
  path?: string
  value?: unknown
  by?: number
  min?: number
  max?: number
  actions?: Action[]
  event?: string
  validate?: boolean
  payload?: Data
  userMessage?: string
  url?: string
}
export type Node = {
  type: string
  id?: string
  weight?: number
  visible?: unknown
  each?: string
  filter?: unknown
  checks?: unknown[]
  accessibility?: Data
  action?: Action
  props?: Data
  children?: Node[]
}
export type CardDoc = {
  surface?: string
  accent?: string
  compact?: boolean
  stage?: boolean
  data?: Data
  root: Node
}
export type CanvasDoc = {
  kind: "html" | "svg" | "mermaid"
  source: string
  summary?: string
  interactive?: boolean
  aspectHint?: string
  placement?: "auto" | "inline" | "stage"
  chrome?: "compact" | "frameless" | "toolbar"
  libs?: string[]
  maxHeight?: number
  origin?: "" | "mcpapp"
  mcpApp?: Data
}
export type Item = {
  instanceId: string
  id: string
  revision: number
  kind: "card" | "canvas"
  title?: string
  createdAt?: string
  updatedAt?: string
  fallback: string
  card?: CardDoc
  canvas?: CanvasDoc
  history?: { revision: number; canvas: CanvasDoc }[]
}
export type ClientEvent = Pick<
  Item,
  "id" | "instanceId" | "revision" | "kind"
> & { name: string; payload?: Data; userMessage?: string }
export type Op = {
  id: string
  instanceId: string
  revision?: number
  title?: string
  kind:
    "upsert_card" | "patch_card" | "upsert_canvas" | "patch_canvas" | "delete"
  card?: CardDoc
  canvas?: CanvasDoc
  patches?: { nodeId?: string; node?: Node; path?: string; value?: unknown }[]
  edits?: { old_text: string; new_text: string }[]
}
export type Snapshot = {
  epoch?: string
  sequence: number
  items: Item[]
  pendingActions?: string[]
}
export type Delta = {
  epoch: string
  sequence: number
  ops: Op[]
  previewId?: string
  fallback?: string
}
export type Preview = {
  toolCallId?: string
  previewId: string
  kind: Item["kind"]
  state: "streaming" | "clear"
  title?: string
  revision: number
  card?: CardDoc
  canvasChunk?: string
  canvasKind?: CanvasDoc["kind"]
}
export type ViewProps = {
  sessionId?: string
  item: Item
  onExpand?: () => void
  // MCP calls return the transport request ID for input.rejected.
  onAction?: (event: ClientEvent) => void | boolean | string
  preview?: boolean
  pending?: boolean
  autoExpand?: boolean
  cardData?: Data
  onData?: (next: Data) => void
}
export function eventFor(
  { id, instanceId, revision, kind }: Item,
  name: string,
  payload?: Data,
  userMessage?: string,
): ClientEvent {
  return { id, instanceId, revision, kind, name, payload, userMessage }
}
