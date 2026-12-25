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

Both chat history APIs return [AG-UI messages](https://docs.ag-ui.com/concepts/messages) in journal order. A device with chat access can request `include_thoughts=1` for separate `role: "reasoning"` messages and `include_tools=1` for assistant `toolCalls` and their `role: "tool"` results. Match `toolCallId` to the call's `id`. The assistant can have both text and calls. Each call's `function` contains the name and the complete arguments string. Card and canvas renderers retain the call ID, name and status, with an empty arguments object and no internal result text. The card uses its own negotiated surface. Treat all IDs as opaque.

Pass `include_usage=1` to request `metadata.metrics` under the same chat permission. The report describes the same counters as the live run and must only be counted once. `metadata.modelName` identifies the model when available.

With any of these options, `metadata.turnId` groups all records from one execution. It is the journal ID of the input that owns the reply. When several inputs start a continuation together, the last user input owns the reply and its token budget. Display the inputs in their original order under one clock. Only a user record with `metadata.steered` set to true joined a running execution.

The terminal record carries `metadata.turnStatus` (`completed`, `stopped` or `failed`) and `metadata.elapsedMs` when available. Read these fields even if the body is empty. A tool can deliver a file or card separately. Its private acknowledgement contributes the terminal metadata without creating an extra chat bubble.

For either stop endpoint, clients can pass the active `turn_id` as a query parameter. The Gateway checks it before cancelling the execution or clearing its queue. Once final reply submission begins, a stop cannot retract that reply. A stop targeting a committing, ended or replaced turn returns HTTP 409 with error code `turn_changed`. Omitting the parameter keeps the session-wide stop behavior.

### Paging and refreshing a conversation

Both `GET /v1/sessions/{id}` and the launcher's `GET /api/sessions/{id}` page through the retained journal. Omit `before` for the newest page. To read older records, copy the response's `next_before` into the next request's `before` parameter. Stop when the cursor is absent or zero.

The `limit` counts record groups. A tool call batch, its results and any deliveries between them stay on one page. A batch that creates several cards also stays together. The number of visible rows can therefore exceed the requested limit. Each message carries its source `metadata.index`. Gaps and shared indices are expected.

The launcher renders separate rows for the thought, reply, tool group and feedback. The optional `turns` array lists terminal records in that window, including outcomes without a display row. Each has `turn_id`, `turn_status` and, when available, `elapsed_ms` and `cancelled_input_ids`. The `start` and `total` fields count display rows for search and fork navigation. Pass `next_before` when paging, even when it differs from `start`.

Revalidate the loaded window on reconnect. Match live updates by ID, keeping their original position. During an active execution, the journal may still be missing streamed text, reasoning or partial tool output. Retain that work until the corresponding result or a terminal record arrives. Refresh from the latest page after a history rewrite or compaction.

When the response contains `history_epoch`, keep it with the page cursor. Appending messages preserves the epoch. A clear, compaction or other rewrite can change it. If a subsequent page has a different epoch, discard the obsolete cursor and reload from the newest page. Each interactive surface has an independent opaque revision in `metadata.a2ui.revision`.

`GET /v1/info` reports the configured Pico instance name in `chat_channel`. Session summaries keep that instance name in `channel` and identify its protocol in `transport`.

For chat messages, `input.ack` confirms transport acceptance. The running Gateway reserves an identified input in its session before acknowledging it. This reservation covers the time the message spends in the transport inbox. It is in memory and does not imply that the model received the input. Match `payload.client_msg_id` to the outgoing request. Use `payload.user_record_id` for the journal, turn and cancellation events. The IDs can differ for custom client IDs. Preserve the mapping on a deduplicated acknowledgement.

An acknowledgement with `control` set to `stop` or `approval_reply` identifies an immediate control. These inputs have no journal row or turn of their own. Retire their local pending state without stopping another turn's clock. A lone `approve` or `deny` with no outstanding approval is ordinary chat. A final reply also settles its matching input if it arrives before the acknowledgement.

During a refresh, preserve edits, deletions and new sends received after the request started. A continuation that begins a new turn uses the follow-up request's reply ID in both the stream and the journal.

Give each new user message a unique `id`. Retry the same message with its original ID and run ID. With JSONL history enabled, the Gateway checks the session before saving retransmitted attachments and claims the input ID before processing. The journal identifies retained requests. Session metadata also remembers the 256 most recent claims across restarts and history rewrites. Deleting the session removes those claims.

A retry can receive `deduplicated: true` even if the first attempt stopped before it produced an answer. Refresh history to retrieve any committed reply. A crash can leave the outcome of an external action uncertain, so check its outcome before submitting it under a fresh ID. History-free turns use only the channel's in-memory receipts.

An `input.rejected` with the matching `request_id` and `delivery_failed` before acceptance rejects that input. Retain the text and attachments for an explicit retry. A disconnect or `receipt_unavailable` leaves delivery unconfirmed. Check history and withdrawal receipts before retrying with the original ID. Never infer rejection from a model error.

When message splitting is enabled, both APIs return the same segments as the live stream. Segments share the source index. Only the last segment carries the usage, attachments and tool calls.

The control event stream reports turn progress without the original prompt, form input or final answer in `agent.turn.start` and `agent.turn.end`. The `agent.steering.injected` payload lists the consumed transport IDs in `message_ids`. Use the payload's `turn_id` to match the running execution. The transport ID in the event scope may differ. The first `initial_count` IDs (zero by default) started the continuation together. For subsequent inputs use the Gateway timestamp of the event and the end of the segment to compute elapsed time. A queued async tool follow-up has its own event and does not mark a user message as consumed.

A successful `/clear` or `/new` broadcasts `session.cleared` to the open clients for that conversation. Its `payload.request_id` identifies the command. Discard the old window and any in-flight history pages when this event arrives. Keep local sends queued after the command. A transport acknowledgement alone does not confirm that storage was cleared.

The session stop endpoints return HTTP 204 after the current turn stops and its final writes finish. With history enabled, a user stop or `/stop` keeps the prompt, injected steering, recorded tool results and partial answer for the next turn. Each call gets a result. Completed calls retain their actual results, interrupted calls use `stopped`, and undispatched calls use `skipped`. The assistant record carries `metadata.turnStatus` set to `stopped` in activity history and can have an empty body when no reply was streamed. The model receives an interruption notice that is omitted from the displayed text.

When the scheduler withdraws unconsumed inputs, `input.cancelled` lists their IDs in `cancelled_input_ids`. This notification is independent of a successful journal write or a running turn. A `RUN_FINISHED` event can carry the same list even if saving the interrupted turn failed. When the write succeeds, the terminal record also preserves the IDs. Apply each cancellation once by input ID. A late acknowledgement cannot undo a cancellation. Keep the original text and attachments locally for an explicit resend with a fresh ID.

On reconnect the Gateway replays withdrawals for the subscribed conversation while its in-memory receipts are retained. The retry window is five minutes, with up to 256 receipts per session. The cache is cleared when the channel stops. An all-session observer receives no input IDs. Reconcile longer disconnections with any cancellation IDs in the saved history.

A repeat stop while the previous worker is cleaning up joins the same cancellation. New inputs wait for the previous worker to finish. Clients should hold new sends locally until the HTTP stop resolves, since a WebSocket message can reach the server before the HTTP request. A socket receipt can arrive after HTTP 204 and still supply the final duration.

An HTTP stop withdraws earlier reservations, including inputs the scheduler has yet to receive. A `/stop` command follows inbox order and leaves later inputs queued. During exclusive session operations such as deletion, stop returns a busy error. A client that loses its Gateway connection before confirming a stop should retain held messages for explicit retry on the new connection.

Tentative interactive card changes revert to the earlier revision. The model receives a note about reverted cards. External side effects can survive cancellation. During stop, the Gateway can retry writing an outstanding tool result without invoking the tool again. If the journal still rejects the write, the stop request fails. Check the actual effects before repeating an action. Administrative hard aborts retain their rollback semantics.

## Account and model management

Check `GET /v1/info` for `model_registry.v1` and `audio.selection.v1`. A Gateway with `needs_model=true` can still accept pairing and settings requests. Match the client and Gateway version. Retired model-index endpoints and legacy model configuration have no import path.

Read the ETag from a settings response. Send it unchanged in `If-Match` on every configuration mutation, or pass `expected_version`. The revision includes protected key replacements. Missing preconditions return 428, stale revisions return 412 with the current ETag and version, invalid fields return 400, and referenced resources return 409 with `references` containing `model_id`, `purpose` and `path`. After 412 read current state and ask the user to reapply their change. Never replay a write blindly.

Admin rights are required for edits, probes, refreshes, impact, authorization and operation results. Normal management reads require read access. Paths below are relative to `/v1`.

| Method and resource | Behavior |
| --- | --- |
| `GET /config`, `PATCH /config`, `PUT /config` | Read or edit settings. Use resource endpoints for the registry, credentials, capability discovery and skill enablement. |
| `GET /config/operations/{operation_id}` | Follow a 202 reply. Compare `target_revision`, `persisted_revision` and `applied_revision`. Wait for `applied`, `rolled_back` or `failed`. Offline launcher writes report `pending_start`. |
| `GET /providers`, `GET /providers/{pid}`, `GET /model-protocols` | Read public account details, credential presence, protocols and secure storage availability. |
| `POST /providers/{pid}/keys/{slot}/reveal` | Authenticated admin only. Requires the current If-Match header. Returns one plaintext key at the zero-based slot with Cache-Control no-store. Never log this response. |
| `POST /providers`, `PATCH /providers/{pid}` | Fields include `name`, `protocol`, `api_base`, `auth_type`. For key edits use `key_action` = `keep`, `replace` with `api_keys`, `update` (one entry per existing slot, blanks retain the original unless included in zero-based `remove_slots`, extra entries append), or `clear`. Admin account reads include masked `key_previews`. Creation returns `X-PicoClaw-Resource-ID`. |
| `POST /providers/{pid}/test`, `POST /providers/{pid}/refresh`, `GET /models/catalog?provider_id=…` | Probe, merge an upstream catalog, or read its account-scoped entries. No credentials are accepted in the catalog URL. |
| `POST /providers/{pid}/models`, `PATCH /models/by-id/{mid}` | Create a disabled model with `upstream_id` and optional `name`, or change its name, enabled state, parameters or fallback IDs. |
| `GET /models`, `GET /models/eligible?purpose=vision` | The management list includes disabled and unavailable entries. Eligible lists contain only enabled, usable models for the requested purpose. |
| `POST /models/by-id/{mid}/discover` | Refresh capability evidence for an existing model. Model views include `metadata`, `metadata_by_source`, `capabilities` and `capability_sources`. Limits distinguish total context, input and output. Omitted feature flags are unknown. A missing match returns 409 and an unavailable source with no fallback returns 502. |
| `POST /models/by-id/{mid}/test` | A chat probe sends a short real request. |
| `PATCH /models/params` | Set global sampling parameters. Send null to remove an override. |
| `GET /models/default-chain`, `PUT /models/default-chain`, `POST /models/default` | PUT takes `default_model` and `fallback_chain` together. Send `{"default_model":"","fallback_chain":[]}` to clear. POST selects a nonempty `model_id`. |
| `POST /models/by-id/{mid}/release` | Submit one exact `{model_id,purpose,path}` from the impact preview with `If-Match`. Releasing the chat or vision primary clears its respective chain. Releasing a tool or light route disables it. Speech returns to automatic selection. Change active session bindings in the session itself. Deletion still needs a fresh preview. |
| `GET /providers/{pid}/impact` or `GET /models/by-id/{mid}/impact` | Check dependencies before deletion. If clear, confirm by calling DELETE on the same resource with `?preview_id=…` and the ETag. The server checks again at commit. |
| `GET /oauth/providers`, `POST /oauth/login`, `GET /oauth/flows/{id}`, `POST /oauth/flows/{id}/poll`, `POST /oauth/logout` | Login and logout specify `provider_id`. Flows are bound to that account and initiating device. |
| `GET /mcp/status`, `PATCH /config` | Inspect the runtime dashboard and manage `tools.mcp`. A saved configuration can still have a connection error. |
| `GET /skills`, `GET /skills/{name}`, `PATCH /skills/{name}/enabled`, `DELETE /skills/{name}` | Use the returned `id`, `source` and `revision` as query parameters to identify a specific installation. PATCH uses `{"enabled":false}`. Disabled entries remain visible in management. |
| `GET /skills/search`, `POST /skills/install`, `POST /skills/import` | Use `q` for registry search, `registry` and `slug` for installation, and multipart `name` and `file` for Markdown or ZIP import. |

The model response includes `eligible`, `problems`, `effective_params` and `parameter_rules`. Each supported field has a source (`model`, `global` or `default`) and either numeric bounds or a list of choices. Omit a field to keep its value. Use `null` to clear an override. Temperature zero and streaming `false` are explicit values.

When a configuration change is applied the Gateway publishes `control.config.updated`. Re-read the affected resource after a change or reconnect. New model entries have no default selection. [First-run guide](../guides/model-registry.md)

## Dictation

Check `GET /v1/audio/status` before recording. The effective `provider` is `local` or `cloud`. The `settings.provider` preference can also be `auto`. The `settings.model_name` field contains the configured cloud model ID, while the active selection can differ in automatic mode. With cloud recognition active, the response includes the alternative model under `local`. Use `can_manage` to show controls to administrators. Update the [voice settings](../guides/configuration.md#picobot-dictation) using the existing admin `PATCH /v1/config` endpoint. The mirror must be set on the Gateway host.

The model ID is `qwen3-asr-0.6b-q8`. Management requests accept no body or query parameters. PicoBot shows the model and total size first. Only an administrator explicitly confirming the download starts installation. Both `download` and `load` return 202. Repeated requests share the current operation. Cancelling an active download affects all clients and removes the partial files after the writer closes. Verified artifacts remain available. Interrupted transfers can resume. A busy model returns 409 on unload or deletion.

Listen for `audio.model.updated` on `/v1/events` or poll status. The event payload is a local model snapshot. `progress` is a fraction between 0 and 1. `downloaded_bytes`, `total_bytes` and `bytes_per_second` cover the complete install. `size` is the size of the ASR weights alone. The states are `not_installed`, `downloading`, `verifying`, `installed`, `loading`, `ready`, `unloading`, `failed` and `unsupported`. An installed model can serve a chat request by loading on demand. `loaded` indicates a resident session. Check `error` on failure, including `checksum_mismatch`, `insufficient_space`, `download_failed` and `load_failed`.

Send a raw `audio/wav` body to `POST /v1/audio/transcriptions`. Use a standard 44-byte RIFF/WAVE header followed by mono 16-bit little-endian PCM at 16 kHz, up to five minutes (9,600,044 bytes including the header). Every attempt requires `X-PicoClaw-ASR-Provider` set to the effective provider (`local` or `cloud`) returned before recording. Also send `X-PicoClaw-ASR-Selection` with the `selection_revision` returned before capture. Missing or mismatched values, including a cloud account change, return 409 with `asr_provider_changed`. Discard the stale audio and record again. Local dictation processes PCM in memory. Cloud providers receive a temporary file that the Gateway removes after the call. No transcript enters a chat session until the user sends it.

A successful response contains `text` and optionally `language` and `duration`. An unavailable model returns 503 with `asr_unavailable`, empty speech returns 422 with `no_speech`, an exhausted inference queue returns 429 with `model_busy` and a provider failure returns 502 with `transcription_failed`. Retry only on user request.

## Pico WebSocket Protocol

`/pico/ws` is the JSON protocol used by the Web UI chat, the `pico` channel clients, and channel proxies. When the `pico` channel is enabled:

- **Authentication**: `Authorization: Bearer <pico-token>`, or `Sec-WebSocket-Protocol: token.<token>` (echoed back on upgrade), or `?token=` only when `allow_token_query` is enabled.
- **Session**: pass `?session_id=<id>` on the URL to continue an existing session; otherwise the server generates one. The channel treats the conversation as `pico:<sessionID>`.
- **All-session observer** — pass `?all_sessions=1` and declare `ephemeral_ui: ["session_activity"]`. Observers receive active-session snapshots and live `session.activity` events without content. Attempts to send inputs receive `input.rejected` with code `read_only`.
- **Limits** — the endpoint returns 503 when the channel is stopped or full. Send the first frame within ten seconds. The hello limit is 64 KiB and the input limit is 24 MiB.

Send `client.hello` first. The Gateway returns `server.hello` with `protocol_version`, `agent_capabilities` and `negotiated_capabilities`. The triggering client determines tool availability for a turn. The Gateway projects each outgoing event independently for each connection.

```json
{"type":"client.hello","payload":{"protocol_version":"3.0","capabilities":{"streaming":true,"reasoning":true,"approvals":"interactive","tool_activity":{"calls":true,"results":true,"feedback":true,"live_output":true},"ephemeral_ui":["context_usage","compaction","model_failover"],"attachments":true}}}
```

The Pico transport version is `3.0`. Upgrade the Gateway and clients together. The AG-UI version is `1.0`. The socket multiplexes two kinds of server messages.

- Uppercase types are flat [AG-UI events](https://docs.ag-ui.com/concepts/events). Forward these directly to the SDK for the subscribed thread, in arrival order.
- Lowercase types are Pico transport controls. Keep them out of the run stream. They cover negotiation, acknowledgement, cancellation receipts, card submissions, session notifications and ping/pong. A `session.update` carries an `event` outside a run, such as initial card state or a separate command reply. Apply it to the session without starting or stopping a run.

After hello, send a [RunAgentInput](https://docs.ag-ui.com/concepts/agents) directly as a JSON object. The following example uses thread `main`.

```json
{"threadId":"main","runId":"request-1","protocolVersion":"1.0","messages":[{"id":"msg-1","role":"user","content":"Hello"}],"tools":[],"context":[],"forwardedProps":{"stream":true}}
```

The server owns the conversation history and takes the last user message as new input. It accepts a string or an array of text, image, audio and document parts. Inline files use a `data` source with a MIME type and base64 value. Supply the filename in the part's metadata. The Gateway does not fetch arbitrary remote sources. Client-supplied tools, context entries and interrupt resumes are unsupported. Use Pico's approval and card controls. Set `forwardedProps.stream` to false to request complete messages.

```json
{"threadId":"main","runId":"request-2","messages":[{"id":"msg-2","role":"user","content":[{"type":"text","text":"Read this file"},{"type":"document","source":{"type":"data","mimeType":"text/plain","value":"SGVsbG8="},"metadata":{"filename":"note.txt"}}]}]}
```

A successful run can produce the following events. Routing metadata is abbreviated.

```jsonl
{"type":"RUN_STARTED","threadId":"main","runId":"request-1","protocolVersion":"1.0","metadata":{"turnId":"msg-1"}}
{"type":"STEP_STARTED","stepName":"model"}
{"type":"TEXT_MESSAGE_START","messageId":"a","role":"assistant"}
{"type":"TEXT_MESSAGE_CONTENT","messageId":"a","delta":"I'll check the guide."}
{"type":"TEXT_MESSAGE_END","messageId":"a"}
{"type":"TOOL_CALL_START","parentMessageId":"a","toolCallId":"c","toolCallName":"read_file"}
{"type":"TOOL_CALL_ARGS","toolCallId":"c","delta":"{\"path\":\"guide.txt\"}"}
{"type":"TOOL_CALL_END","toolCallId":"c"}
{"type":"STEP_FINISHED","stepName":"model"}
{"type":"STEP_STARTED","stepName":"tools"}
{"type":"TOOL_CALL_RESULT","messageId":"r","toolCallId":"c","content":"Hello"}
{"type":"STEP_FINISHED","stepName":"tools"}
{"type":"STEP_STARTED","stepName":"model"}
{"type":"TEXT_MESSAGE_START","messageId":"b","role":"assistant"}
{"type":"TEXT_MESSAGE_CONTENT","messageId":"b","delta":"The guide says hello."}
{"type":"STEP_FINISHED","stepName":"model"}
{"type":"TEXT_MESSAGE_END","messageId":"b"}
{"type":"RUN_FINISHED","threadId":"main","runId":"request-1","outcome":{"type":"success"}}
```

- `input.ack` relates the submitted message ID to the durable `user_record_id`. The external `runId` is distinct from `metadata.turnId`, which identifies the owning journal input. Use the latter for exact-turn cancellation. An input injected into an active run is reported by the steering event.
- `RUN_STARTED` opens a run. `metadata.startedAt` gives its start time. `STEP_STARTED` and `STEP_FINISHED` delimit model invocations (`stepName: "model"`) and tool execution (`stepName: "tools"`). A tool step may end the run without another model invocation. A run closes with `RUN_FINISHED` for success or cancellation, or `RUN_ERROR` for failure. Standard token counts appear in the terminal `usage` array. Pico carries timing, extended metrics and withdrawn IDs in `metadata.elapsedMs`, `metadata.metrics` and `metadata.cancelledInputIds`.
- Append `delta` verbatim for both text and reasoning. Ending a message does not end the run. Reasoning has separate `REASONING_MESSAGE_*` events and lifecycle boundaries. Non-streaming peers receive one whole delta between start and end.
- A tool belongs to the assistant identified by `parentMessageId`. Join arguments and results by `toolCallId` even when provider IDs repeat. Append argument deltas only until `TOOL_CALL_END`. A call loaded from history already has its complete arguments, even when its result is still pending. Interim text stays in the transcript. Group narration through the last tool call with the work log. Preserve later answer segments, files and cards. If a step ends in a tool call, its narration remains in the work log even when no later answer exists.
- `ACTIVITY_SNAPSHOT` supplies a complete activity document. `ACTIVITY_DELTA.patch` is an RFC 6902 array targeting that document. Pico updates approval and feedback fields with top-level `add` operations. A `tool_output` snapshot carries the current bounded output. Match interactive approvals by token. On text-only connections, `metadata.tag` identifies projected approvals, media and surface captions. The bridge forwards approval prompts immediately and retains independent deliveries across steps. Starting the tools step retires the previous model draft even when no later model call follows.
- `CUSTOM` carries an application-specific `name` and `value`. Pico uses `picoclaw.media`, `picoclaw.context_usage`, `picoclaw.session_compaction`, `picoclaw.model_failover`, `picoclaw.steering_injected`, `picoclaw.message.replace` and `picoclaw.message.retract`. Apply explicit edits by message ID. Generic consumers must add handlers for these features.
- Reconnect with the same thread ID. Start a fresh event subscription. A resumed run has `metadata.resumed` set to true, followed by the open step and the accumulated message streams from their beginning. Discard provisional buffers for those IDs before applying the replay. Reconcile committed messages with the history API.

See the [Go protocol types](../../pkg/controlapi/protocol/agui_events.go) and [shared scenarios](../../testdata/protocol-fixtures/scenarios.json). Run `pnpm test:ag-ui` in `web/frontend` to exercise a local Gateway with the official JavaScript SDK.

### Interactive surfaces

Set `capabilities.a2uiRendererCapabilities` in `client.hello` to the renderer capabilities object.
The server intersects catalog IDs with its allowlist. On reconnect, `server.hello`
includes `activeSurfaceIds` for the current subscription. Keep matching rows in place.
An empty array clears the views. A missing list is not a deletion signal. Catalog IDs are identifiers, never network fetch targets.

```json
{"1.0":{"supportedCatalogIds":["https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","https://picoclaw.io/a2ui/v2/catalog.json","https://a2ui.org/specification/v1_0/catalogs/mcp/catalog.json","https://picoclaw.io/a2ui/v1/catalog.json"]}}
```

An `ACTIVITY_SNAPSHOT` with `activityType: "a2ui-surface"` replaces one document.
The stable message ID is `surface:<surfaceId>`. Feed `content.a2ui_operations` to the
A2UI 1.0 processor. A checkpoint contains a standard createSurface with inline components and data.
A deleteSurface removes the corresponding view. The opaque `content.revision` belongs to the
Gateway. Return it unchanged alongside the standard client event, using a fresh timestamp.
Optional `pendingActions` refers to blocking requests on this surface and revision only.
Optional `versions` contains up to four read-only checkpoints in newest-first order.
The current surface remains the only valid target for actions.

```json
{"client_msg_id":"req-1","kind":"a2ui","revision":"revision-from-activity","event":{"version":"1.0","action":{"surfaceId":"quote","sourceComponentId":"send","timestamp":"2026-12-22T06:00:00Z","name":"save","context":{"qty":3}}}}
```

Submit this payload with `interaction.submit`. Reuse the same request ID only for retries.
The Gateway verifies the originating session, component, action and current revision.
The app tool response is correlated by requestId in the `picoclaw.mcp_rpc` custom event.
The host waits 360 seconds. The Gateway limits the application request to 350 seconds
including the approval step. A longer approval policy does not extend this limit.
Third-party apps must configure their own SDK timeout to accommodate approval.
App resources come only from authorized MCP tools. A generated Html component has no tool access.

Use `read_a2ui_catalog` for supported component definitions. For the PicoClaw
catalog, request a subset with `components` to include examples and their local
schema dependencies. Omit the filter for the full catalog.

```json
{"catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","components":["Code","Graphic"]}
```

Use `render_a2ui` with
`messages` and a readable `text` summary. The Gateway accepts up to 128 messages and
1 MiB per batch, 512 components per surface, 32 active surfaces and 64 KiB per action.
See [the gallery](../../app/examples/a2ui/README.md) and [schema sources](../../pkg/a2ui/schema/README.md).

### Saved attachments

Pico user messages in `GET /v1/sessions/{id}` include a `metadata.attachments` array, empty for plain text. Each item exposes `type`, `filename` and a Gateway-relative `url`. Preserve `content` verbatim when the field is present. Older records can contain a trailing `<uploaded_files>` block. The Gateway recognizes legacy entries with a valid upload ID and matching filename.

## Launcher API

The launcher serves the dashboard SPA and a REST API for everything the UI does. All routes require the dashboard session cookie except the public login/setup pages and `/api/auth/*`.

When PicoBot hosts the local Gateway, `GET /api/gateway/status` reports `gateway_embedded: true` and `gateway_start_allowed: false`. The launcher checks the process ID against `/health` and connects over loopback. PicoBot owns the process, so the launcher disables start, stop and restart. Quit PicoBot to stop this Gateway.

| Group | Representative endpoints | Purpose |
| --- | --- | --- |
| Auth | `POST /api/auth/setup`, `POST /api/auth/login`, `POST /api/auth/logout`, `GET /api/auth/status` | Dashboard password lifecycle (public) |
| Pico proxy | `GET /api/pico/info`, `POST /api/pico/token`, `POST /api/pico/setup`, `GET /pico/ws`, `GET /pico/media/{id}` | Chat proxy to the Gateway; frontend never talks to the Gateway directly |
| Config | `GET`/`PUT`/`PATCH /api/config`, `/api/config/reset`, `/api/config/operations/{id}`, `/api/config/test-command-patterns`, `GET`/`PATCH /api/settings/config` | Read and edit `config.json`, track async config operations, and manage settings |
| Gateway lifecycle | `/api/gateway/status`, `/logs`, `/logs/clear`, `/start`, `/stop`, `/restart` | Manage the `picoclaw gateway` subprocess and its log buffer |
| Providers | `/api/providers*` (CRUD, `/{pid}/test`, `/{pid}/refresh`, `/{pid}/impact`, `/{pid}/models`), `GET /api/model-protocols` | Provider account, credential, and protocol catalog management |
| Models | `/api/models*` (`/eligible`, `/catalog`, `/default`, `/default-chain`, `/params`, `/by-id/{mid}*` for patch/delete/`/test`/`/release`/`/impact`/`/discover`) | Account-scoped model registry and default chain management |
| Channels | `/api/channels/catalog`, `/api/channels/{name}/config` | Channel configuration catalog |
| Sessions | `/api/sessions`, `/api/sessions/{id}`, `/api/sessions/{id}/fork`, `GET /api/sessions/search` | Chat history; `/search` returns ranked message snippets matching a text query |
| Files | `GET /api/files/preview` | Return a text preview of a workspace file; `?path=` required; truncated at 384 KB |
| Skills | `/api/skills*` | Browse, import, and remove skills |
| Commands | `GET /api/commands` | Slash command metadata (built-in and custom) for the chat composer slash palette |
| Tools | `/api/tools`, `/api/tools/{name}/state`, `/api/tools/web-search-config` | Tool availability and settings |
| Subagents | `/api/agents/subagents`, `/api/agents/subagents/active` | Agent roster, delegation permissions, sub-turn limits, and live subagent tasks |
| MCP | `GET /api/agents/mcp`, `POST /api/agents/mcp/reconnect` | MCP server connection status, tools, reconnect, and config; reconciled against the live gateway snapshot |
| OAuth | `/api/oauth/providers`, `/login`, `/flows/{id}`, `/flows/{id}/poll`, `/logout`, `POST /api/oauth/mcp/{action}`, `/oauth/callback` | Provider and MCP OAuth flows |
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
