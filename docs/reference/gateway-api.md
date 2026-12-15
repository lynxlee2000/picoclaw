---
description: "PicoClaw Gateway HTTP API: the two built-in servers, health and readiness endpoints, the chat WebSocket protocol, and authentication."
---
# Gateway HTTP API

PicoClaw exposes two HTTP servers:

- The **Gateway** (default `127.0.0.1:18790`, configured via `gateway.host`/`gateway.port`): health endpoints, webhook handlers for HTTP-based channels, and the Pico WebSocket endpoint.
- The **Launcher** (default `127.0.0.1:18800`, see the [Web UI & Launcher Guide](../guides/webui.md)): the dashboard's REST API and the authenticated Pico proxy.

There are no generic REST chat endpoints — chat traffic uses the Pico protocol described below.

## Gateway Endpoints

| Method | Path | Purpose | Auth |
| --- | --- | --- | --- |
| `GET` | `/health` | Liveness check; JSON `{status:"ok", uptime, pid}` | None |
| `GET` | `/ready` | Readiness check; returns 503 until the Gateway reports ready | None |
| `POST` | `/reload` | Schedule an asynchronous config reload; returns `202 {"status":"reload scheduled",...}` (503 when reload is unavailable, 405 for other methods) | Bearer token |
| `GET` | `/reload/status` | Latest reload state: `{generation, in_progress, last_error, started_at, finished_at}` (405 for other methods) | Bearer token |
| `GET` | `/pico/ws` | Pico channel WebSocket (only when the `pico` channel is enabled) | Pico token |
| `POST` | `/v1/audio/transcriptions` | Transcribe dictation without starting an agent turn | Control plane bearer token with chat access |
| `GET` | `/v1/audio/status` | Effective speech provider, settings, availability and progress | Read or chat |
| `GET` | `/v1/audio/models` | Built-in local model catalog and installation state | Read |
| `POST` | `/v1/audio/models/{id}/download` | Start or resume a verified installation | Admin |
| `POST` | `/v1/audio/models/{id}/cancel` | Cancel a shared download or pending load | Admin |
| `POST` | `/v1/audio/models/{id}/load` | Load an installed model without downloading | Admin |
| `POST` | `/v1/audio/models/{id}/unload` | Release the model and session | Admin |
| `DELETE` | `/v1/audio/models/{id}` | Unload and remove the model and partial downloads | Admin |
| `POST` | `/v1/sessions/stop?pico_chat_id={id}` | Stop a routed chat before its storage key is available | Control plane bearer token with chat scope |
| `GET` | `/v1/sessions?pico_chat_id={id}` | Look up a Pico chat through the control plane using the same ID as the WebSocket | Control plane bearer token |
| `GET`/`HEAD` | `/v1/workspace/uploads/{id}/{name}` | Download a saved Pico attachment from the workspace | Control plane bearer token with read access |
| `GET`/`HEAD` | `/pico/media/{id}` | Attachment download (`content-disposition: inline` for images) | Pico token |
| `POST` | `/webhook/line` | LINE channel webhook; path configurable via `LINE.webhook_path` | LINE signature |

Notes:

- **`/reload` auth**: the Gateway generates a token at startup and stores it in the PID file (`.picoclaw.pid`). Send it as `Authorization: Bearer <token>`. An empty token disables the check. `/reload/status` uses the same token.
- **Reload status**: `generation` increases when a reload starts. Callers that triggered a reload can poll `/reload/status` until `generation` advances and `in_progress` is `false`; a non-empty `last_error` means the reload failed and the previous configuration is still active.
- **Channel handlers**: HTTP-based channels register their own routes on the same server (for example the LINE webhook above). A channel that is not enabled does not expose its routes.
- **Docker**: the `gateway` compose profile exposes only webhooks and health endpoints; use the `launcher` profile (or `PICOCLAW_GATEWAY_HOST=0.0.0.0`) for host access. See the [Docker & Quick Start Guide](../guides/docker.md).

The optional `pico_chat_id` filter resolves the routed session before pagination. The response is an array with the matching session summary or an empty array for a chat with no saved history. The lookup does not create a session. PicoBot uses `main` for its main chat and passes the returned storage key to `GET /v1/sessions/{id}` to read messages.

