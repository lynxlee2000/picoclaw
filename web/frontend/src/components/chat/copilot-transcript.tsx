import {
  CopilotChatAssistantMessage,
  CopilotChatAttachmentRenderer,
  CopilotChatConfigurationProvider,
  CopilotChatMessageView,
  CopilotChatReasoningMessage,
  type CopilotChatWorkSummaryProps,
  type Message,
  type MessageGroupWrapperProps,
  WildcardToolCallRender,
  messageGroup,
  messageRow,
} from "@copilotkit/react-core/v2"
import {
  CopilotKitContext,
  CopilotKitCoreReact,
  EMPTY_SET,
} from "@copilotkit/react-core/v2/context"
// Keep this explicit. Vite can tree-shake the barrel’s CSS side effect.
import "@copilotkit/react-core/v2/styles.css"
import {
  IconChevronRight,
  IconGitFork,
  IconLoader2,
  IconTool,
} from "@tabler/icons-react"
import {
  type ComponentProps,
  type ReactNode,
  Suspense,
  createContext,
  lazy,
  memo,
  useContext,
  useMemo,
  useState,
} from "react"
import { useTranslation } from "react-i18next"
import { z } from "zod"

import {
  resendCancelledMessage,
  submitInteraction,
} from "@/features/chat/controller"
import { copilotMessages, previewPath } from "@/features/chat/copilot-messages"
import { linkifyMarkdownPaths } from "@/features/chat/file-links"
import { formatMessageTime } from "@/hooks/use-pico-chat"
import { type ChatMessage, type CompactionMarker } from "@/store/chat"

import { ApprovalMessage } from "./approval-message"
import { CompactionIndicator } from "./compaction-indicator"
import { ModelFailoverItem } from "./model-failover"
import "./transcript.css"
import { TurnStats } from "./turn-stats"

const A2uiView = lazy(() => import("@/features/a2ui/surface"))

interface Props {
  messages: ChatMessage[]
  sessionId: string
  historyStart: number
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
}

const Pane = createContext<
  (Props & { rows: Map<string, { row: ChatMessage; index: number }> }) | null
>(null)

// Linkify only the display slot. CopilotKit copies the unmodified message.
function FileMarkdown({
  content,
  ...props
}: ComponentProps<typeof CopilotChatAssistantMessage.MarkdownRenderer>) {
  const linked = useMemo(() => linkifyMarkdownPaths(content), [content])
  return (
    <CopilotChatAssistantMessage.MarkdownRenderer {...props} content={linked} />
  )
}
const Entry = createContext<{ row: ChatMessage; index: number } | null>(null)

function MessageActions({ children }: { children?: ReactNode }) {
  const { row, index } = useContext(Entry)!
  const { sessionId, onFork, defaultModelName } = useContext(Pane)!
  const { t, i18n } = useTranslation()
  const user = row.role === "user"
  const answer = !user && (!row.kind || row.kind === "normal")
  const time = formatMessageTime(row.timestamp, i18n?.language)
  return (
    <div
      className="chat-actions"
      data-alert={
        row.delivery === "unconfirmed" ||
        row.delivery === "cancelled" ||
        undefined
      }
    >
      {children}
      <span className="chat-time" title={time.full} aria-label={time.full}>
        {time.short}
      </span>
      {row.delivery === "unconfirmed" && (
        <span role="status">{t("chat.messageUnconfirmed")}</span>
      )}
      {user && row.delivery === "cancelled" && (
        <>
          <span>{t("chat.messageCancelled")}</span>
          <button
            type="button"
            className="underline"
            onClick={() => resendCancelledMessage(sessionId, row.id)}
          >
            {t("chat.resendMessage")}
          </button>
        </>
      )}
      {answer && (row.a2ui || row.content.trim()) && (
        <button
          type="button"
          title={t("chat.forkAtMessage")}
          aria-label={t("chat.forkAtMessage")}
          onClick={() => onFork(sessionId, index, row.id)}
        >
          <IconGitFork className="size-4" />
        </button>
      )}
      {answer &&
        row.usage &&
        (row.usage.total_tokens > 0 || row.usage.cost_usd !== undefined) && (
          <TurnStats
            usage={
              row.usage.elapsed_ms === undefined && row.turnElapsedMs
                ? { ...row.usage, elapsed_ms: row.turnElapsedMs }
                : row.usage
            }
            modelName={row.modelName}
            isDefaultModel={row.modelName === defaultModelName}
          />
        )}
    </div>
  )
}

function ReasoningHeader(
  props: ComponentProps<typeof CopilotChatReasoningMessage.Header>,
) {
  const { t } = useTranslation()
  return (
    <CopilotChatReasoningMessage.Header
      {...props}
      label={t("chat.reasoningLabel")}
    />
  )
}

