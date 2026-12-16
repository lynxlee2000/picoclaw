import { launcherFetch } from "@/api/http"

export interface SessionSummary {
  id: string
  title: string
  preview: string
  message_count: number
  created: string
  updated: string
  forked_from?: string
  fork_index?: number
}

export interface TurnReceipt {
  turn_id: string
  turn_status: "completed" | "failed" | "stopped"
  elapsed_ms?: number
  cancelled_input_ids?: string[]
}

export interface SessionDetail {
  id: string
  /** Display offset for search and fork navigation. */
  start: number
  /** Exclusive source record cursor, zero at the beginning. */
  next_before: number
  history_epoch?: string
  total: number
  turns?: TurnReceipt[]
  messages: {
    id: string
    turn_id?: string
    index: number
    role: "user" | "assistant"
    content: string
    created_at?: string
    kind?: "normal" | "thought" | "tool_calls" | "tool_feedback"
    model_name?: string
    usage?: {
      input_tokens?: number
      output_tokens?: number
      total_tokens?: number
      cache_read_tokens?: number
      cache_creation_tokens?: number
      requests?: number
      context_tokens?: number
      duration_ms?: number
      elapsed_ms?: number
      tool_duration_ms?: number
      tool_calls?: number
      average_ttft_ms?: number
      cost_usd?: number
    }
    media?: string[]
    attachments?: {
      type?: "image" | "audio" | "video" | "file"
      url: string
      filename?: string
      content_type?: string
    }[]
    tool_calls?: {
      id?: string
      type?: string
      function?: {
        name?: string
        arguments?: string
      }
      extra_content?: {
        tool_feedback_explanation?: string
      }
      input?: string
      output?: string
      state?: string
    }[]
  }[]
  summary: string
  created: string
  updated: string
  forked_from?: string
  fork_index?: number
  context_usage?: {
    used_tokens: number
    total_tokens: number
    history_tokens?: number
    compress_at_tokens?: number
    summarize_at_tokens?: number
    used_percent?: number
  }
}

export interface SessionUsageSummary {
  input_tokens: number
  output_tokens: number
  total_tokens: number
  cache_read_tokens?: number
  cache_creation_tokens?: number
  cost_usd?: number
  requests?: number
  turns?: number
}

export interface SessionSearchResult {
  session_id: string
  title: string
  role: "user" | "assistant"
  snippet: string
  match_start: number
  match_end: number
  message_index: number
  updated: string
}

export interface SessionSearchResponse {
  query: string
  results: SessionSearchResult[]
  limit: number
  offset: number
  has_more: boolean
  truncated: boolean
}

export async function forkSession(
  id: string,
  messageIndex: number,
  messageId?: string,
): Promise<{ id: string; forked_from: string; fork_index: number }> {
  const payload: { message_index: number; message_id?: string } = {
    message_index: messageIndex,
  }
  if (messageId) {
    payload.message_id = messageId
  }
  const res = await launcherFetch(
    `/api/sessions/${encodeURIComponent(id)}/fork`,
    {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    },
  )
  if (!res.ok) throw new Error(`Failed to fork session: ${res.status}`)
  return res.json()
}

export async function getSessions(
  offset: number = 0,
  limit: number = 20,
): Promise<SessionSummary[]> {
  const params = new URLSearchParams({
    offset: offset.toString(),
    limit: limit.toString(),
  })

  const res = await launcherFetch(`/api/sessions?${params.toString()}`)
  if (!res.ok) {
    throw new Error(`Failed to fetch sessions: ${res.status}`)
  }
  return res.json()
}

export async function getSessionHistory(
  id: string,
  before?: number,
  limit = 50,
  signal?: AbortSignal,
): Promise<SessionDetail> {
  const params = new URLSearchParams({ limit: String(limit) })
  if (before !== undefined) {
    params.set("before", String(before))
  }
  const res = await launcherFetch(
    `/api/sessions/${encodeURIComponent(id)}?${params.toString()}`,
    { signal },
  )
  if (!res.ok) {
    throw new Error(`Failed to fetch session ${id}: ${res.status}`)
  }
  return res.json()
}

export async function getSessionUsage(
  id: string,
  signal?: AbortSignal,
): Promise<SessionUsageSummary | undefined> {
  const res = await launcherFetch(
    `/api/sessions/${encodeURIComponent(id)}/usage`,
    { signal },
  )
  if (res.status === 404) {
    return undefined
  }
  if (!res.ok) {
    throw new Error(`Failed to fetch session usage ${id}: ${res.status}`)
  }
  return res.json()
}

export async function deleteSession(id: string): Promise<void> {
  const res = await launcherFetch(`/api/sessions/${encodeURIComponent(id)}`, {
    method: "DELETE",
  })
  if (!res.ok) {
    throw new Error(`Failed to delete session ${id}: ${res.status}`)
  }
}

export async function searchSessions(
  query: string,
  limit: number = 20,
  offset: number = 0,
  signal?: AbortSignal,
): Promise<SessionSearchResponse> {
  const params = new URLSearchParams({
    q: query,
    limit: String(limit),
    offset: String(offset),
  })
  const res = await launcherFetch(`/api/sessions/search?${params.toString()}`, {
    signal,
  })
  if (!res.ok) {
    throw new Error(`Failed to search sessions: ${res.status}`)
  }
  return res.json()
}