A device with chat access can request more detail for a saved Pico conversation. Pass `include_thoughts=1` for assistant `reasoning_content` and `include_tools=1` for assistant `tool_calls` and the corresponding `tool_call_id` on tool results. Each call carries its `id`, `name` and optional `arguments` string. Match results by ID within the turn, since parallel calls can return in a different order. These options preserve page indices and exclude provider metadata. Native cards use their own `card_id` projection.

### Paging and refreshing a conversation

Both `GET /v1/sessions/{id}` and the launcher's `GET /api/sessions/{id}` page through the retained journal. Omit `before` for the newest page. To read older records, copy the response's `next_before` into the next request's `before` parameter. Stop when the cursor is absent or zero.

The `limit` counts record groups. A tool call batch, its results and any deliveries between them stay on one page. A batch that creates several cards also stays together. The number of visible rows can therefore exceed the requested limit. Each row carries its source `index`. Gaps and shared indices are expected.

The launcher expands a record into display rows with distinct IDs for the thought, reply, tool batch and feedback. Its `start` and `total` count display rows for search and fork navigation. Pass `next_before` when paging, even when it differs from `start`. Revalidate the loaded window on reconnect so offline edits and deletions are reflected. Match live updates by ID, keeping their original position. Refresh from the latest page after a history rewrite or compaction.

When the response contains `history_epoch`, keep it with the page cursor. Appending messages preserves the epoch. A clear, compaction or other rewrite can change it. If a subsequent page has a different epoch, discard the obsolete cursor and reload from the newest page. The separate `card_epoch` and `card_sequence` describe interactive surface revisions.

`GET /v1/info` reports the configured Pico instance name in `chat_channel`. Session summaries keep that instance name in `channel` and identify its protocol in `transport`. Older Gateways can omit both new fields. Use `channel` as the protocol in that case.

For chat messages, `message.ack` confirms transport acceptance. Match `client_msg_id` to the outgoing message and reconcile it with the stored row by ID. During a refresh, preserve edits, deletions and new sends received after the request started. A continuation that begins a new turn uses the follow-up request's reply ID in both the stream and the journal.

Use a new `client_msg_id` for every input and reuse it only to retry that input. With JSONL history enabled, the Gateway checks the session before saving retransmitted attachments and claims the input ID before processing. The journal identifies retained requests. Session metadata also remembers the 256 most recent claims across restarts and history rewrites. Deleting the session removes those claims.

A retry can receive `deduplicated: true` even if the first attempt stopped before it produced an answer. Refresh history to retrieve any committed reply. A crash can leave the outcome of an external action uncertain, so check its outcome before submitting it under a fresh ID. History-free turns use only the channel's in-memory receipts.

When `split_on_marker` is set on a stored assistant record, split its body on `<|[SPLIT]|>`, trim each part and omit empty parts. The first segment keeps the record ID. Later segments append `:part:1`, `:part:2` and so on. Segments share the record index. Display attachments and account for usage once on the last segment. The launcher already returns individual rows.

The control event stream reports turn progress without the original prompt, form input or final answer in `agent.turn.start` and `agent.turn.end`. The `agent.steering.injected` payload lists the inputs actually consumed in `message_ids`. A queued async tool follow-up has its own event and does not mark a user message as consumed.

A successful `/clear` or `/new` broadcasts `session.cleared` to the open clients for that conversation. Its `payload.request_id` identifies the command. Discard the old window and any in-flight history pages when this event arrives. Keep local sends queued after the command. A transport acknowledgement alone does not confirm that storage was cleared.

The session stop endpoints return HTTP 204 after the current turn and its final writes finish. A failure while restoring the session is reported through the control API's error response.

## Dictation

