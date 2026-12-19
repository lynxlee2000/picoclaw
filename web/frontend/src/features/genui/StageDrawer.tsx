import {
  Component,
  type ReactNode,
  useCallback,
  useMemo,
  useState,
} from "react"

import { Button } from "@/components/ui/button"
import {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet"

import { CanvasFrame } from "./CanvasFrame"
import { NativeCard } from "./NativeCard"
import type { ViewProps } from "./types"

function safeFilename(raw: string, ext: string) {
  const base = raw.replace(/[^a-zA-Z0-9._-]+/g, "_").replace(/^[._-]+/, "")
  return (base || "artifact") + "." + ext
}
function exportFile(name: string, source: string) {
  const link = document.createElement("a")
  link.href = URL.createObjectURL(
    new Blob([source], { type: "text/plain;charset=utf-8" }),
  )
  link.download = name
  link.click()
  setTimeout(() => URL.revokeObjectURL(link.href), 1000)
}
export function StageDrawer({
  item,
  sessionId,
  onAction,
  onClose,
  cardData,
  onData,
  pending,
}: ViewProps & { onClose: () => void }) {
  const [revision, select] = useState<number>(),
    [source, show] = useState(false)
  const versions = useMemo(() => [...(item.history ?? []), item], [item])
  const i = versions.findIndex((v) => v.revision === revision)
  const index = i < 0 ? versions.length - 1 : i
  const current = versions[index]
  const displayed = useMemo(
    () => (current === item ? item : { ...item, ...current }),
    [current, item],
  )
  const raw = current.canvas?.source ?? JSON.stringify(item.card, null, 2)
  const ext =
    current.canvas?.kind === "mermaid"
      ? "mmd"
      : (current.canvas?.kind ?? "json")
  return (
    <Sheet
      open
      onOpenChange={(open) => {
        if (!open) onClose()
      }}
    >
      <SheetContent
        aria-describedby={undefined}
        className="overflow-auto p-4 data-[side=right]:w-full data-[side=right]:sm:max-w-[min(60vw,960px)]"
      >
        <SheetHeader>
          <SheetTitle>{item.title || item.id}</SheetTitle>
        </SheetHeader>
        <div className="flex flex-wrap items-center gap-2">
          {versions.length > 1 && (
            <>
              <Button
                variant="outline"
                disabled={!index}
                onClick={() => select(versions[index - 1].revision)}
              >
                Undo
              </Button>
              <span>v{current.revision}</span>
              <Button
                variant="outline"
                disabled={index === versions.length - 1}
                onClick={() => select(versions[index + 1].revision)}
              >
                Redo
              </Button>
            </>
          )}
          <Button variant="outline" onClick={() => show(!source)}>
            {source ? "Preview" : "Source"}
          </Button>
          <Button
            onClick={() => exportFile(safeFilename(item.id, ext), raw)}
          >
            Export
          </Button>
        </div>
        {source ? (
          <pre className="overflow-auto whitespace-pre-wrap">{raw}</pre>
        ) : current.canvas ? (
          <CanvasFrame
            key={current.revision}
            item={displayed}
            sessionId={sessionId}
            onAction={current === item ? onAction : undefined}
          />
        ) : (
          <NativeCard
            key={item.revision}
            item={item}
            cardData={cardData}
            onData={onData}
            pending={pending}
            onAction={onAction}
          />
        )}
      </SheetContent>
    </Sheet>
  )
}
class ViewBoundary extends Component<{
  children: ReactNode
  fallback: string
  revision: number
}> {
  state = { failed: false, revision: this.props.revision }
  static getDerivedStateFromProps(
    props: { revision: number },
    state: { revision: number },
  ) {
    return props.revision === state.revision
      ? null
      : { failed: false, revision: props.revision }
  }
  static getDerivedStateFromError() {
    return { failed: true }
  }
  render() {
    return this.state.failed ? (
      <p>{this.props.fallback}</p>
    ) : (
      this.props.children
    )
  }
}
export function GenUIView(props: ViewProps) {
  return (
    <ViewBoundary
      key={props.item.instanceId}
      revision={props.item.revision}
      fallback={props.item.fallback}
    >
      <View {...props} />
    </ViewBoundary>
  )
}
function View(props: ViewProps) {
  const { item, preview } = props
  const [draft, setDraft] = useState<{
    revision: number
    data: Record<string, unknown>
  }>()
  const shared = {
    ...props,
    cardData:
      draft?.revision === item.revision ? draft.data : (item.card?.data ?? {}),
    onData: (data: Record<string, unknown>) =>
      setDraft({ revision: item.revision, data }),
  }
  const [open, setOpen] = useState(
    !!props.autoExpand && !preview && window.innerWidth >= 1024,
  )
  const expand = useCallback(() => setOpen(true), [])
  const close = useCallback(() => setOpen(false), [])
  const frameless = item.canvas?.chrome === "frameless"
  return (
    <div className="min-w-0 space-y-2">
      {!preview && !frameless && (
        <div className="flex items-center justify-between gap-2">
          <b>{item.title}</b>
          <Button variant="ghost" size="sm" onClick={expand}>
            Expand ↗
          </Button>
        </div>
      )}
      {item.canvas ? (
        open ? (
          <p>Viewing in Stage</p>
        ) : (
          <CanvasFrame key={item.revision} {...props} onExpand={expand} />
        )
      ) : (
        <NativeCard key={item.revision} {...shared} onExpand={expand} />
      )}
      {open && <StageDrawer {...shared} onClose={close} />}
    </div>
  )
}