function WorkSummary({
  isWorking,
  isOpen,
  calls,
  onClick,
}: CopilotChatWorkSummaryProps) {
  const { t } = useTranslation()
  const notes = new Set(
    calls
      .map(({ toolCall }) => toolCall.metadata?.explanation)
      .filter(
        (value): value is string =>
          typeof value === "string" && value.trim().length > 0,
      ),
  )
  const failures = calls.filter((c) => c.toolMessage?.error).length
  const stopped = !isWorking && calls.some((c) => !c.toolMessage)
  const names = [...new Set(calls.map((c) => c.toolCall.function.name))].join(
    ", ",
  )
  if (!calls.length && !isWorking) return <></>
  return (
    <>
      <button
        type="button"
        className="chat-work"
        aria-expanded={isOpen}
        onClick={onClick}
      >
        {isWorking ? (
          <IconLoader2 className="motion-safe:animate-spin" />
        ) : (
          <IconTool />
        )}
        <span>
          {isWorking
            ? t("chat.toolsWorking")
            : t("chat.toolsUsed", { count: calls.length })}
        </span>
        {names && (
          <span className="chat-work-names" title={names}>
            {names}
          </span>
        )}
        {failures > 0 ? (
          <span className="text-destructive">
            {t("chat.toolFailed")} · {failures}
          </span>
        ) : stopped ? (
          <span>{t("chat.toolStopped")}</span>
        ) : null}
        <IconChevronRight className={isOpen ? "rotate-90" : ""} />
      </button>
      {isOpen &&
        Array.from(notes, (note) => (
          <p key={note} className="chat-note">
            {note}
          </p>
        ))}
    </>
  )
}
const reasoningSlot = { header: ReasoningHeader }
const userSlot = { toolbar: MessageActions }
const assistantSlot = {
  markdownRenderer: FileMarkdown,
  toolbar: MessageActions,
}

function SurfaceActivity({ message }: { message: { id: string } }) {
  const { sessionId, rows } = useContext(Pane)!
  const row = rows.get(message.id)?.row
  if (!row?.a2ui) return null
  return (
    <Suspense>
      <A2uiView
        key={sessionId + ":" + message.id}
        content={row.a2ui}
        sessionId={sessionId}
        pending={!!row.interactionId}
        submit={submitInteraction}
      />
    </Suspense>
  )
}

function GatewayActivity({ content }: { content: { id: string } }) {
  const { sessionId, rows, onRespondApproval } = useContext(Pane)!
  const row = rows.get(content.id)?.row
  return row ? (
    <ActivityBody
      row={row}
      sessionId={sessionId}
      onRespondApproval={onRespondApproval}
    />
  ) : null
}
const ActivityBody = memo(function ActivityBody({
  row,
  sessionId,
  onRespondApproval,
}: Pick<Props, "sessionId" | "onRespondApproval"> & { row: ChatMessage }) {
  if (row.kind === "tool_feedback" || row.kind === "approval_notice")
    return (
      <div role="status" className="text-muted-foreground text-sm">
        {row.content}
      </div>
    )
  const approval = row.approval
  if (approval)
    return (
      <ApprovalMessage
        approval={approval}
        onApprove={() =>
          onRespondApproval(sessionId, "approve", approval.token)
        }
        onDeny={() => onRespondApproval(sessionId, "deny", approval.token)}
      />
    )
  return (
    <ModelFailoverItem failover={row.failover} fallbackContent={row.content} />
  )
})

// Keep the gateway's history anchors and delivery controls outside the
// framework's message body. Tool results are consumed by the built-in cards.
function JournalAnchor({ groupKey, children }: MessageGroupWrapperProps) {
  const { t } = useTranslation()
  const { rows, compactionMarkers } = useContext(Pane)!
  const entry = rows.get(groupKey)
  if (!entry) return null
  const { row, index } = entry
  const user = row.role === "user"
  const answer = !user && (!row.kind || row.kind === "normal")
  return (
    <>
      <div
        data-chat-index={index}
        data-journal-id={row.id}
        data-chat-role={row.role}
        data-chat-kind={row.a2ui ? "a2ui" : (row.kind ?? "normal")}
        data-chat-preview={row.content.replace(/\s+/g, " ").trim().slice(0, 80)}
        className="chat-entry min-w-0 [overflow-wrap:anywhere]"
      >
        <Entry.Provider value={entry}>
          {user && !row.content.trim() && row.attachments?.length
            ? null
            : children}
          {row.toolCalls?.map((call, i) => (
            <div key={call.id ?? i} className="text-muted-foreground text-xs">
              {call.state === "skipped" && (
                <div>
                  {call.function?.name} · {t("chat.toolSkipped")}
                </div>
              )}
              {call.state === "run" && call.output && (
                <pre
                  role="log"
                  aria-label={call.function?.name}
                  className="max-h-48 overflow-auto whitespace-pre-wrap"
                >
                  {call.output}
                </pre>
              )}
            </div>
          ))}
          {row.attachments?.map(({ url, type, filename }, i) => (
            <div key={i} className={user ? "flex justify-end" : "flex"}>
              {type === "image" ? (
                url.startsWith("data:") ? (
                  <img
                    className="max-h-72 max-w-full"
                    alt={filename || t("chat.uploadedImage")}
                    src={url}
                  />
                ) : (
                  <a href={url} target="_blank" rel="noreferrer">
                    <img
                      className="max-h-72 max-w-full"
                      alt={filename || t("chat.uploadedImage")}
                      src={url}
                    />
                  </a>
                )
              ) : (
                <CopilotChatAttachmentRenderer
                  type={type === "file" ? "document" : type}
                  filename={filename}
                  source={{
                    type: "url",
                    value: url,
                    mimeType: row.attachments?.[i].contentType,
                  }}
                />
              )}
            </div>
          ))}
          {(!row.content.trim() || row.a2ui) && (user || answer) && (
            <MessageActions />
          )}
        </Entry.Provider>
      </div>
      {compactionMarkers
        .filter((m) => m.afterMessageId === row.id)
        .map((m) => (
          <CompactionIndicator key={m.id} phase="completed" />
        ))}
    </>
  )
}
function journalRows(messages: Message[]) {
  return messages.map((m) =>
    m.role === "tool"
      ? messageRow(m)
      : messageGroup({ key: m.id, messages: [m], wrapper: JournalAnchor }),
  )
}