Check `GET /v1/audio/status` before recording. The effective `provider` is `local` or `cloud`. The `settings.provider` preference can also be `auto`. With cloud recognition active, the response includes the alternative model under `local`. Use `can_manage` to show controls to administrators. Update the [voice settings](../guides/configuration.md#picobot-dictation) using the existing admin `PATCH /v1/config` endpoint. The mirror must be set on the Gateway host.

The model ID is `qwen3-asr-0.6b-q8`. Management requests accept no body or query parameters. PicoBot calls `download` when an administrator taps the microphone and the local model is missing. Both `download` and `load` return 202. Repeated requests share the current operation. Cancelling an active download affects all clients and removes the partial files after the writer closes. Verified artifacts remain available. Interrupted transfers can resume. A busy model returns 409 on unload or deletion.

Listen for `audio.model.updated` on `/v1/events` or poll status. The event payload is a local model snapshot. `progress` is a fraction between 0 and 1. `downloaded_bytes`, `total_bytes` and `bytes_per_second` cover the complete install. `size` is the size of the ASR weights alone. The states are `not_installed`, `downloading`, `verifying`, `installed`, `loading`, `ready`, `unloading`, `failed` and `unsupported`. An installed model can serve a chat request by loading on demand. `loaded` indicates a resident session. Check `error` on failure, including `checksum_mismatch`, `insufficient_space`, `download_failed` and `load_failed`.

Send a raw `audio/wav` body to `POST /v1/audio/transcriptions`. Use a standard 44-byte RIFF/WAVE header followed by mono 16-bit little-endian PCM at 16 kHz, up to five minutes (9,600,044 bytes including the header). Every attempt requires `X-PicoClaw-ASR-Provider` set to the effective provider (`local` or `cloud`) returned before recording. A missing or mismatched provider returns 409 with `asr_provider_changed`. Local dictation processes PCM in memory. Cloud providers receive a temporary file that the Gateway removes after the call. No transcript enters a chat session until the user sends it.

A successful response contains `text` and optionally `language` and `duration`. An unavailable model returns 503 with `asr_unavailable`, empty speech returns 422 with `no_speech`, an exhausted inference queue returns 429 with `model_busy` and a provider failure returns 502 with `transcription_failed`. Retry only on user request.

## Pico WebSocket Protocol

`/pico/ws` is the JSON protocol used by the Web UI chat, the `pico` channel clients, and channel proxies. When the `pico` channel is enabled:

- **Authentication**: `Authorization: Bearer <pico-token>`, or `Sec-WebSocket-Protocol: token.<token>` (echoed back on upgrade), or `?token=` only when `allow_token_query` is enabled.
- **Session**: pass `?session_id=<id>` on the URL to continue an existing session; otherwise the server generates one. The channel treats the conversation as `pico:<sessionID>`.
- **All-session observer**: pass `?all_sessions=1` to open a read-only observer connection that receives lightweight `session.activity` events for every session. Observer connections do not receive message content and reject `message.send`/`media.send` frames.
- **Limits**: the endpoint returns 503 when the channel is not running or the connection limit (`max_connections`, default 100) is exceeded.

Every frame is a JSON envelope:

```json
{
  "type": "message.send",
  "id": "optional-frame-id",
  "session_id": "optional-session-id",
  "timestamp": 0,
  "payload": {
    "content": "Explain this error",
    "stream": true
  }
}
```

`message.send`, `media.send` and `a2ui.action` accept a boolean `payload.stream`. Omit it to follow the model’s `streaming.enabled` setting. Set it to `true` to request streaming or `false` to receive a complete model answer for this turn. Other values result in `invalid_message`. PicoBot and the Web UI request streaming explicitly. The Pico bridge requests complete answers.

Streaming requires an enabled, streaming-capable channel and provider and a single model candidate. Clients should handle both a complete reply and a sequence of updates. Apply each `message.update` to the same `message_id` by replacing the content with the cumulative text. Clients that only consume `message.create` should request `"stream": false`. Typing indicators, approvals, and tool progress are separate events in either mode.

| Direction | `type` values |
| --- | --- |
| Client → server | `message.send`, `media.send`, `a2ui.action`, `ping` |
| Server → client | `a2ui.snapshot`, `a2ui.action.done`, `message.ack`, `message.create`, `message.update`, `message.delete`, `media.create`, `typing.start`, `typing.stop`, `session.cleared`, `session.compaction`, `context.usage`, `session.activity`, `error`, `pong` |

Payload keys of interest: `content`, `message_id`, `kind` (`thought`, `tool_calls`, `tool_result`, `tool_feedback`, `approval`, `approval_notice`, `model_failover`, `a2ui`), `tool_calls`, `tool_call_id`, `model_name`, `usage`, `final`, and the legacy `thought` boolean. `typing.start` events carry `started_at` (epoch milliseconds) so clients can render an accurate elapsed time. When a client connects while a turn is already running, the server replays the active `typing.start` state with `started_at`; all-session observers receive the equivalent `session.activity` snapshot. `session.compaction` carries `phase: "running"` while the agent is summarizing older context, `phase: "completed"` when a compaction changed the stored context, and `phase: "idle"` when a compaction attempt produced no summary; clients use it to render an in-conversation compaction indicator. `context.usage` is an ephemeral per-session snapshot, sent before each LLM call during a turn, whose `context_usage` payload has the same shape as the one attached to final messages (`used_tokens`, `total_tokens`, `history_tokens`, `compress_at_tokens`, `summarize_at_tokens`, `used_percent`); clients use it to refresh the composer context ring while the turn grows. It is delivered only to the session connection and does not emit `session.activity`. `session.activity` events carry the originating `session_id` and an `event` payload equal to the underlying event type (for example, `typing.start` or `message.create`). The activity payload includes `final: true` when the underlying message is the turn's final response; observers use that flag to set unread state only after a completed answer, while non-final message activity and `typing.start` indicate a running turn. Tool call and tool result card updates are delivered only to their session connection and do not emit `session.activity` events. While a foreground `exec` command is running, the server pushes repeated `tool_result` messages for the same `tool_call_id` (throttled to four per second and deduplicated); clients replace the call's output each time, and the final `tool_result` replaces it with the complete bounded result. Observers never receive message content.

An `approval` message can carry `payload.approval.tool_call_id` alongside its token. Match that ID to a call in the current chat to show that it is waiting for a decision. Use the approval token to submit the decision. A successful decision lets the original tool continue.

Tool output snapshots carry `kind: "tool_result"`, the original `tool_call_id` and `final: false`. When present, `tool_batch_id` is the `message_id` of the original tool batch. Use that pair of IDs for both partial and terminal updates, since a later model response can reuse a call ID. Terminal results can carry `state` set to `done`, `failed`, `denied` or `stopped`. A terminal tool result ends that call. The assistant can still make another call or send a reply.

### Interactive cards

A native client connects to `/pico/ws?session_id={id}&a2ui=1`. The Gateway offers `render_ui` to top-level turns from this connection when the tool profile allows it. Other clients on the same chat and nested turns keep their own capabilities. The agent can choose text, cards or both.

#### Restoring and updating a chat

The first frame on each subscribed connection is `a2ui.snapshot`. Its `payload.a2ui` carries `epoch`, `sequence` and `cards`. Each card has a `surface`, `createdAt`, `createdSeq` and optional `fallback`. The separate `payload.pending_actions` lists outstanding interaction request IDs. An empty chat may omit the epoch until the first card arrives.

1. Load `GET /v1/sessions/{id}` and join each history row's `card_id` to the live surface's `instanceId`. Keep the row's original position and stable `id`. Use `next_before` to fetch older pages. The page limit counts record groups as described above. In-place edits and private inputs leave gaps in `index`. Several cards created in one batch share the same record `index` and fork position. To include a row in a fork, pass its `index` plus one as `at_index`.
2. Within the same epoch, append only snapshot cards with `createdSeq` greater than the HTTP page's `card_sequence`. This covers the interval between reading history and subscribing. Earlier cards can belong to unloaded pages. A different `card_epoch` starts a new card timeline.
3. For each `message.create` with `payload.kind` set to `a2ui`, apply the entire ordered batch in `payload.a2ui` once. Use the Gateway timestamp, instance IDs and fallback in `payload.content`. Ignore duplicate sequence numbers within an `a2ui_epoch`. Reconnect on a gap in `a2ui_seq`.

The session summary’s `count` reports retained model messages. A fork’s `fork_index` stores the exclusive source record cursor, before any trailing tool results are included. The session JSONL stores model messages and committed deliveries in a single order. A delivery records the changed card revisions, explicit deletions and evictions. Restoring a chat never invokes a tool. Updates change the original row. Deletion removes its content. Capacity eviction keeps the last fallback text. A fork replays the selected prefix with a fresh epoch and new instance IDs. It keeps the trailing tool results that belong to the selected record. Selecting any card from one batch yields the same cut. The Web UI derives the branch title from the card at creation and omits later summaries on a partial fork. Clients without a subscription receive text through `message.create`, `message.update` and `message.delete` under the same row IDs. The all-sessions observer receives only activity.

The Gateway gives every changed card the batch sequence as its `revision`. Multiple operations on the same card produce a single published revision. If a turn is canceled after publishing a change, a rollback restores the earlier content and advances the cursor within that epoch. Clients replace their view from the new snapshot. A later update cannot reuse the canceled revision. If the chat has no surviving card history, its next creation starts a fresh epoch.

#### A2UI operations

Use [A2UI 1.0](https://a2ui.org/specification/v1.0/schemas/) with `"version":"1.0"` on each operation and event. The Gateway and PicoBot use this version exclusively. The Gateway reads cards from the session log and does not import old standalone snapshots.

- `createSurface` accepts a fresh `surfaceId`, a flat `components` array and a `dataModel` object. Specify a Basic or PicoClaw `catalogId`, or provide `@catalogId` on each component and `catalogId` on catalog function calls. The Gateway assigns `instanceId`. The native client supplies the theme.
- `updateComponents` merges definitions by component ID. Rendering begins when `root` is available. Pico's `"replace":true` replaces the whole component tree, including `root`, and retains the surface identity.
- `updateDataModel` replaces the JSON Pointer location at `path`, or the entire model at `/`. Supply `value` explicitly. Use `null` to delete the target.
- `deleteSurface` retires a card and its controls. A new creation using the same surface ID receives a new instance ID.

#### Interactions

Send `a2ui.action` on the subscribed session with a unique `payload.client_msg_id`. Include the version and `action` inside `payload.a2ui`. Copy `instanceId`, `surfaceId` and `revision` from the displayed surface. Supply `sourceComponentId`, event `name`, timestamp, resolved `context` and an optional resolved `userMessage`. Reuse the original request ID on retries.

The Gateway checks the current control and any catalog-defined selection values. Mismatches return `stale_action`. If another turn is running, the interaction waits for its own turn and the Gateway checks its revision again. Subsequent chat inputs wait behind the interaction. Read-only commands, stop and approval replies can still run while it waits. Form values are user input. The usual tools, approval rules and sender budget still apply.

- `message.ack` confirms receipt. Keep the action pending until its own `a2ui.action.done` or `error` with the matching `payload.request_id`, or until its card revision changes.
- `typing.stop` can belong to a previous turn. On reconnect, reconcile acknowledged requests against `pending_actions`. Retry any unacknowledged requests with their original IDs.
- A form button sends `submit_layout` by default or its chosen `event`, with `context.button` and `context.fields`. A URL button opens locally. Product choices send `selectedId` and `selectedName`. Table events include `row` and the original zero-based `rowIndex`, even after sorting.

#### Authoring and limits

Each `render_ui` call uses one of two inputs.

- A [layout](../../app/examples/a2ui/README.md#compose-a-custom-card) is an inline tree. It can contain native components such as `Weather`, `ProductComparison`, `TravelPlan` and `DataDashboard`. New layouts receive an automatic surface ID. On an interaction the default target is the source card. Use `surface_id` to replace another existing card in the same chat or `new_card: true` to create one. A replacement gets fresh controls and bindings under `/_layout`.
- `messages` provides ordered operations for templates, incremental changes, multi-card updates and deletion. Each operation names its target. The authenticated conversation determines the destination for both inputs.

A chat holds up to 64 active cards in an 8 MiB snapshot. After validating a batch both peers evict the oldest untouched cards until the snapshot fits. Each card supports 512 components, 32 nesting levels, 2,048 expanded nodes and 1 MiB of model data. Arrays hold up to 4,096 entries. A batch can contain up to 128 operations within 2 MiB.

A batch that cannot fit on its own fails atomically. Limit errors identify the resource and its cap. The model can reduce the input and retry or answer in text. For a new card, `fallback_on_limit: true` opts into delivering `fallback_text` once if the limit still applies. Failed updates leave the previous card intact.

### Saved attachments

Pico user messages in `GET /v1/sessions/{id}` include an `attachments` array, empty for plain text. Each item exposes `type`, `filename` and a Gateway-relative `url`. Preserve `content` verbatim when the field is present. Older records can contain a trailing `<uploaded_files>` block. The Gateway recognizes legacy entries with a valid upload ID and matching filename.

## Launcher API

The launcher serves the dashboard SPA and a REST API for everything the UI does. All routes require the dashboard session cookie except the public login/setup pages and `/api/auth/*`.

When PicoBot hosts the local Gateway, `GET /api/gateway/status` reports `gateway_embedded: true` and `gateway_start_allowed: false`. The launcher checks the process ID against `/health` and connects over loopback. PicoBot owns the process, so the launcher disables start, stop and restart. Quit PicoBot to stop this Gateway.

| Group | Representative endpoints | Purpose |
| --- | --- | --- |
| Auth | `POST /api/auth/setup`, `POST /api/auth/login`, `POST /api/auth/logout`, `GET /api/auth/status` | Dashboard password lifecycle (public) |
| Pico proxy | `GET /api/pico/info`, `POST /api/pico/token`, `POST /api/pico/setup`, `GET /pico/ws`, `GET /pico/media/{id}` | Chat proxy to the Gateway; frontend never talks to the Gateway directly |
| Config | `GET`/`PUT`/`PATCH /api/config`, `/api/config/reset`, `/api/config/test-command-patterns` | Read and edit `config.json` |
| Gateway lifecycle | `/api/gateway/status`, `/logs`, `/logs/clear`, `/start`, `/stop`, `/restart` | Manage the `picoclaw gateway` subprocess and its log buffer |
| Models | `/api/models*` (CRUD, `/default-chain`, `/catalog`, `/{index}/test`, `/test-inline`) | Model list management |
| Channels | `/api/channels/catalog`, `/api/channels/{name}/config` | Channel configuration catalog |
| Sessions | `/api/sessions`, `/api/sessions/{id}`, `/api/sessions/{id}/fork`, `GET /api/sessions/search` | Chat history; `/search` returns ranked message snippets matching a text query |
| Files | `GET /api/files/preview` | Return a text preview of a workspace file; `?path=` required; truncated at 384 KB |
| Skills | `/api/skills*` | Browse, import, and remove skills |
| Commands | `GET /api/commands` | Slash command metadata (built-in and custom) for the chat composer slash palette |
| Tools | `/api/tools`, `/api/tools/{name}/state`, `/api/tools/web-search-config` | Tool availability and settings |
| Subagents | `/api/agents/subagents`, `/api/agents/subagents/active` | Agent roster, delegation permissions, sub-turn limits, and live subagent tasks |
| MCP | `GET /api/agents/mcp` | MCP server connection status, tools, and config; reconciled against the live gateway snapshot |
| OAuth | `/api/oauth/providers`, `/login`, `/flows/{id}`, `/flows/{id}/poll`, `/logout`, `/oauth/callback` | Provider OAuth flows |
| QR flows | `/api/weixin/flows*`, `/api/wecom/flows*` | WeChat/WeCom QR binding |
| System | `/api/system/launcher-config`, `/api/system/autostart`, `/api/system/version`, `POST /api/update` | Launcher settings and self-update |

Unauthenticated dashboard requests redirect to `/launcher-login`. The `/api/*` routes return `401` JSON and the `/pico/ws` proxy returns `401` plain text. The proxy supplies the configured Pico token for a standalone Gateway or the local runtime credential for an embedded Gateway. The browser receives neither credential.

## Availability Summary

| Surface | Endpoints | Condition |
| --- | --- | --- |
| Gateway health | `/health`, `/ready` | Always |
| Gateway reload | `/reload`, `/reload/status` | Always (requires the PID-file token when set) |
| Pico | `/pico/ws`, `/pico/media/{id}` | `pico` channel enabled with a non-empty token (the launcher auto-enables it) |
| Channel webhooks | `/webhook/*` | The respective channel enabled |
| Launcher API | `/api/*`, `/pico/*` proxy | Launcher running; dashboard cookie required (503 when the Gateway is down for the Pico proxy) |
