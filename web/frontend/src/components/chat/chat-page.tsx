import {
  IconActivity,
  IconAlertTriangle,
  IconArrowBackUp,
  IconChevronDown,
  IconGitFork,
  IconLayoutColumns,
  IconLayoutDashboard,
  IconLayoutGrid,
  IconLayoutRows,
  IconLayoutSidebarRight,
  IconPlus,
  IconX,
} from "@tabler/icons-react"
import type { TFunction } from "i18next"
import { useAtom, useAtomValue } from "jotai"
import {
  type ChangeEvent,
  Children,
  type ClipboardEvent,
  type DragEvent,
  type ReactNode,
  memo,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react"
import { useTranslation } from "react-i18next"
import { toast } from "sonner"

import type { ModelInfo } from "@/api/models"
import { forkSession } from "@/api/sessions"
import { ApprovalMessage } from "@/components/chat/approval-message"
import { AssistantMessage } from "@/components/chat/assistant-message"
import {
  ChatComposer,
  type ChatInputDisabledReason,
} from "@/components/chat/chat-composer"
import { ChatEmptyState } from "@/components/chat/chat-empty-state"
import { CompactionIndicator } from "@/components/chat/compaction-indicator"
import { ConversationNavigator } from "@/components/chat/conversation-navigator"
import { FilePreviewPanel } from "@/components/chat/file-preview-panel"
import { ModelSelector } from "@/components/chat/model-selector"
import { ScrollToBottomButton } from "@/components/chat/scroll-to-bottom-button"
import { TypingIndicator } from "@/components/chat/typing-indicator"
import { UserMessage } from "@/components/chat/user-message"
import { PageHeader } from "@/components/page-header"
import { Button } from "@/components/ui/button"
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from "@/components/ui/collapsible"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import {
  type ChatRenderItem,
  buildChatRenderItems,
} from "@/features/chat/activity-groups"
import { isExecApprovalReply } from "@/features/chat/approval"
import {
  resendCancelledMessage,
  submitInteraction,
} from "@/features/chat/controller"
import {
  type PendingFollowUp,
  enqueuePendingFollowUp,
  nextPendingFollowUp,
  pendingFollowUpsForSession,
  removePendingFollowUp,
} from "@/features/chat/follow-up"
import {
  CHAT_ATTACHMENT_ACCEPT,
  buildChatAttachments,
  getTransferredFiles,
  hasFileTransfer,
} from "@/features/chat/image-input"
import { getPromptHistory } from "@/features/chat/prompt-history"
import {
  removeSplitConversation,
  splitGroupKey,
} from "@/features/chat/split-groups"
import { getToolCallRawInput } from "@/features/chat/tool-calls"
import {
  type ConversationUsageStats,
  lastReplyCacheHitRate,
  lastTurnWorkedMs,
  summarizeConversationUsage,
} from "@/features/chat/usage"
import { GenUIView } from "@/features/genui/StageDrawer"
import { useChatModels } from "@/hooks/use-chat-models"
import { useGateway } from "@/hooks/use-gateway"
import { usePicoChat } from "@/hooks/use-pico-chat"
import { useSessionUsage } from "@/hooks/use-session-usage"
import { useSlashCommands } from "@/hooks/use-slash-commands"
import type {
  ChatAttachment,
  ChatMessage,
  CompactionMarker,
  ConnectionState,
  ContextUsage,
  SplitLayout,
  SplitLayoutSizes,
  SplitSessionState,
} from "@/store/chat"
import {
  chatDraftsAtom,
  composerFocusSignalAtom,
  composerInsertionAtom,
  emptyDraft,
  getChatState,
  pendingScrollTargetAtom,
  sessionRunningAtom,
  sessionStartedAtAtom,
  sessionTitlesAtom,
  splitConversationsAtom,
  splitLayoutSizesAtom,
  splitLayoutsAtom,
  splitSessionStatesAtom,
  updateChatDraft,
  updateSessionState,
} from "@/store/chat"
import type { GatewayState } from "@/store/gateway"

const SPLIT_LAYOUTS: Array<{
  value: SplitLayout
  label: string
  icon: typeof IconLayoutColumns
}> = [
  { value: "columns", label: "Columns", icon: IconLayoutColumns },
  { value: "rows", label: "Rows", icon: IconLayoutRows },
  { value: "grid", label: "Grid", icon: IconLayoutGrid },
  { value: "bsp", label: "BSP", icon: IconLayoutDashboard },
  {
    value: "main-stack",
    label: "Main and stack",
    icon: IconLayoutSidebarRight,
  },
]

let pendingFollowUpCounter = 0

function createPendingFollowUpId() {
  pendingFollowUpCounter += 1
  return `follow-up-${Date.now()}-${pendingFollowUpCounter}`
}

function AssistantActivityGroup({
  label,
  status,
  children,
  isActive,
  hasModelFailover = false,
}: {
  label: string
  status?: ReactNode
  children: ReactNode
  isActive: boolean
  hasModelFailover?: boolean
}) {
  const [open, setOpen] = useState(false)
  useEffect(() => {
    if (!isActive) setOpen(false)
  }, [isActive])
  const hasDetails = Children.count(children) > 0

  return (
    <Collapsible
      open={isActive || open}
      onOpenChange={setOpen}
      className="group/activity bg-card/30 w-full overflow-hidden rounded-xl border"
    >
      {hasDetails ? (
        <CollapsibleTrigger className="text-muted-foreground hover:text-foreground focus-visible:ring-ring flex w-full min-w-0 items-center gap-2 rounded-xl px-3 py-2.5 text-left text-[13px] focus-visible:ring-2 focus-visible:outline-none">
          {status ?? (
            <span className="flex min-w-0 flex-1 items-center gap-1.5 py-0.5 text-[12px] leading-4">
              {hasModelFailover ? (
                <IconAlertTriangle
                  aria-hidden="true"
                  className="size-3.5 shrink-0 text-amber-600 dark:text-amber-400"
                />
              ) : (
                <IconActivity
                  aria-hidden="true"
                  className="size-3.5 shrink-0"
                />
              )}
              <span className="truncate">{label}</span>
            </span>
          )}
          <IconChevronDown className="size-3.5 shrink-0 transition-transform group-data-[state=open]/activity:rotate-180" />
        </CollapsibleTrigger>
      ) : (
        <div className="flex min-w-0 flex-1 items-center px-3 py-2.5 text-[13px] leading-5">
          {status}
        </div>
      )}
      {hasDetails && (
        <CollapsibleContent>
          <div className="space-y-0.75 px-2 pb-2">{children}</div>
        </CollapsibleContent>
      )}
    </Collapsible>
  )
}

type SplitAxis = "columns" | "rows"

interface SplitDivider {
  axis: SplitAxis
  index: number
  style: React.CSSProperties
}

function getDefaultSplitSizes(
  layout: SplitLayout,
  count: number,
): SplitLayoutSizes {
  if (layout === "rows") {
    return {
      columns: [1],
      rows: Array.from({ length: count }, () => 1 / count),
    }
  }

  if (layout === "grid") {
    const columns = Math.ceil(Math.sqrt(count))
    const rows = Math.ceil(count / columns)
    return {
      columns: Array.from({ length: columns }, () => 1 / columns),
      rows: Array.from({ length: rows }, () => 1 / rows),
    }
  }

  if (layout === "main-stack") {
    return {
      columns: [1.65 / 2.65, 1 / 2.65],
      rows: Array.from({ length: count - 1 }, () => 1 / (count - 1)),
    }
  }

  if (layout === "bsp" && count === 3) {
    return { columns: [0.5, 0.5], rows: [0.5, 0.5] }
  }

  if (layout === "bsp" && count >= 4) {
    return { columns: [0.5, 0.25, 0.25], rows: [0.5, 0.5] }
  }

  return {
    columns: Array.from({ length: count }, () => 1 / count),
    rows: [1],
  }
}

function normalizeSplitSizes(sizes: number[] | undefined, defaults: number[]) {
  if (
    !sizes ||
    sizes.length !== defaults.length ||
    sizes.some((size) => !Number.isFinite(size) || size <= 0)
  ) {
    return defaults
  }
  const total = sizes.reduce((sum, size) => sum + size, 0)
  return sizes.map((size) => size / total)
}

function getSplitLayoutGeometry(
  layout: SplitLayout,
  count: number,
  savedSizes?: SplitLayoutSizes,
) {
  const defaults = getDefaultSplitSizes(layout, count)
  const sizes = {
    columns: normalizeSplitSizes(savedSizes?.columns, defaults.columns),
    rows: normalizeSplitSizes(savedSizes?.rows, defaults.rows),
  }
  const gridStyle: React.CSSProperties = {
    gridTemplateColumns: sizes.columns
      .map((size) => `minmax(0, ${size}fr)`)
      .join(" "),
    gridTemplateRows: sizes.rows
      .map((size) => `minmax(0, ${size}fr)`)
      .join(" "),
  }
  const paneStyles: Array<React.CSSProperties | undefined> = []
  const dividers: SplitDivider[] = []
  const columnOffset = (index: number) =>
    `${sizes.columns.slice(0, index).reduce((sum, size) => sum + size, 0) * 100}%`
  const rowOffset = (index: number) =>
    `${sizes.rows.slice(0, index).reduce((sum, size) => sum + size, 0) * 100}%`
  const addColumnDividers = (first = 1, last = sizes.columns.length - 1) => {
    for (let index = first; index <= last; index += 1) {
      dividers.push({
        axis: "columns",
        index: index - 1,
        style: { left: columnOffset(index), top: 0, bottom: 0 },
      })
    }
  }
  const addRowDividers = (left = "0%") => {
    for (let index = 1; index < sizes.rows.length; index += 1) {
      dividers.push({
        axis: "rows",
        index: index - 1,
        style: { top: rowOffset(index), left, right: 0 },
      })
    }
  }

  if (layout === "rows") {
    addRowDividers()
  } else if (layout === "grid") {
    addColumnDividers()
    addRowDividers()
  } else if (layout === "main-stack") {
    addColumnDividers()
    addRowDividers(columnOffset(1))
  } else if (layout === "bsp" && count === 3) {
    addColumnDividers()
    addRowDividers(columnOffset(1))
  } else if (layout === "bsp" && count >= 4) {
    addColumnDividers(1, 1)
    dividers.push({
      axis: "columns",
      index: 1,
      style: { left: columnOffset(2), top: rowOffset(1), bottom: 0 },
    })
    dividers.push({
      axis: "rows",
      index: 0,
      style: { top: rowOffset(1), left: columnOffset(1), right: 0 },
    })
  } else {
    addColumnDividers()
  }

  if (layout === "main-stack") {
    paneStyles.push({ gridColumn: "1", gridRow: `1 / ${count}` })
    for (let index = 0; index < count - 1; index += 1) {
      paneStyles.push({ gridColumn: "2", gridRow: index + 1 })
    }
  } else if (layout === "bsp" && count === 3) {
    paneStyles.push(
      { gridColumn: "1", gridRow: "1 / 3" },
      { gridColumn: "2", gridRow: "1" },
      { gridColumn: "2", gridRow: "2" },
    )
  } else if (layout === "bsp" && count >= 4) {
    paneStyles.push(
      { gridColumn: "1", gridRow: "1 / 3" },
      { gridColumn: "2 / 4", gridRow: "1" },
      { gridColumn: "2", gridRow: "2" },
      { gridColumn: "3", gridRow: "2" },
    )
  }

  return { gridStyle, paneStyles, dividers, sizes }
}

const MIN_SPLIT_PANE_SIZE = 160
const MIN_FILE_PREVIEW_WIDTH = 280

function resizeSplitSizes(
  sizes: SplitLayoutSizes,
  axis: SplitAxis,
  index: number,
  delta: number,
  extent: number,
): SplitLayoutSizes {
  const tracks = [...sizes[axis]]
  const pairSize = tracks[index] + tracks[index + 1]
  const minimum = Math.min(
    MIN_SPLIT_PANE_SIZE / Math.max(extent, 1),
    pairSize / 2,
  )
  tracks[index] = Math.max(
    minimum,
    Math.min(pairSize - minimum, tracks[index] + delta),
  )
  tracks[index + 1] = pairSize - tracks[index]
  return { ...sizes, [axis]: tracks }
}

interface SplitResizeHandleProps extends SplitDivider {
  sizes: SplitLayoutSizes
  onResize: (sizes: SplitLayoutSizes) => void
  label: string
}

function SplitResizeHandle({
  axis,
  index,
  style,
  sizes,
  onResize,
  label,
}: SplitResizeHandleProps) {
  const dragRef = useRef<{
    pointerId: number
    position: number
    extent: number
    sizes: SplitLayoutSizes
  } | null>(null)
  const orientation = axis === "columns" ? "vertical" : "horizontal"
  const currentSize = sizes[axis][index]

  const getExtent = (element: HTMLElement) => {
    const rect = element.parentElement?.getBoundingClientRect()
    return rect ? (axis === "columns" ? rect.width : rect.height) : 0
  }
  const getPosition = (event: React.PointerEvent) =>
    axis === "columns" ? event.clientX : event.clientY

  return (
    <div
      role="separator"
      aria-label={label}
      aria-orientation={orientation}
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={Math.round(currentSize * 100)}
      tabIndex={0}
      style={style}
      onPointerDown={(event) => {
        if (event.button !== 0) return
        const extent = getExtent(event.currentTarget)
        if (!extent) return
        event.preventDefault()
        event.currentTarget.setPointerCapture(event.pointerId)
        dragRef.current = {
          pointerId: event.pointerId,
          position: getPosition(event),
          extent,
          sizes,
        }
      }}
      onPointerMove={(event) => {
        const drag = dragRef.current
        if (!drag || drag.pointerId !== event.pointerId) return
        const delta = (getPosition(event) - drag.position) / drag.extent
        onResize(resizeSplitSizes(drag.sizes, axis, index, delta, drag.extent))
      }}
      onPointerUp={(event) => {
        dragRef.current = null
        if (event.currentTarget.hasPointerCapture(event.pointerId)) {
          event.currentTarget.releasePointerCapture(event.pointerId)
        }
      }}
      onPointerCancel={() => {
        dragRef.current = null
      }}
      onLostPointerCapture={() => {
        dragRef.current = null
      }}
      onKeyDown={(event) => {
        const extent = getExtent(event.currentTarget)
        const pairSize = currentSize + sizes[axis][index + 1]
        const minimum = Math.min(
          MIN_SPLIT_PANE_SIZE / Math.max(extent, 1),
          pairSize / 2,
        )
        let delta: number
        if (event.key === "Home") {
          delta = minimum - currentSize
        } else if (event.key === "End") {
          delta = pairSize - minimum - currentSize
        } else if (
          (axis === "columns" && event.key === "ArrowLeft") ||
          (axis === "rows" && event.key === "ArrowUp")
        ) {
          delta = -24 / Math.max(extent, 1)
        } else if (
          (axis === "columns" && event.key === "ArrowRight") ||
          (axis === "rows" && event.key === "ArrowDown")
        ) {
          delta = 24 / Math.max(extent, 1)
        } else {
          return
        }
        event.preventDefault()
        onResize(resizeSplitSizes(sizes, axis, index, delta, extent))
      }}
      className={`group focus-visible:ring-ring absolute z-20 flex touch-none items-center justify-center outline-none select-none focus-visible:ring-2 ${axis === "columns" ? "top-0 bottom-0 w-2 -translate-x-1/2 cursor-col-resize" : "right-0 left-0 h-2 -translate-y-1/2 cursor-row-resize"}`}
    >
      <span
        aria-hidden="true"
        className={`${axis === "columns" ? "h-full w-px" : "h-px w-full"} bg-border/70 group-hover:bg-primary group-focus-visible:bg-primary transition-colors`}
      />
    </div>
  )
}

function resolveChatInputDisabledReason({
  hasDefaultModel,
  connectionState,
  gatewayState,
}: {
  hasDefaultModel: boolean
  connectionState: ConnectionState
  gatewayState: GatewayState
}): ChatInputDisabledReason | null {
  if (gatewayState === "unknown") {
    return "gatewayUnknown"
  }

  if (gatewayState === "starting") {
    return "gatewayStarting"
  }

  if (gatewayState === "restarting") {
    return "gatewayRestarting"
  }

  if (gatewayState === "stopping") {
    return "gatewayStopping"
  }

  if (gatewayState === "stopped") {
    return "gatewayStopped"
  }

  if (gatewayState === "error") {
    return "gatewayError"
  }

  if (connectionState === "connecting") {
    return "websocketConnecting"
  }

  if (connectionState === "error") {
    return "websocketError"
  }

  if (connectionState === "disconnected") {
    return "websocketDisconnected"
  }

  if (!hasDefaultModel) {
    return "noDefaultModel"
  }

  return null
}

function buildFilePathAliasesByMessage(
  renderedMessages: readonly ChatMessage[],
): Map<string, Record<string, string>> {
  const aliasesByMessage = new Map<string, Record<string, string>>()
  let currentAliases: Record<string, string> | undefined

  for (const message of renderedMessages) {
    if (message.role !== "assistant") continue
    let nextAliases: Record<string, string> | undefined
    for (const toolCall of message.toolCalls ?? []) {
      const rawArgs = getToolCallRawInput(toolCall)
      if (!rawArgs) continue
      try {
        const args: unknown = JSON.parse(rawArgs)
        if (!args || typeof args !== "object") continue
        const path = (args as { path?: unknown }).path
        if (typeof path !== "string") continue
        const filename = path.replaceAll("\\", "/").split("/").at(-1)
        if (!filename) continue
        if (!nextAliases) {
          nextAliases = { ...(currentAliases ?? {}) }
        }
        nextAliases[filename] = path
      } catch {
        // Ignore malformed tool arguments while building file links.
      }
    }
    if (nextAliases) {
      currentAliases = nextAliases
    }
    if (currentAliases) {
      aliasesByMessage.set(message.id, currentAliases)
    }
  }

  return aliasesByMessage
}

function buildVisibleMessages(renderedMessages: readonly ChatMessage[]) {
  const messagesToRender: {
    message: ChatMessage
    offset: number
    toolName?: string
  }[] = []

  renderedMessages.forEach((message, offset) => {
    const firstToolName =
      message.kind === "tool_calls"
        ? message.toolCalls?.[0]?.function?.name?.trim()
        : undefined
    const toolName =
      firstToolName &&
      message.toolCalls?.every(
        (call) => call.function?.name?.trim() === firstToolName,
      )
        ? firstToolName
        : undefined
    const previous = messagesToRender.at(-1)

    if (
      toolName &&
      previous?.toolName === toolName &&
      previous.message.turnId === message.turnId &&
      previous.message.parentMessageId === message.parentMessageId
    ) {
      previous.message = {
        ...previous.message,
        toolCalls: [
          ...(previous.message.toolCalls ?? []),
          ...(message.toolCalls ?? []),
        ],
      }
    } else {
      messagesToRender.push({ message, offset, toolName })
    }
  })

  return messagesToRender
}

interface ChatMessageRowProps {
  message: ChatMessage
  messageOffset: number
  historyStart: number
  sessionId: string
  activityChild?: boolean
  defaultModelName: string
  filePathAliases?: Record<string, string>
  onOpenFile: (path: string) => void
  onFork: (sessionId: string, messageIndex: number, messageId?: string) => void
  onRespondApproval: (
    sessionId: string,
    action: "approve" | "deny",
    token: string,
  ) => boolean
}

const ChatMessageRow = memo(function ChatMessageRow({
  message: msg,
  messageOffset,
  historyStart,
  sessionId,
  activityChild = false,
  defaultModelName,
  filePathAliases,
  onOpenFile,
  onFork,
  onRespondApproval,
}: ChatMessageRowProps) {
  const messageIndex = msg.historyIndex ?? historyStart + messageOffset
  const forkMessageId =
    msg.id && !msg.id.startsWith("hist-") && !msg.id.startsWith("pico-")
      ? msg.id
      : undefined
  const canFork =
    msg.role === "assistant" && (!msg.kind || msg.kind === "normal")
  const approval = msg.kind === "approval" ? msg.approval : undefined
  const approvalToken = approval?.token

  const handleInteraction = useCallback(
    (event: Parameters<typeof submitInteraction>[1]) =>
      submitInteraction(sessionId, event),
    [sessionId],
  )
  useEffect(() => {
    if (!msg.autoExpand) return
    updateSessionState(sessionId, (prev) => ({
      messages: prev.messages.map((row) =>
        row.id === msg.id ? { ...row, autoExpand: false } : row,
      ),
    }))
  }, [sessionId, msg.id, msg.autoExpand])

  const handleForkMessage = useCallback(() => {
    onFork(sessionId, messageIndex, forkMessageId)
  }, [onFork, sessionId, messageIndex, forkMessageId])

  const handleApprove = useCallback(
    () =>
      approvalToken
        ? onRespondApproval(sessionId, "approve", approvalToken)
        : false,
    [onRespondApproval, sessionId, approvalToken],
  )

  const handleDeny = useCallback(
    () =>
      approvalToken
        ? onRespondApproval(sessionId, "deny", approvalToken)
        : false,
    [onRespondApproval, sessionId, approvalToken],
  )

  return (
    <div
      data-chat-index={messageIndex}
      data-chat-role={msg.role}
      data-chat-kind={msg.kind ?? "normal"}
      data-chat-preview={msg.content.replace(/\s+/g, " ").trim().slice(0, 80)}
      className={`group flex w-full flex-col ${activityChild ? "gap-0" : "gap-1"}`}
    >
      {msg.genui ? (
        <GenUIView
          key={msg.genui.instanceId}
          item={msg.genui}
          preview={msg.preview}
          pending={!!msg.interactionId}
          autoExpand={msg.autoExpand}
          sessionId={sessionId}
          onAction={handleInteraction}
        />
      ) : msg.role === "assistant" ? (
        approval ? (
          <ApprovalMessage
            approval={approval}
            onApprove={handleApprove}
            onDeny={handleDeny}
          />
        ) : (
          <AssistantMessage
            activityChild={activityChild}
            content={msg.content}
            attachments={msg.attachments}
            kind={msg.kind}
            modelName={msg.modelName}
            isDefaultModel={
              Boolean(msg.modelName) && msg.modelName === defaultModelName
            }
            onOpenFile={onOpenFile}
            filePathAliases={filePathAliases}
            onFork={canFork ? handleForkMessage : undefined}
            toolCalls={msg.toolCalls}
            failover={msg.failover}
            timestamp={msg.timestamp}
            usage={msg.usage}
          />
        )
      ) : (
        <UserMessage
          content={msg.content}
          attachments={msg.attachments}
          timestamp={msg.timestamp}
          unconfirmed={msg.delivery === "unconfirmed"}
          onResend={
            msg.delivery === "cancelled"
              ? () => resendCancelledMessage(sessionId, msg.id)
              : undefined
          }
        />
      )}
    </div>
  )
})

interface ChatMessageListProps {
  messages: ChatMessage[]
  sessionId: string
  historyStart: number
  isTyping: boolean
  isCompacting: boolean
  compactionMarkers: CompactionMarker[]
  typingStartedAt?: number
  defaultModelName: string
  onOpenFile: (path: string) => void
  onFork: (sessionId: string, messageIndex: number, messageId?: string) => void
  onRespondApproval: (
    sessionId: string,
    action: "approve" | "deny",
    token: string,
  ) => boolean
  t: TFunction
}

const ChatMessageList = memo(function ChatMessageList({
  messages: renderedMessages,
  sessionId,
  historyStart: start,
  isTyping,
  isCompacting,
  compactionMarkers: completedCompactions,
  typingStartedAt,
  defaultModelName,
  onOpenFile,
  onFork,
  onRespondApproval,
  t,
}: ChatMessageListProps) {
  const filePathAliasesByMessage = useMemo(
    () => buildFilePathAliasesByMessage(renderedMessages),
    [renderedMessages],
  )
  const visibleMessages = useMemo(
    () => buildVisibleMessages(renderedMessages),
    [renderedMessages],
  )
  const baseRenderItems = useMemo(
    () => buildChatRenderItems(visibleMessages),
    [visibleMessages],
  )
  const lastUserIndex = useMemo(
    () =>
      visibleMessages.reduce(
        (lastIndex, { message }, index) =>
          message.role === "user" &&
          !message.control &&
          message.delivery !== "cancelled"
            ? index
            : lastIndex,
        -1,
      ),
    [visibleMessages],
  )
  const workedDurationMs = useMemo(
    () => lastTurnWorkedMs(renderedMessages),
    [renderedMessages],
  )

  const turnKey =
    visibleMessages[lastUserIndex]?.message.id ?? `session-${sessionId}`
  const renderItems: Array<ChatRenderItem | { type: "compaction" }> =
    baseRenderItems.map((item) => {
      if (item.type !== "activity") return item
      const kinds = new Set(item.items.map(({ message }) => message.kind))
      return {
        ...item,
        label:
          [
            kinds.has("thought") ? t("chat.reasoningLabel") : "",
            kinds.has("tool_calls") || kinds.has("tool_feedback")
              ? t("chat.toolCallsLabel")
              : "",
            kinds.has("model_failover") ? t("chat.modelFailoverLabel") : "",
          ]
            .filter(Boolean)
            .join(" · ") || t("chat.workLabel"),
      }
    })

  let statusActivityIndex = renderItems.reduce(
    (lastIndex, item, index) =>
      item.type === "activity" && item.startIndex > lastUserIndex
        ? index
        : lastIndex,
    -1,
  )
  // While compacting, the divider below conveys progress on its own. Avoid
  // also mounting an empty "Working for…" row so the transcript matches the
  // single centered compaction indicator.
  if (
    statusActivityIndex < 0 &&
    (lastUserIndex >= 0 || isTyping) &&
    !isCompacting
  ) {
    renderItems.push({
      type: "activity",
      items: [],
      label: "",
      startIndex: visibleMessages.length,
    })
    statusActivityIndex = renderItems.length - 1
  }
  if (isCompacting) {
    renderItems.push({ type: "compaction" })
  }

  const markersByAnchor = new Map<string, CompactionMarker[]>()
  const markersAtTop: CompactionMarker[] = []
  for (const marker of completedCompactions) {
    if (marker.afterMessageId) {
      const anchored = markersByAnchor.get(marker.afterMessageId) ?? []
      anchored.push(marker)
      markersByAnchor.set(marker.afterMessageId, anchored)
    } else {
      markersAtTop.push(marker)
    }
  }

  const renderedNodes: React.ReactNode[] = markersAtTop.map((marker) => (
    <CompactionIndicator key={marker.id} phase="completed" />
  ))
  const pushMarkersAfterMessages = (messageIds: string[]) => {
    for (const messageId of messageIds) {
      const anchored = markersByAnchor.get(messageId)
      if (!anchored) continue
      for (const marker of anchored) {
        renderedNodes.push(
          <CompactionIndicator key={marker.id} phase="completed" />,
        )
      }
    }
  }

  const renderRow = (
    { message: msg, offset: messageOffset }: (typeof visibleMessages)[number],
    activityChild = false,
  ) => (
    <ChatMessageRow
      key={msg.id}
      message={msg}
      messageOffset={messageOffset}
      historyStart={start}
      sessionId={sessionId}
      activityChild={activityChild}
      defaultModelName={defaultModelName}
      filePathAliases={filePathAliasesByMessage.get(msg.id)}
      onOpenFile={onOpenFile}
      onFork={onFork}
      onRespondApproval={onRespondApproval}
    />
  )

  renderItems.forEach((item, index) => {
    if (item.type === "message") {
      renderedNodes.push(renderRow(item.item))
      pushMarkersAfterMessages([item.item.message.id])
      return
    }
    if (item.type === "compaction") {
      renderedNodes.push(
        <CompactionIndicator key={`compaction-${sessionId}`} phase="running" />,
      )
      return
    }

    const isStatusGroup = index === statusActivityIndex
    const firstMessageId = item.items[0]?.message.id ?? turnKey
    const reasoningCount = item.items.filter(
      ({ message }) => message.kind === "thought",
    ).length
    const toolCount = item.items.reduce(
      (total, { message }) =>
        total +
        (message.kind === "tool_calls" ? (message.toolCalls?.length ?? 0) : 0),
      0,
    )
    const hasModelFailover = item.items.some(
      ({ message }) => message.kind === "model_failover",
    )
    renderedNodes.push(
      <AssistantActivityGroup
        key={
          isStatusGroup ? `activity-${turnKey}` : `activity-${firstMessageId}`
        }
        label={item.label}
        hasModelFailover={hasModelFailover}
        isActive={
          isTyping && (isStatusGroup || item.startIndex > lastUserIndex)
        }
        status={
          isStatusGroup && !isCompacting ? (
            <TypingIndicator
              key={sessionId}
              isTyping={isTyping}
              fallbackLabel={item.label}
              reasoningCount={reasoningCount}
              toolCount={toolCount}
              startedAt={typingStartedAt}
              workedDurationMs={isStatusGroup ? workedDurationMs : undefined}
            />
          ) : undefined
        }
      >
        {item.items.map((activityItem) => renderRow(activityItem, true))}
      </AssistantActivityGroup>,
    )
    pushMarkersAfterMessages(item.items.map(({ message }) => message.id))
  })

  return <>{renderedNodes}</>
})

interface SplitConversationViewProps {
  sessions: string[]
  layout: SplitLayout
  activeSessionId: string
  activeHistoryStart: number
  hasHydratedActiveSession: boolean
  sessionTitles: Record<string, string>
  splitSessionStates: Record<string, SplitSessionState>
  messages: ChatMessage[]
  isTyping: boolean
  isCompacting: boolean
  compactionMarkers: CompactionMarker[]
  defaultModelName: string
  onOpenFile: (path: string) => void
  onFork: (sessionId: string, messageIndex: number, messageId?: string) => void
  onRespondApproval: (
    sessionId: string,
    action: "approve" | "deny",
    token: string,
  ) => boolean
  sessionStartedAt: Record<string, number>
  onActivate: (sessionId: string) => void
  onRemove: (sessionId: string) => void
  onScroll: (event: React.UIEvent<HTMLDivElement>) => void
  activeEmptyState: React.ReactNode
  t: TFunction
}

function SplitConversationView({
  sessions,
  layout,
  activeSessionId,
  activeHistoryStart,
  hasHydratedActiveSession,
  sessionTitles,
  splitSessionStates,
  messages,
  isTyping,
  isCompacting,
  compactionMarkers,
  defaultModelName,
  onOpenFile,
  onFork,
  onRespondApproval,
  sessionStartedAt,
  onActivate,
  onRemove,
  onScroll,
  activeEmptyState,
  t,
}: SplitConversationViewProps) {
  const [storedSizes, setStoredSizes] = useAtom(splitLayoutSizesAtom)
  const sizeKey = `${splitGroupKey(sessions)}\u0001${layout}`
  const { gridStyle, paneStyles, dividers, sizes } = getSplitLayoutGeometry(
    layout,
    sessions.length,
    storedSizes[sizeKey],
  )

  return (
    <div
      className="relative grid h-full min-h-0 min-w-0 gap-0 overflow-hidden"
      style={gridStyle}
    >
      {sessions.map((sessionId, index) => {
        const isActive = sessionId === activeSessionId
        const splitState = splitSessionStates[sessionId]
        const paneMessages = isActive ? messages : (splitState?.messages ?? [])
        const paneHistoryStart = isActive
          ? activeHistoryStart
          : (splitState?.history.start ?? 0)
        const loadError =
          !isActive &&
          Boolean(splitState?.historyLoadError) &&
          !paneMessages.length
        const title =
          sessionTitles[sessionId] ||
          t("chat.splitConversation", { number: index + 1 })

        return (
          <SplitConversationPane
            key={sessionId}
            sessionId={sessionId}
            index={index}
            title={title}
            style={paneStyles[index]}
            showActiveIndicator={sessions.length > 1}
            messages={paneMessages}
            historyStart={paneHistoryStart}
            isLoaded={
              isActive
                ? hasHydratedActiveSession || messages.length > 0
                : Boolean(splitState)
            }
            isActive={isActive}
            isTyping={isActive ? isTyping : (splitState?.isTyping ?? false)}
            isCompacting={
              isActive ? isCompacting : (splitState?.isCompacting ?? false)
            }
            compactionMarkers={
              isActive
                ? compactionMarkers
                : (splitState?.compactionMarkers ?? [])
            }
            typingStartedAt={sessionStartedAt[sessionId]}
            defaultModelName={defaultModelName}
            onOpenFile={onOpenFile}
            onFork={onFork}
            onRespondApproval={onRespondApproval}
            onActivate={onActivate}
            onRemove={onRemove}
            onScroll={onScroll}
            emptyContent={isActive ? activeEmptyState : null}
            loadError={loadError}
            t={t}
          />
        )
      })}
      {dividers.map((divider) => (
        <SplitResizeHandle
          key={`${divider.axis}-${divider.index}`}
          {...divider}
          sizes={sizes}
          onResize={(nextSizes) =>
            setStoredSizes((current) => ({ ...current, [sizeKey]: nextSizes }))
          }
          label={t("chat.resizeSplitPane", {
            defaultValue: "Resize conversation panes",
          })}
        />
      ))}
    </div>
  )
}

interface SplitConversationPaneProps {
  sessionId: string
  index: number
  title: string
  style?: React.CSSProperties
  showActiveIndicator: boolean
  messages: ChatMessage[]
  historyStart: number
  isLoaded: boolean
  isActive: boolean
  isTyping: boolean
  isCompacting: boolean
  compactionMarkers: CompactionMarker[]
  typingStartedAt?: number
  defaultModelName: string
  onOpenFile: (path: string) => void
  onFork: (sessionId: string, messageIndex: number, messageId?: string) => void
  onRespondApproval: (
    sessionId: string,
    action: "approve" | "deny",
    token: string,
  ) => boolean
  onActivate: SplitConversationViewProps["onActivate"]
  onRemove: SplitConversationViewProps["onRemove"]
  onScroll: SplitConversationViewProps["onScroll"]
  emptyContent: React.ReactNode
  loadError: boolean
  t: SplitConversationViewProps["t"]
}

function SplitConversationPane({
  sessionId,
  index,
  title,
  style,
  showActiveIndicator,
  messages,
  historyStart,
  isLoaded,
  isActive,
  isTyping,
  isCompacting,
  compactionMarkers,
  typingStartedAt,
  defaultModelName,
  onOpenFile,
  onFork,
  onRespondApproval,
  onActivate,
  onRemove,
  onScroll,
  emptyContent,
  loadError,
  t,
}: SplitConversationPaneProps) {
  const scrollRef = useRef<HTMLDivElement>(null)
  const stickToBottomRef = useRef(true)

  useEffect(() => {
    if (isLoaded && stickToBottomRef.current && scrollRef.current) {
      scrollRef.current.scrollTop = scrollRef.current.scrollHeight
    }
  }, [isLoaded, messages, isTyping, isCompacting, compactionMarkers])

  return (
    <section
      aria-label={
        isActive && showActiveIndicator
          ? `${title}, ${index + 1}, ${t("chat.activeSplitPane", { defaultValue: "Active" })}`
          : `${title}, ${index + 1}`
      }
      tabIndex={0}
      style={style}
      onClick={(event) => {
        const target = event.target as HTMLElement
        if (target.closest("[data-pane-close]")) return
        if (!isActive) onActivate(sessionId)
      }}
      onFocusCapture={(event) => {
        if (
          !isActive &&
          !(event.target as HTMLElement).closest("[data-pane-close]")
        ) {
          onActivate(sessionId)
        }
      }}
      className="bg-background relative flex min-h-0 min-w-0 flex-col overflow-hidden"
    >
      <button
        type="button"
        data-pane-close
        aria-label={t("chat.removeSplitPane")}
        title={t("chat.removeSplitPane")}
        onClick={() => onRemove(sessionId)}
        className="text-muted-foreground hover:text-foreground bg-background/85 absolute top-12 right-1 z-30 rounded p-1"
      >
        <IconX className="size-4" />
      </button>
      {isActive && showActiveIndicator && (
        <span
          aria-hidden="true"
          className="bg-foreground/35 pointer-events-none absolute bottom-3 left-1/2 z-20 h-[3px] w-9 -translate-x-1/2 rounded-full"
        />
      )}
      <div
        ref={scrollRef}
        data-session-scroll={sessionId}
        onScroll={onScroll}
        onScrollCapture={(event) => {
          const element = event.currentTarget
          stickToBottomRef.current =
            element.scrollHeight - element.scrollTop <=
            element.clientHeight + 10
        }}
        className="chat-scroll-fade min-h-0 flex-1 overflow-y-auto px-3 pl-5"
      >
        {!isLoaded ? (
          <div className="text-muted-foreground py-6 text-center text-sm">
            {t("chat.loadingMore")}
          </div>
        ) : loadError ? (
          <div className="text-muted-foreground py-6 text-center text-sm">
            {t("chat.historyLoadFailed")}
          </div>
        ) : (
          <div className="mx-auto flex w-full max-w-[49.5rem] flex-col gap-6">
            {messages.length === 0 &&
              !isTyping &&
              !isCompacting &&
              compactionMarkers.length === 0 &&
              emptyContent}
            <ChatMessageList
              messages={messages}
              sessionId={sessionId}
              historyStart={historyStart}
              isTyping={isTyping}
              isCompacting={isCompacting}
              compactionMarkers={compactionMarkers}
              typingStartedAt={typingStartedAt}
              defaultModelName={defaultModelName}
              onOpenFile={onOpenFile}
              onFork={onFork}
              onRespondApproval={onRespondApproval}
              t={t}
            />
          </div>
        )}
      </div>
      <ConversationNavigator
        scrollRef={scrollRef}
        label={t("chat.scrollNavigator", {
          defaultValue: "Navigate conversation",
        })}
        messageLabel={(role, index, preview) =>
          t(
            role === "user"
              ? "chat.jumpToUserMessage"
              : "chat.jumpToAssistantMessage",
            { index: index + 1, preview },
          )
        }
      />
      <ScrollToBottomButton
        scrollRef={scrollRef}
        label={t("chat.scrollToBottom", { defaultValue: "Scroll to bottom" })}
      />
    </section>
  )
}

interface ActiveChatComposerProps {
  activeSessionId: string
  messages: ChatMessage[]
  contextUsage?: ContextUsage
  isAgentRunning: boolean
  inputDisabledReason: ChatInputDisabledReason | null
  sendMessage: (input: {
    content: string
    attachments?: ChatAttachment[]
    stream?: boolean
    sessionId?: string
  }) => boolean
  hasAvailableModels: boolean
  defaultModelName: string
  apiKeyModels: ModelInfo[]
  oauthModels: ModelInfo[]
  localModels: ModelInfo[]
  settingDefault: boolean
  onSetDefaultModel: (modelName: string) => void
}

function ActiveChatComposer({
  activeSessionId,
  messages,
  contextUsage,
  isAgentRunning,
  inputDisabledReason,
  sendMessage,
  hasAvailableModels,
  defaultModelName,
  apiKeyModels,
  oauthModels,
  localModels,
  settingDefault,
  onSetDefaultModel,
}: ActiveChatComposerProps) {
  const { t } = useTranslation()
  const fileInputRef = useRef<HTMLInputElement>(null)
  const dragDepthRef = useRef(0)
  const { input, attachments } =
    useAtomValue(chatDraftsAtom).get(activeSessionId) ?? emptyDraft
  const setInput = useCallback(
    (input: string) => {
      updateChatDraft(activeSessionId, (draft) => ({ ...draft, input }))
    },
    [activeSessionId],
  )
  const appendAttachments = (files: ChatAttachment[]) => {
    updateChatDraft(activeSessionId, (draft) => ({
      ...draft,
      attachments: [...draft.attachments, ...files],
    }))
  }
  const [pendingFollowUps, setPendingFollowUps] = useState<PendingFollowUp[]>(
    [],
  )
  const [isDragActive, setIsDragActive] = useState(false)
  const [composerInsertion, setComposerInsertion] = useAtom(
    composerInsertionAtom,
  )
  const [composerFocusSignal, setComposerFocusSignal] = useAtom(
    composerFocusSignalAtom,
  )
  const handleComposerFocusHandled = useCallback(() => {
    setComposerFocusSignal(0)
  }, [setComposerFocusSignal])

  const slashCommands = useSlashCommands()
  const promptHistory = useMemo(() => getPromptHistory(messages), [messages])
  const { summary: sessionUsage, refresh: refreshSessionUsage } =
    useSessionUsage(activeSessionId, contextUsage)
  const conversationUsage = useMemo<ConversationUsageStats>(() => {
    const fallback = summarizeConversationUsage(messages)
    const sessionCost = sessionUsage?.cost_usd
    return {
      inputTokens: sessionUsage?.input_tokens ?? fallback.inputTokens,
      outputTokens: sessionUsage?.output_tokens ?? fallback.outputTokens,
      costUsd:
        sessionCost !== undefined && sessionCost > 0
          ? sessionCost
          : fallback.costUsd,
      cacheHitPercent: lastReplyCacheHitRate(messages),
    }
  }, [messages, sessionUsage])

  const canInput = inputDisabledReason === null

  useEffect(() => {
    if (!composerInsertion) return
    setInput(composerInsertion.text)
    setComposerFocusSignal((signal) => signal + 1)
    setComposerInsertion(null)
  }, [
    composerInsertion,
    setComposerInsertion,
    setComposerFocusSignal,
    setInput,
  ])

  // Follow-ups composed while the agent was running are sent as a regular
  // next turn once the current one finishes, unless the user steered them.
  useEffect(() => {
    if (
      isAgentRunning ||
      !canInput ||
      getChatState().activeSessionId !== activeSessionId
    )
      return
    const next = nextPendingFollowUp(pendingFollowUps, activeSessionId)
    if (!next) return
    if (
      !sendMessage({
        sessionId: next.sessionId,
        content: next.content,
        attachments: next.attachments,
      })
    ) {
      return
    }
    setPendingFollowUps((current) => removePendingFollowUp(current, next.id))
  }, [activeSessionId, canInput, isAgentRunning, pendingFollowUps, sendMessage])

  const submit = (audio?: ChatAttachment) => {
    if (!canInput || getChatState().activeSessionId !== activeSessionId)
      return false
    const files = audio ? [...attachments, audio] : attachments
    if (!input.trim() && !files.length) return false
    const message = {
      sessionId: activeSessionId,
      content: input,
      attachments: files,
    }
    if (
      !isExecApprovalReply(input, messages) &&
      (isAgentRunning || nextPendingFollowUp(pendingFollowUps, activeSessionId))
    ) {
      const next = { ...message, id: createPendingFollowUpId() }
      setPendingFollowUps((current) => enqueuePendingFollowUp(current, next))
    } else if (!sendMessage(message)) {
      return false
    }
    updateChatDraft(activeSessionId)
    return true
  }

  const handleStop = () => {
    if (!isAgentRunning || !canInput) return
    sendMessage({
      sessionId: activeSessionId,
      content: "/stop",
      attachments: [],
    })
  }

  const handleSteerFollowUp = (id: string) => {
    if (!canInput) return
    const followUp = pendingFollowUps.find((item) => item.id === id)
    if (!followUp || followUp.sessionId !== activeSessionId) return
    if (
      sendMessage({
        sessionId: followUp.sessionId,
        content: followUp.content,
        attachments: followUp.attachments,
      })
    ) {
      setPendingFollowUps((current) => removePendingFollowUp(current, id))
    }
  }

  const handleRemoveFollowUp = (id: string) => {
    setPendingFollowUps((current) => removePendingFollowUp(current, id))
  }

  const handleSendAudio = (attachment: ChatAttachment) => {
    if (submit(attachment)) return true
    appendAttachments([attachment])
    return false
  }

  const handleAddFiles = () => {
    if (!canInput) return
    fileInputRef.current?.click()
  }

  const handleRemoveAttachment = (index: number) => {
    updateChatDraft(activeSessionId, (draft) => ({
      ...draft,
      attachments: draft.attachments.filter((_, i) => i !== index),
    }))
  }

  const appendFiles = async (files: readonly File[]) => {
    if (!canInput || files.length === 0) {
      return
    }

    const nextAttachments = await buildChatAttachments(files, t)
    if (nextAttachments.length === 0) {
      return
    }

    appendAttachments(nextAttachments)
  }

  const handleFileSelection = async (event: ChangeEvent<HTMLInputElement>) => {
    const files = Array.from(event.target.files ?? [])
    event.target.value = ""

    if (files.length === 0) {
      return
    }

    await appendFiles(files)
  }

  const resetDragState = () => {
    dragDepthRef.current = 0
    setIsDragActive(false)
  }

  const handleComposerPaste = async (
    event: ClipboardEvent<HTMLTextAreaElement>,
  ) => {
    const files = getTransferredFiles(event.clipboardData)
    if (files.length === 0) {
      return
    }

    await appendFiles(files)
  }

  const handleComposerDragEnter = (event: DragEvent<HTMLDivElement>) => {
    if (!hasFileTransfer(event.dataTransfer)) {
      return
    }

    event.preventDefault()
    if (!canInput) {
      return
    }
    dragDepthRef.current += 1
    setIsDragActive(true)
  }

  const handleComposerDragLeave = (event: DragEvent<HTMLDivElement>) => {
    if (!hasFileTransfer(event.dataTransfer)) {
      return
    }

    event.preventDefault()
    if (!canInput) {
      resetDragState()
      return
    }
    dragDepthRef.current = Math.max(0, dragDepthRef.current - 1)
    if (dragDepthRef.current === 0) {
      setIsDragActive(false)
    }
  }

  const handleComposerDragOver = (event: DragEvent<HTMLDivElement>) => {
    if (!hasFileTransfer(event.dataTransfer)) {
      return
    }

    event.preventDefault()
    event.dataTransfer.dropEffect = canInput ? "copy" : "none"
  }

  const handleComposerDrop = async (event: DragEvent<HTMLDivElement>) => {
    if (!hasFileTransfer(event.dataTransfer)) {
      return
    }

    event.preventDefault()
    const files = getTransferredFiles(event.dataTransfer)
    resetDragState()

    if (!canInput || files.length === 0) {
      return
    }

    await appendFiles(files)
  }

  const canSubmit =
    canInput && (Boolean(input.trim()) || attachments.length > 0)
  const activePendingFollowUps = pendingFollowUpsForSession(
    pendingFollowUps,
    activeSessionId,
  )

  return (
    <>
      <input
        ref={fileInputRef}
        type="file"
        accept={CHAT_ATTACHMENT_ACCEPT}
        multiple
        className="hidden"
        onChange={handleFileSelection}
      />

      <ChatComposer
        key={activeSessionId}
        input={input}
        attachments={attachments}
        onInputChange={setInput}
        onAddFiles={handleAddFiles}
        onPaste={handleComposerPaste}
        onDragEnter={handleComposerDragEnter}
        onDragLeave={handleComposerDragLeave}
        onDragOver={handleComposerDragOver}
        onDrop={handleComposerDrop}
        onRemoveAttachment={handleRemoveAttachment}
        onSend={() => submit()}
        onStop={handleStop}
        onSendAudio={handleSendAudio}
        pendingFollowUps={activePendingFollowUps}
        onSteerFollowUp={handleSteerFollowUp}
        onRemoveFollowUp={handleRemoveFollowUp}
        modelSelector={
          hasAvailableModels ? (
            <ModelSelector
              defaultModelName={defaultModelName}
              apiKeyModels={apiKeyModels}
              oauthModels={oauthModels}
              localModels={localModels}
              disabled={settingDefault}
              onValueChange={onSetDefaultModel}
            />
          ) : null
        }
        onContextDetail={() => {
          if (
            sendMessage({
              sessionId: activeSessionId,
              content: "/context",
              attachments: [],
            })
          ) {
            setInput("")
          }
        }}
        onContextOpen={refreshSessionUsage}
        inputDisabledReason={inputDisabledReason}
        canSend={canSubmit}
        isTyping={isAgentRunning}
        isDragActive={isDragActive}
        contextUsage={contextUsage}
        conversationUsage={conversationUsage}
        slashCommands={slashCommands}
        promptHistory={promptHistory}
        focusSignal={composerFocusSignal}
        onFocusHandled={handleComposerFocusHandled}
      />
    </>
  )
}

export function ChatPage() {
  const { t } = useTranslation()
  const scrollRef = useRef<HTMLDivElement>(null)
  const [isAtBottom, setIsAtBottom] = useState(true)
  const [filePreviewPath, setFilePreviewPath] = useState("")
  const [filePreviewWidth, setFilePreviewWidth] = useState(420)
  const fileResizeRef = useRef<{
    pointerId: number
    x: number
    width: number
  } | null>(null)
  const pendingPrepend = useRef<{
    element: HTMLDivElement
    sessionId: string
    height: number
    top: number
  } | null>(null)
  const pendingReturnTargetRef = useRef<{
    sessionId: string
    messageIndex: number
  } | null>(null)
  const [splitGroups, setSplitGroups] = useAtom(splitConversationsAtom)
  const [splitLayouts, setSplitLayouts] = useAtom(splitLayoutsAtom)
  const [pendingScrollTarget, setPendingScrollTarget] = useAtom(
    pendingScrollTargetAtom,
  )
  const sessionTitles = useAtomValue(sessionTitlesAtom)
  const splitSessionStates = useAtomValue(splitSessionStatesAtom)
  const sessionRunning = useAtomValue(sessionRunningAtom)
  const sessionStartedAt = useAtomValue(sessionStartedAtAtom)

  const {
    messages,
    connectionState,
    isTyping,
    isCompacting,
    compactionMarkers,
    activeSessionId,
    historyStart,
    hasHydratedActiveSession,
    hasMoreHistory,
    contextUsage,
    forkedFrom,
    forkIndex,
    sendMessage,
    switchSession,
    loadOlderHistory,
    newSplitChat,
  } = usePicoChat()

  // isTyping only tracks the "waiting for the model" phase, while the activity
  // stream keeps reporting the session as running until the turn is complete.
  const isAgentRunning = isTyping || Boolean(sessionRunning[activeSessionId])

  const activeSplitGroup = splitGroups.find((group) =>
    group.includes(activeSessionId),
  )
  const activeSplitLayout = activeSplitGroup
    ? (splitLayouts[splitGroupKey(activeSplitGroup)] ?? "columns")
    : "columns"
  const ActiveSplitLayoutIcon =
    SPLIT_LAYOUTS.find((option) => option.value === activeSplitLayout)?.icon ??
    IconLayoutColumns
  const getActiveScroller = useCallback(() => {
    const root = scrollRef.current
    if (!root) return null
    if (root.dataset.sessionScroll === activeSessionId) return root
    return (
      Array.from(
        root.querySelectorAll<HTMLDivElement>("[data-session-scroll]"),
      ).find((element) => element.dataset.sessionScroll === activeSessionId) ??
      null
    )
  }, [activeSessionId])

  const { state: gwState } = useGateway()
  const isGatewayRunning = gwState === "running"

  const {
    defaultModelName,
    hasAvailableModels,
    apiKeyModels,
    oauthModels,
    localModels,
    settingDefault,
    handleSetDefault,
  } = useChatModels({ isConnected: isGatewayRunning })
  const hasDefaultModel = Boolean(defaultModelName)
  const inputDisabledReason = resolveChatInputDisabledReason({
    hasDefaultModel,
    connectionState,
    gatewayState: gwState,
  })

  const handleOpenFile = useCallback((path: string) => {
    setFilePreviewPath(path)
  }, [])

  const handleResizeFilePreview = (
    event: React.PointerEvent<HTMLDivElement>,
  ) => {
    const drag = fileResizeRef.current
    if (!drag || drag.pointerId !== event.pointerId) return
    const max = Math.min(window.innerWidth * 0.72, 900)
    setFilePreviewWidth(
      Math.max(
        MIN_FILE_PREVIEW_WIDTH,
        Math.min(max, drag.width + drag.x - event.clientX),
      ),
    )
  }

  useEffect(() => {
    const target = pendingReturnTargetRef.current
    if (!target || target.sessionId !== activeSessionId) return
    const index = target.messageIndex
    if (index < historyStart && hasMoreHistory) {
      let cancelled = false
      void loadOlderHistory(activeSessionId).then((loaded) => {
        if (
          !cancelled &&
          !loaded &&
          pendingReturnTargetRef.current === target
        ) {
          pendingReturnTargetRef.current = null
        }
      })
      return () => {
        cancelled = true
      }
    }
    pendingReturnTargetRef.current = null
    requestAnimationFrame(() => {
      getActiveScroller()
        ?.querySelector(`[data-chat-index="${index}"]`)
        ?.scrollIntoView({ block: "center" })
    })
  }, [
    activeSessionId,
    hasMoreHistory,
    historyStart,
    loadOlderHistory,
    messages,
    getActiveScroller,
  ])

  useEffect(() => {
    if (!pendingScrollTarget) return
    if (pendingScrollTarget.sessionId !== activeSessionId) return

    const index = pendingScrollTarget.messageIndex
    if (index < historyStart && hasMoreHistory) {
      let cancelled = false
      void loadOlderHistory(activeSessionId).then((loaded) => {
        if (!cancelled && !loaded) {
          setPendingScrollTarget((current) =>
            current === pendingScrollTarget ? null : current,
          )
        }
      })
      return () => {
        cancelled = true
      }
    }

    setPendingScrollTarget(null)
    setIsAtBottom(false)
    requestAnimationFrame(() => {
      getActiveScroller()
        ?.querySelector(`[data-chat-index="${index}"]`)
        ?.scrollIntoView({ block: "center" })
    })
  }, [
    pendingScrollTarget,
    activeSessionId,
    hasMoreHistory,
    historyStart,
    messages,
    loadOlderHistory,
    getActiveScroller,
    setPendingScrollTarget,
  ])

  const handleFork = useCallback(
    async (sessionId: string, messageIndex: number, messageId?: string) => {
      try {
        const fork = await forkSession(sessionId, messageIndex, messageId)
        await switchSession(fork.id)
      } catch (error) {
        console.error("Failed to fork conversation:", error)
        toast.error(t("chat.forkFailed"))
      }
    },
    [switchSession, t],
  )

  // Approval replies are handled by the agent loop before steering, so they
  // must bypass the composer's follow-up queue while the turn is blocked, and
  // route directly to the originating split pane's session.
  const respondToExecApproval = useCallback(
    (sessionId: string, action: "approve" | "deny", token: string) =>
      sendMessage({
        content: `${action} ${token}`,
        attachments: [],
        sessionId,
      }),
    [sendMessage],
  )

  const handleActivateSplitPane = useCallback(
    (sessionId: string) => {
      void switchSession(sessionId)
    },
    [switchSession],
  )

  const syncScrollState = useCallback((element: HTMLDivElement) => {
    const { clientHeight, scrollHeight, scrollTop } = element
    setIsAtBottom(scrollHeight - scrollTop <= clientHeight + 10)
  }, [])

  const handleScroll = useCallback(
    (e: React.UIEvent<HTMLDivElement>) => {
      const element = e.currentTarget
      if (element.dataset.sessionScroll !== activeSessionId) return
      syncScrollState(element)
      // One page can receive many scroll events. Track the last position
      // before layout changes and restore it once, even with scroll anchoring.
      const pending = pendingPrepend.current
      if (
        pending?.element === element &&
        pending.sessionId === activeSessionId
      ) {
        if (pending.height === element.scrollHeight)
          pending.top = element.scrollTop
        return
      }
      if (element.scrollTop > 16 || !hasMoreHistory) return
      const anchor = {
        element,
        sessionId: activeSessionId,
        height: element.scrollHeight,
        top: element.scrollTop,
      }
      pendingPrepend.current = anchor
      void loadOlderHistory(activeSessionId).then((loaded) => {
        if (pendingPrepend.current !== anchor) return
        if (!loaded) {
          pendingPrepend.current = null
          return
        }
        requestAnimationFrame(() => {
          if (pendingPrepend.current !== anchor) return
          pendingPrepend.current = null
          if (
            getActiveScroller() !== element ||
            getChatState().activeSessionId !== activeSessionId
          )
            return
          element.scrollTop = anchor.top + element.scrollHeight - anchor.height
          syncScrollState(element)
        })
      })
    },
    [
      activeSessionId,
      getActiveScroller,
      hasMoreHistory,
      loadOlderHistory,
      syncScrollState,
    ],
  )

  useEffect(() => {
    if (activeSplitGroup) return
    const activeScroller = getActiveScroller()
    if (activeScroller) {
      if (isAtBottom) {
        activeScroller.scrollTop = activeScroller.scrollHeight
      }
      syncScrollState(activeScroller)
    }
  }, [
    messages,
    isTyping,
    isCompacting,
    compactionMarkers,
    isAtBottom,
    activeSplitGroup,
    getActiveScroller,
    syncScrollState,
  ])

  const handleRemoveSplitPane = useCallback(
    (sessionId: string) => {
      const remaining = activeSplitGroup?.filter((id) => id !== sessionId)
      const removePane = () =>
        setSplitGroups((groups) => removeSplitConversation(groups, sessionId))

      if (sessionId === activeSessionId && remaining?.[0]) {
        setIsAtBottom(true)
        void switchSession(remaining[0]).then((switched) => {
          if (switched) removePane()
        })
        return
      }
      removePane()
    },
    [activeSessionId, activeSplitGroup, setSplitGroups, switchSession],
  )

  const handleAddSplitPane = async (
    layout: SplitLayout = activeSplitLayout,
  ) => {
    if (activeSplitGroup && activeSplitGroup.length >= 4) return
    await newSplitChat(layout)
  }

  const handleSplitLayoutChange = (value: string) => {
    const layout = value as SplitLayout
    if (!activeSplitGroup) {
      void handleAddSplitPane(layout)
      return
    }
    setSplitLayouts((layouts) => ({
      ...layouts,
      [splitGroupKey(activeSplitGroup)]: layout,
    }))
  }

  const activeEmptyState = (
    <ChatEmptyState
      hasAvailableModels={hasAvailableModels}
      defaultModelName={defaultModelName}
      isConnected={isGatewayRunning}
    />
  )

  return (
    <div className="chat-font relative flex h-full flex-col bg-[var(--conversation-background)]">
      <PageHeader title="" className="bg-[var(--conversation-background)]">
        <div className="flex items-center gap-0.5">
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <Button
                type="button"
                variant="ghost"
                size="icon"
                aria-label={t("chat.paneLayout")}
                title={t("chat.paneLayout")}
                className="text-muted-foreground hover:text-foreground h-8 w-8 rounded-full"
              >
                <ActiveSplitLayoutIcon className="size-4" />
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end">
              <DropdownMenuLabel>{t("chat.paneLayout")}</DropdownMenuLabel>
              <DropdownMenuSeparator />
              <DropdownMenuRadioGroup
                value={activeSplitGroup ? activeSplitLayout : ""}
                onValueChange={handleSplitLayoutChange}
              >
                {SPLIT_LAYOUTS.map(({ value, label, icon: LayoutIcon }) => (
                  <DropdownMenuRadioItem key={value} value={value}>
                    <LayoutIcon className="size-4" />
                    {t(`chat.splitLayouts.${value}`, { defaultValue: label })}
                  </DropdownMenuRadioItem>
                ))}
              </DropdownMenuRadioGroup>
            </DropdownMenuContent>
          </DropdownMenu>
          <Button
            type="button"
            variant="ghost"
            size="icon"
            disabled={activeSplitGroup?.length === 4}
            aria-label={t("chat.addSplitPane")}
            title={t("chat.addSplitPane")}
            onClick={() => void handleAddSplitPane()}
            className="text-muted-foreground hover:text-foreground h-8 w-8 rounded-full"
          >
            <IconPlus className="size-4" />
          </Button>
        </div>
      </PageHeader>

      {forkedFrom && (
        <div className="border-border flex items-center justify-between gap-3 border-b px-4 py-2 text-sm">
          <span className="text-muted-foreground flex items-center gap-2">
            <IconGitFork className="size-4" />
            {t("chat.forkedConversation")}
          </span>
          <Button
            variant="ghost"
            size="sm"
            className="gap-2"
            onClick={() => {
              pendingReturnTargetRef.current = {
                sessionId: forkedFrom,
                messageIndex: forkIndex ?? 0,
              }
              setIsAtBottom(false)
              void switchSession(forkedFrom)
            }}
          >
            <IconArrowBackUp className="size-4" />
            {t("chat.backToOriginal")}
          </Button>
        </div>
      )}

      <div className="relative flex min-h-0 flex-1">
        <section className="flex min-h-0 min-w-0 flex-1 flex-col">
          {activeSplitGroup ? (
            <div ref={scrollRef} className="min-h-0 flex-1 overflow-hidden">
              <SplitConversationView
                sessions={activeSplitGroup}
                layout={activeSplitLayout}
                activeSessionId={activeSessionId}
                activeHistoryStart={historyStart}
                hasHydratedActiveSession={hasHydratedActiveSession}
                sessionTitles={sessionTitles}
                splitSessionStates={splitSessionStates}
                messages={messages}
                isTyping={isTyping}
                isCompacting={isCompacting}
                compactionMarkers={compactionMarkers}
                defaultModelName={defaultModelName}
                onOpenFile={handleOpenFile}
                onFork={handleFork}
                onRespondApproval={respondToExecApproval}
                sessionStartedAt={sessionStartedAt}
                onActivate={handleActivateSplitPane}
                onRemove={handleRemoveSplitPane}
                onScroll={handleScroll}
                activeEmptyState={activeEmptyState}
                t={t}
              />
            </div>
          ) : (
            <div className="relative flex min-h-0 flex-1">
              <div
                ref={scrollRef}
                data-session-scroll={activeSessionId}
                onScroll={handleScroll}
                className="chat-scroll-fade min-h-0 flex-1 [scrollbar-gutter:stable] overflow-y-auto px-4 md:px-8 lg:px-24 xl:px-48"
              >
                <div className="mx-auto flex w-full max-w-[49.5rem] flex-col gap-8">
                  {messages.length === 0 &&
                    !isTyping &&
                    !isCompacting &&
                    compactionMarkers.length === 0 &&
                    activeEmptyState}
                  <ChatMessageList
                    messages={messages}
                    sessionId={activeSessionId}
                    historyStart={historyStart}
                    isTyping={isTyping}
                    isCompacting={isCompacting}
                    compactionMarkers={compactionMarkers}
                    typingStartedAt={sessionStartedAt[activeSessionId]}
                    defaultModelName={defaultModelName}
                    onOpenFile={handleOpenFile}
                    onFork={handleFork}
                    onRespondApproval={respondToExecApproval}
                    t={t}
                  />
                </div>
              </div>
              <ConversationNavigator
                scrollRef={scrollRef}
                label={t("chat.scrollNavigator", {
                  defaultValue: "Navigate conversation",
                })}
                messageLabel={(role, index, preview) =>
                  t(
                    role === "user"
                      ? "chat.jumpToUserMessage"
                      : "chat.jumpToAssistantMessage",
                    { index: index + 1, preview },
                  )
                }
              />
              <ScrollToBottomButton
                scrollRef={scrollRef}
                label={t("chat.scrollToBottom", {
                  defaultValue: "Scroll to bottom",
                })}
              />
            </div>
          )}

          <ActiveChatComposer
            activeSessionId={activeSessionId}
            messages={messages}
            contextUsage={contextUsage}
            isAgentRunning={isAgentRunning}
            inputDisabledReason={inputDisabledReason}
            sendMessage={sendMessage}
            hasAvailableModels={hasAvailableModels}
            defaultModelName={defaultModelName}
            apiKeyModels={apiKeyModels}
            oauthModels={oauthModels}
            localModels={localModels}
            settingDefault={settingDefault}
            onSetDefaultModel={handleSetDefault}
          />
        </section>

        {filePreviewPath && (
          <>
            <div
              role="separator"
              aria-label={t("chat.resizeFilePreview", {
                defaultValue: "Resize file preview",
              })}
              aria-orientation="vertical"
              aria-valuemin={MIN_FILE_PREVIEW_WIDTH}
              aria-valuemax={900}
              aria-valuenow={Math.round(filePreviewWidth)}
              tabIndex={0}
              className="group border-border/70 hover:border-primary focus-visible:border-primary focus-visible:ring-ring relative z-10 hidden w-2 shrink-0 cursor-col-resize touch-none items-center justify-center border-l outline-none focus-visible:ring-2 focus-visible:ring-inset sm:flex"
              onPointerDown={(event) => {
                if (event.button !== 0) return
                event.preventDefault()
                event.currentTarget.setPointerCapture(event.pointerId)
                fileResizeRef.current = {
                  pointerId: event.pointerId,
                  x: event.clientX,
                  width: filePreviewWidth,
                }
              }}
              onPointerMove={handleResizeFilePreview}
              onPointerUp={(event) => {
                fileResizeRef.current = null
                if (event.currentTarget.hasPointerCapture(event.pointerId)) {
                  event.currentTarget.releasePointerCapture(event.pointerId)
                }
              }}
              onPointerCancel={() => {
                fileResizeRef.current = null
              }}
              onLostPointerCapture={() => {
                fileResizeRef.current = null
              }}
              onKeyDown={(event) => {
                if (event.key === "ArrowLeft") {
                  setFilePreviewWidth((width) => Math.min(width + 24, 900))
                } else if (event.key === "ArrowRight") {
                  setFilePreviewWidth((width) =>
                    Math.max(width - 24, MIN_FILE_PREVIEW_WIDTH),
                  )
                } else if (event.key === "Home") {
                  setFilePreviewWidth(MIN_FILE_PREVIEW_WIDTH)
                } else if (event.key === "End") {
                  setFilePreviewWidth(900)
                } else {
                  return
                }
                event.preventDefault()
              }}
            >
              <span className="bg-border/80 group-hover:bg-primary group-focus-visible:bg-primary h-10 w-px transition-colors" />
            </div>
            <FilePreviewPanel
              activePath={filePreviewPath}
              onClose={() => setFilePreviewPath("")}
              width={filePreviewWidth}
            />
          </>
        )}
      </div>
    </div>
  )
}
