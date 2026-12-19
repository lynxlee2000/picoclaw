import type { ChatMessage, SplitSessionState } from "@/store/chat"

import { setPointer } from "./expr"
import type { Delta, Item, Node, Preview, Snapshot } from "./types"

export function applyDelta(previous: Snapshot | undefined, d: Delta): Snapshot {
  const base = previous?.epoch === d.epoch ? previous : undefined
  if (base && base.sequence >= d.sequence) return base
  if (!d.epoch || d.sequence !== (base?.sequence ?? 0) + 1)
    throw Error("GenUI sequence gap")
  const items = [...(base?.items ?? [])]
  const seen = new Set<string>()
  if (!d.ops.length || d.ops.length > 64) throw Error("Invalid batch size")
  for (const op of d.ops) {
    if (seen.has(op.id)) throw Error("Duplicate operation")
    seen.add(op.id)
    const index = items.findIndex((x) => x.id === op.id),
      old = items[index]
    if (
      !op.instanceId ||
      (old && old.instanceId !== op.instanceId) ||
      (op.revision && op.revision !== d.sequence)
    )
      throw Error("Invalid GenUI revision")
    if (op.kind === "delete") {
      if (!old) throw Error("Missing instance")
      items.splice(index, 1)
      continue
    }
    const item: Item = {
      ...old,
      id: op.id,
      instanceId: op.instanceId,
      kind: op.kind.endsWith("canvas") ? "canvas" : "card",
      title: op.title || old?.title,
      revision: d.sequence,
      fallback: d.fallback ?? "",
    }
    if (old?.canvas)
      item.history = [
        ...(old.history ?? []),
        { revision: old.revision, canvas: old.canvas },
      ].slice(-5)
    switch (op.kind) {
      case "upsert_canvas":
        if (
          old?.canvas?.origin &&
          op.canvas?.origin !== old.canvas.origin
        )
          throw Error("Cannot change canvas origin")
        if (op.canvas && new TextEncoder().encode(op.canvas.source).length > 512 * 1024)
          throw Error("Canvas source too large")
        item.canvas = op.canvas
        break
      case "upsert_card":
        item.card = op.card
        break
      case "patch_canvas": {
        if (!old?.canvas) throw Error("Missing canvas")
        if (old.canvas.origin === "mcpapp")
          throw Error("Cannot patch MCP App canvas")
        if ((op.edits?.length ?? 0) > 128) throw Error("Too many canvas edits")
        let source = old.canvas.source
        for (const e of op.edits ?? []) {
          const start = source.indexOf(e.old_text)
          if (
            !e.old_text ||
            start < 0 ||
            source.indexOf(e.old_text, start + e.old_text.length) >= 0
          )
            throw Error("Ambiguous edit")
          source = source.replace(e.old_text, () => e.new_text)
        }
        if (new TextEncoder().encode(source).length > 512 * 1024)
          throw Error("Canvas source too large")
        item.canvas = { ...old.canvas, source }
        break
      }
      case "patch_card": {
        if (!old?.card) throw Error("Missing card")
        const card = { ...old.card }
        for (const p of op.patches ?? []) {
          if (p.nodeId) {
            if (!p.node) throw Error("Missing patch node")
            let found = false
            const replace = (n: Node): Node => {
              if (n.id === p.nodeId) {
                found = true
                return p.node!
              }
              return { ...n, children: n.children?.map(replace) }
            }
            card.root = replace(card.root)
            if (!found) throw Error("Missing patch target")
          } else
            card.data = setPointer(
              card.data ?? {},
              p.path ?? "",
              p.value ?? null,
            )
        }
        item.card = card
        break
      }
    }
    if (!item[item.kind] || (old && item.kind !== old.kind))
      throw Error("Missing document")
    if (index < 0) items.push(item)
    else items[index] = item
  }
  return { epoch: d.epoch, sequence: d.sequence, items: items.slice(-64) }
}

type Activity =
  | { activityType: "genui-preview"; content: Preview }
  | { activityType: "genui-delta"; content: Delta }
  | { activityType: "genui-snapshot"; content: Snapshot }
export function project(
  prev: SplitSessionState,
  a: Activity,
  timestamp: number,
  turnId?: string,
): Partial<SplitSessionState> {
  const messages = prev.messages.slice()
  function row(item: Item, preview = false) {
    const id = preview ? item.instanceId : "genui:" + item.instanceId
    const i = messages.findIndex((m) => m.id === id)
    const prior = messages[i]
    const pending = prior?.interactionId
    const next: ChatMessage = {
      ...messages[i],
      timestamp: messages[i]?.timestamp ?? timestamp,
      turnId: messages[i]?.turnId ?? turnId,
      role: "assistant",
      id,
      content: item.fallback,
      genui: item,
      interactionId:
        pending &&
        prior.genui?.revision === item.revision &&
        (a.activityType !== "genui-snapshot" ||
          a.content.pendingActions?.includes(pending))
          ? pending
          : undefined,
      autoExpand:
        !prior &&
        a.activityType === "genui-delta" &&
        item.canvas?.placement === "stage",
      preview,
    }
    if (i < 0) messages.push(next)
    else messages[i] = next
  }
  if (a.activityType === "genui-preview") {
    const p = a.content,
      id = "genui-preview-" + p.previewId
    if (p.state === "clear")
      return { messages: messages.filter((m) => m.id !== id) }
    if (
      p.revision &&
      (messages.find((m) => m.id === id)?.genui?.revision ?? 0) >= p.revision
    )
      return {}
    row(
      {
        id,
        instanceId: id,
        revision: p.revision,
        kind: p.kind,
        title: p.title,
        card: p.card,
        canvas:
          p.kind === "canvas"
            ? { kind: p.canvasKind ?? "html", source: p.canvasChunk ?? "" }
            : undefined,
        fallback: "",
      },
      true,
    )
    return { messages }
  }
  const snapshot =
    a.activityType === "genui-snapshot"
      ? a.content
      : applyDelta(prev.genui, a.content)
  if (snapshot === prev.genui) return {}
  const active = new Set<string>()
  for (const item of snapshot.items ?? []) {
    // Keep the complete snapshot for future patches and older pages. Only
    // project unanchored items once the full history window (start === 0) has loaded
    // or for a live operation, preventing WS-before-HTTP races from pinning old cards.
    if (
      (prev.historyLoaded && prev.history.start === 0) ||
      messages.some((m) => m.id === "genui:" + item.instanceId) ||
      (a.activityType === "genui-delta" &&
        a.content.ops.some((op) => op.instanceId === item.instanceId))
    )
      row(item)
    active.add(item.instanceId)
  }
  return {
    genui: snapshot,
    messages: messages.filter(
      (m) =>
        !m.genui ||
        (m.preview
          ? a.activityType === "genui-delta" &&
            m.id !== "genui-preview-" + a.content.previewId
          : active.has(m.genui.instanceId)),
    ),
  }
}