// MessageView probes for a runtime agent even in controlled mode. The
// Gateway owns execution, so this view has no default runtime subscription.
// Use the public read-only registry for this optional lookup.
class TranscriptCore extends CopilotKitCoreReact {
  override getAgent(id: string) {
    if (id === "default" && !Object.hasOwn(this.agents, id)) return undefined
    return super.getAgent(id)
  }
}

export const ChatMessageList = memo(function ChatMessageList(props: Props) {
  const { messages, historyStart, isTyping, isCompacting, sessionId } = props
  const { t } = useTranslation()
  // Controlled transcript: no HTTP runtime, agent discovery or second socket.
  const [copilotkit] = useState(
    () =>
      new TranscriptCore({
        renderToolCalls: [WildcardToolCallRender],
        renderActivityMessages: [
          {
            activityType: "a2ui-surface",
            content: z.object({
              a2ui_operations: z.array(z.unknown()),
              revision: z.string(),
            }),
            render: SurfaceActivity,
          },
          {
            activityType: "picoclaw",
            content: z.object({ id: z.string() }),
            render: GatewayActivity,
          },
        ],
      }),
  )
  const view = useMemo(() => copilotMessages(messages), [messages])
  const rows = useMemo(
    () =>
      new Map(
        messages.map((row, i) => [
          row.id,
          { row, index: row.historyIndex ?? historyStart + i },
        ]),
      ),
    [messages, historyStart],
  )
  const executing = view.executingToolCallIds.size
    ? view.executingToolCallIds
    : EMPTY_SET
  const context = useMemo(
    () => ({
      copilotkit,
      executingToolCallIds: executing,
      showIntelligenceIndicator: false,
    }),
    [copilotkit, executing],
  )
  const pane = useMemo(() => ({ ...props, rows }), [props, rows])
  return (
    <Pane.Provider value={pane}>
      <CopilotKitContext.Provider value={context}>
        <CopilotChatConfigurationProvider
          threadId={sessionId}
          labels={{
            reasoningMessageThinkingLabel: t("chat.reasoningLabel"),
            assistantMessageToolbarCopyMessageLabel: t("chat.copyMessage"),
            assistantMessageToolbarCopyCodeLabel: t("chat.copyCode"),
            assistantMessageToolbarCopyCodeCopiedLabel: t("chat.copiedLabel"),
            userMessageToolbarCopyMessageLabel: t("chat.copyMessage"),
          }}
        >
          <div
            className="copilotKitChat pico-transcript min-w-0"
            onClickCapture={(event) => {
              if (!(event.target instanceof Element)) return
              const link = event.target.closest(".copilotKitAssistantMessage a")
              if (!link) return
              const href = link.getAttribute("href")
              if (!href) return
              try {
                const url = new URL(href, window.location.origin)
                if (url.origin !== window.location.origin) return
                if (url.pathname !== "/api/files/preview") return
                const path = url.searchParams.get("path")
                if (path && !link.hasAttribute("download")) {
                  event.preventDefault()
                  props.onOpenFile(
                    previewPath(
                      path,
                      messages,
                      link.closest<HTMLElement>("[data-journal-id]")?.dataset
                        .journalId ?? "",
                    ),
                  )
                }
              } catch {
                /* Keep malformed links inert. */
              }
            }}
          >
            {props.compactionMarkers
              .filter((m) => !m.afterMessageId)
              .map((m) => (
                <CompactionIndicator key={m.id} phase="completed" />
              ))}
            <CopilotChatMessageView
              key={sessionId}
              messages={view.messages}
              isRunning={isTyping && !isCompacting}
              assistantMessage={assistantSlot}
              groupMessages={journalRows}
              messageFeedback={false}
              toolCallDisplay="turn"
              userMessage={userSlot}
              reasoningMessage={reasoningSlot}
              workSummary={WorkSummary}
            />
            {isCompacting && <CompactionIndicator phase="running" />}
          </div>
        </CopilotChatConfigurationProvider>
      </CopilotKitContext.Provider>
    </Pane.Provider>
  )
})
