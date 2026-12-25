# PicoBot

<img src="resources/PicoBot.svg" alt="PicoBot" width="64">

PicoBot is the MyGo client for PicoClaw Gateway. On desktop it opens chat directly and attaches to the local Gateway or starts one in the background. Mobile restores a paired Gateway or lets you pair the device.

When PicoBot starts the Gateway, the Web launcher can use the same local instance for chat. Quit PicoBot to stop that instance. If PicoBot connected to an existing standalone Gateway, quitting the app leaves it running.

## Settings

Open the gear at the bottom of the desktop rail or choose **Settings** in the phone drawer. Desktop windows at least 1024 DIPs wide show navigation beside the selected page. Press `/` to search settings from the desktop menu. Phones and narrower windows keep the search and scroll position when returning from a detail page. On iOS, the tab strip returns when you leave Settings.

General and chat preferences are local to this installation. Pick a language, appearance, accent, send shortcut, streaming display and tool visibility without editing the Gateway. Login startup and minimize-to-tray controls appear only when available. Closing a tray-enabled window hides it. Use **Quit** to exit.

For a first conversation, add a provider account, fetch its catalog or add a model manually, review its capabilities, enable the model and explicitly select a default. A Gateway without a default remains available for pairing and configuration. **This release requires new model configuration.** See [account setup and credentials](../docs/guides/model-registry.md) or [中文版](../docs/guides/model-registry.zh.md).

Expand a provider to see its models. Search reveals matches across accounts. Use **More actions** to test a connection, add a model manually or preview deletion. Open a model's name to review its capabilities. Provider marks from the supplied [LobeHub Icons](https://github.com/lobehub/lobe-icons) artwork are bundled locally. Custom endpoints have a generic server icon.

**Voice input** shows the actual installation state on the connected Gateway. Choose **Auto**, **Local** or **Cloud**. Once the local model is installed, its **More actions** menu offers loading, unloading and removal. Automatic selection evaluates the chosen cloud account or searches configured accounts in order. An unavailable selection can fall back to local before sending audio in Auto. A failed cloud request is not silently sent elsewhere. Once recording starts, a changed destination requires a new recording.

Regenerate the app and Android foreground icons from the bundled SVG with `go run -tags goolm ./tools/render-icon` in this directory.

## Main chat

PicoBot opens **Main chat** on launch and after pairing. Devices connected to the same Gateway share this Pico conversation (`session_id=main`). Its history stays separate from the agent's fallback for system events. Opening an empty chat does not write a session to disk.

Choose **New chat** in the sidebar to start a separate conversation. In narrow windows and on phones, open the sidebar with the menu button. **Recent chats** lets you reopen saved conversations, including those from previous versions. Reconnecting keeps your current selection. Restarting returns to **Main chat**.

PicoBot looks up the main chat with `GET /v1/sessions?pico_chat_id=main` and loads the latest 100 record groups when a match exists. Each group keeps a tool batch and its results together. The Gateway resolves that ID before pagination. Until a chat has a storage key, Stop uses POST /v1/sessions/stop with the same chat ID.

Scroll to the top of a conversation and choose **Load earlier messages** for another page. Your draft and reading position stay in place. A failed request leaves the current messages available and offers **Retry**. On reconnection PicoBot refreshes the loaded pages, including messages sent from another device while the connection was down. Local sends still waiting for acknowledgement stay in the conversation.

## Interactive cards and attachments

PicoBot advertises the A2UI 1.0 Basic, PicoClaw and MCP catalogs. The Gateway's `render_a2ui` tool emits standard messages. The [offline gallery](examples/a2ui/README.md) runs with `go run -tags goolm ./examples/a2ui` from this directory.

The native renderer handles layouts, controls and data bindings. Use the expand icon at the top right to open Stage. HTML, Mermaid and McpApp components have page-scoped untrusted WebViews. Only authorized MCP applications can request tool access. The host bundles the MCP Apps SDK for offline use. To rebuild the host after changing its JavaScript, run `pnpm install --frozen-lockfile` and `pnpm run build` in `internal/ui/stage/host`.

Saved uploads appear alongside the original message text. The client fetches previews through the authenticated Gateway connection. See the [Pico protocol](../docs/reference/gateway-api.md#interactive-cards) for message types and limits.

## Run on a desktop

```sh
cd app
CGO_ENABLED=1 GOFLAGS=-tags=goolm go tool mygo dev
```

MyGo disables cgo by default on desktop. Without `CGO_ENABLED=1`, the build omits the recorder and the microphone button next to **Send**.

## Add context to a message

Chat displays replies as they arrive by default. **Settings → Chat → Stream replies** changes presentation while retaining incoming events and history. For a single complete response, call `AppStore.SendChatRequest` with `client.ChatRequest.Stream` pointing to `false`. This only affects the current request. See the [Pico WebSocket protocol](../docs/reference/gateway-api.md#pico-websocket-protocol) for channel and provider requirements.

PicoBot shows **Working for …** directly below your question, above the steps and streamed answer. When several prompts start a turn together, one timer follows the group. When the reply finishes, **Worked for …** shows the duration in the same position, including for plain text replies. Sending a follow-up keeps the current timer running. If the agent takes the follow-up after earlier steps, its later steps appear under **Continued for …**. A follow-up that starts its own turn gets a separate timer.

Reasoning streams in place and folds under **Reasoning** when the answer or a tool starts. If there are steps to show, the arrow beside the duration expands reasoning, progress text and tool activity. All final answer segments stay visible when the steps collapse. Copy and quote use the same answer in either state. Click or tap the heading, or press Enter or Space, to show the steps in their original order. Stopping before any output leaves just your question in the conversation.

With **Show tool calls** on, tool calls stay visible during execution. Turning it off preserves history, errors and approvals. Expand a finished turn to inspect failed, denied or incomplete calls. Interactive cards and files stay visible. A turn you stop stays open until the next turn. Gateway failures have a separate failure label. Expand a tool row to inspect its arguments and result. Each block has its own copy action. **Sources** lists the distinct HTTP and HTTPS references in a finished answer. Open a title to follow the link, or copy the URL without visiting the site.

Each reply has one set of actions below its last text, card or attachment. **Copy message** and **Quote message** use the original Markdown from all answer segments, excluding progress text. Selecting part of an answer offers both actions for just the selection. Your own messages have copy and quote buttons below the bubble. On wide desktop windows, hover over an earlier message or focus its controls to reveal them. The quote stays above the editor as part of that conversation’s draft. Remove it with the close button, or send it with a follow-up. PicoBot sends a Markdown blockquote so other clients and the agent can read the same excerpt.

For saved Pico conversations, PicoBot requests `GET /v1/sessions/{id}?include_thoughts=1&include_tools=1&include_usage=1`. The Gateway returns reasoning, tool metadata, recorded durations and available token usage to devices with chat access. This includes replies delivered directly by a tool. On reconnect, PicoBot keeps the current streamed text and reasoning while the Gateway finishes writing the turn. The journal uses `metadata.turnId` and `metadata.turnStatus` to reconcile steering and cancellation receipts.

Assistant images load as their rows become visible. Each window runs at most two inline image loads at once and caches up to twelve scaled images for the current conversation. Previews and downloads resolve against the selected Gateway. Clearing a conversation releases its cached images and sent-message previews.

The [message layout](internal/ui/message/slots.go) separates activity, quoted text, body, attachments, status, actions, sources and expanded details. Use `chat.Pane.MessageSlots` to override a slot while keeping the others. The editor has separate `composer.Options.Quote` and `Preview` slots so a quote and attachments can appear together.

Type a trigger in the editor. Choose an item with the arrow keys and Enter or Tab, or tap it. Escape closes the picker. Enter sends on desktop and Shift+Enter inserts a line break. Selecting an item only edits the draft.

- `@` references files offered by this Gateway's workspace catalog. The agent receives a workspace path, without uploading a second copy.
- `$` selects installed skills. Pick as many as you need. The client sends them in order as `/use review,summarize <message>`, removing duplicates. Use a Gateway with multi-skill support for this syntax.
- `/` at the start of a message finds built-in and custom commands. Type arguments after selecting a command.

The reusable [composer](internal/ui/composer) stores each selected reference by scope, kind, and ID. Use `Register(trigger, provider)` once per source. Publish new candidate snapshots on the UI thread. Save `Draft()` and call `Restore` after loading the catalog to preserve references. PicoBot's [source registrations](internal/ui/chat/context.go) supply the trigger, localized title, loader, and mapping from a selected ID to the outgoing message.

## Install on a personal iPhone

Run these commands from `app/` on a Mac with Xcode. Sign in to Xcode,
pair the iPhone, enable Developer Mode and keep it unlocked during installation.
Use `go tool mygo devices` to find the UDID. Save your team ID and UDID in
`.mygo/ios.env` (ignored by Git) as two shell assignments.

```sh
IOS_TEAM=YOUR_TEAM_ID
IOS_DEVICE=YOUR_IPHONE_UDID
```

```sh
./tools/ios/install.sh refresh   # first install or expired profile
./tools/ios/install.sh           # build, install and launch
./tools/ios/install.sh build     # signed IPA only
```

The refresh command lets Xcode register the device and manage the development
profile using a temporary signing project. Xcode may reuse a valid profile.
The script prints its expiration date in UTC. If prompted on first launch,
trust your development identity under Settings → General → VPN & Device Management.

The script stages the app in a temporary sibling directory and writes
`dist/ios-arm64/picobot-dev-<version>.ipa`. It uses `io.picobot.app.dev`
and the `picobot_personal` build tag to omit APNs for personal teams.
Regular iOS distribution builds and Android builds retain push support.

## Connect to a remote Gateway

Start a current PicoClaw build with the control plane enabled. Enable the Pico channel for chat. The Gateway defaults to a loopback listener. A phone needs a reachable LAN address or an HTTPS endpoint. Use HTTPS when connecting over a network you do not trust.

An existing Pico token can authenticate during migration. A Gateway without one issues a bootstrap token at startup when no active device token exists. Create a pairing ticket, choose **Pair device** on the phone, enter the server URL and code, and revoke the bootstrap device after enrollment. Disabling the control plane or changing its authentication and event limits requires a Gateway restart.

## Dictation and stopping replies

Tap the microphone next to **Send** to dictate. If the selected Gateway needs Qwen3-ASR 0.6B and Silero VAD, an administrator must confirm the download and its size in the microphone prompt or in **Settings → Voice input**. Canceling that prompt neither downloads nor records. Download progress appears next to the microphone. Leave the progress bar visible to start recording when ready. Tap the microphone again, click elsewhere or press Escape to keep downloading in the background without starting a recording. The ring around the microphone still shows progress. Tap **×** (Cancel download) beside the percentage to stop the shared download and remove unfinished files. Local dictation then works offline without an API key. A phone still needs to reach its paired Gateway.

Tap the check mark to transcribe, or the cross to discard. Recording also ends and starts transcription automatically at five minutes. Edit or undo the text inserted at the caret. Only **Send** submits the draft to the agent. The paperclip still sends audio attachments. Retry keeps the same recording in memory until success or cancellation. Switching conversations discards pending dictation.

To change direction, choose **Stop** and send the new instruction in the same conversation. You can keep typing. PicoBot holds messages you submit during the stop and sends them in order once the Gateway confirms the outcome. If the stop fails or the connection is replaced before confirmation, PicoBot keeps the held messages for manual retry. Earlier queued inputs that the agent never used are also marked **Cancelled**.

You can switch chats and return to the original conversation to choose **Resend**. Each retry gets a new message ID and uses the original text, attachments and streaming setting. The drafts live in memory. Quitting PicoBot or explicitly disconnecting the Gateway discards them.

With history enabled, the Gateway keeps the original request, steering the agent consumed, tool results and the partial reply. The next request includes this progress and an interruption notice. A reply already being committed finishes normally. **Not run** means the tool never started. **Stopped** means the tool was interrupted and its effects may be incomplete. A tool that finishes during cancellation keeps its actual result. Check file changes and other external effects before asking the agent to retry or undo a step.

The default `auto` mode uses eligible transcription models. Set `voice.model_name` to an internal model ID to pin one cloud model, or leave it empty for automatic selection. The `local` mode keeps recordings on the Gateway. A failed local request never uses a cloud provider. See the [configuration guide](../docs/guides/configuration.md#picobot-dictation).

Desktop installers built with `tools/package-desktop` include the verified [transcribe.cpp v0.6.0](https://github.com/handy-computer/transcribe.cpp/releases/tag/v0.6.0) libraries and licenses. Standalone and development Gateways fetch the pinned archive on first install. Only developers building the recording client need a C compiler and `CGO_ENABLED=1` for malgo. Mobile builds already enable cgo.

| Gateway target | Local recognition |
| --- | --- |
| macOS arm64 | Metal with CPU fallback |
| macOS amd64 | CPU |
| Windows amd64 | Vulkan with CPU fallback. The first install includes a verified 3.1 MiB Microsoft x64 runtime download. |
| Linux amd64 and arm64 with glibc and libstdc++ | Vulkan with CPU fallback. Enable cgo or add `asr_native` to the existing build tags. |
| Static Linux builds, other targets | Status reports `unsupported`. Cloud recognition and connections to voice-enabled Gateways remain available. |

To build a Linux Gateway without a C compiler on a glibc target, run `CGO_ENABLED=0 go build -tags goolm,asr_native ./cmd/picoclaw` at the repository root. The default no-cgo Linux build keeps static linking for Alpine.

## AG-UI interoperability

PicoBot and the Web UI require Pico session control version 3.0. Use the matching Gateway build. They send AG-UI 1.0 run inputs and receive flat execution events. See the [WebSocket contract](../docs/reference/gateway-api.md#pico-websocket-protocol).

From `web/frontend`, run `pnpm test:ag-ui` with Go and the frontend dependencies installed. The test uses a temporary local Gateway and a scripted model. It validates raw runs with the official JavaScript SDK and compares reconstructed messages with the authenticated history. It also verifies what a text-only PicoClient receives when a tool delivers a file directly or repeated tool failures end the run.

## Build and verify

```sh
cd app
go test -race -tags goolm ./...
GOFLAGS=-tags=goolm go tool mygo vet .
go run -tags goolm ./tools/package-desktop
go tool mygo doctor
```

The desktop packaging command defaults to the build machine. Use `-platform windows/amd64` or another supported desktop target with a matching C toolchain for cross-compilation. Put MyGo installer flags such as `-sign` after `--`. The command downloads the platform runtime, checks SHA-256, stages libraries and license files as platform resources for signing, then removes the staging directory. Model weights are never packaged. Use `GOFLAGS=-tags=goolm go tool mygo build -platform ios/simulator` to build the remote client on macOS.

### Optional live dictation test

From `app/`, supply a canonical mono PCM16 WAV at 16 kHz, such as [Google FLEURS Chinese test item 1906](https://github.com/handy-computer/transcribe.cpp/blob/v0.6.0/samples/fleurs-zh.wav). The test uses a real embedded Gateway and MyGo's headless tester, replacing the hardware capture boundary with the WAV. It starts without speech files or a chat model. It clicks the microphone, verifies that recording and download wait for confirmation, then approves the download. It checks that dictation leaves the history empty and sending stays disabled. It then registers an isolated loopback test endpoint, explicitly selects its chat model, sends the edited text and verifies both messages in Gateway history. Use a fresh test directory and allow about 1 GiB of free space.

```sh
export PICOBOT_ASR_TEST_HOME="$(mktemp -d)"
export PICOBOT_ASR_WAV="$PWD/fleurs-zh.wav"
export PICOBOT_ASR_EXPECT="新篇章"
go test -tags goolm -count=1 -timeout 45m -run '^TestLiveLocalDictation$' -v ./internal/ui/chat
```

To exercise an installed build, set `PICOBOT_ASR_TEST_APP` to the absolute path of the PicoBot executable before the test. The test starts its own instance, checks the PID and attaches to that instance's Gateway. On macOS the executable is inside `PicoBot.app/Contents/MacOS/`. Use an isolated OS user data directory as well as a fresh PicoClaw Home.

For a cold offline restart, repeat the test with `PICOBOT_ASR_OFFLINE=1` and external networking disabled. Keep loopback available for PicoBot and the Gateway. Only a directory initialized by the online test is accepted. The offline test also pairs a second client in a phone layout, dictates against the same Gateway session and revokes the test device.

### Optional live model test

To check native model details and send one real chat message, use an eligible default API-key model whose exact upstream ID appears in models.dev with input/output modalities and token limits. Compatible proxies are supported. Set `PICOCLAW_KEY_PASSPHRASE` and a usable SSH key for temporary credential encryption. This opt-in test reads the selected account and starts an isolated Gateway with tools and fallback models disabled. It drops cached catalog records from the isolated model, clicks the native discovery button, checks the rendered settings and verifies a random code in the final assistant message. The request may incur charges.

```sh
PICOBOT_LIVE_METADATA_CONFIG="$HOME/.picoclaw/config.json" go test -count=1 -tags goolm ./internal/ui/chat -run '^TestLiveMetadataClient$' -timeout 4m -v
```

Set `PICOBOT_SNAPSHOT_DIR` to a private directory for screenshots. The model settings screenshot includes the provider address.

The ordinary suite uses scripted model replies. To test the configured default model from `app/`, run the following command. It makes billable requests. Use a current-version configuration and a Unix host with command approval support.

```sh
PICOBOT_LIVE_CONFIG="$HOME/.picoclaw/config.json" go test -count=1 -tags goolm ./internal/ui/chat -run '^TestLiveModelChat$' -timeout 8m -v
```

The test starts a temporary Gateway with its own chat and workspace. Only the test script `./report.sh` can run, once, after the headless client approves it. The test verifies a random code in the tool output and answer, copies a source, quotes the selection, sends a follow-up and reopens the chat. Set `PICOBOT_SNAPSHOT_DIR` to a private directory to save test screenshots.

To compare DeepSeek on the same OpenAI-compatible relay, also set `PICOBOT_LIVE_DEEPSEEK_MODEL=deepseek-flash` for that command. Use a model ID served by the configured endpoint. The test uses the DeepSeek adapter with thinking enabled for that run only. It checks that a reasoning disclosure can expand and collapse, then verifies the saved conversation contains reasoning after reopening. The default model and endpoint stay unchanged.

Desktop builds are written under `dist/`. Windows installers require NSIS. Mobile packages require the Android SDK and NDK or Xcode and iOS provisioning. The mobile client connects to an existing Gateway.
