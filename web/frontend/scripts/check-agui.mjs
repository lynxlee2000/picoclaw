// Verify the actual Go wire format. No API keys, browser or external inference.
import assert from "node:assert/strict"
import { execFileSync } from "node:child_process"
import { mkdtempSync, readFileSync, rmSync } from "node:fs"
import { tmpdir } from "node:os"
import { join } from "node:path"
import { fileURLToPath } from "node:url"

import { AbstractAgent, verifyEvents } from "@ag-ui/client"
import {
  AgentCapabilitiesSchema,
  EventSchema,
  MessageSchema,
  RunAgentInputSchema,
} from "@ag-ui/core/schemas"
import { from, lastValueFrom } from "rxjs"

const repo = fileURLToPath(new URL("../../../", import.meta.url))
const read = (path) => JSON.parse(readFileSync(path, "utf8"))

async function check(
  frames,
  input = { threadId: "room", runId: "q", messages: [] },
) {
  // Controls may interleave. All uppercase events go into the SDK exactly
  // as received, without unwrapping, renaming, reordering or adding fields.
  const events = []
  for (const frame of frames) {
    if (frame.type === "server.hello") {
      AgentCapabilitiesSchema.parse(frame.payload.agent_capabilities)
    } else if (frame.type === "session.update") {
      EventSchema.parse(frame.event)
    } else if (/^[A-Z]/.test(frame.type)) {
      for (const key of [
        "payload",
        "session_id",
        "turn_id",
        "snapshot",
        "final",
        "batchId",
        "position",
      ]) {
        assert.ok(!(key in frame), `Unexpected ${frame.type}.${key}`)
      }
      EventSchema.parse(frame)
      events.push(frame)
    }
  }
  assert.equal(events[0].type, "RUN_STARTED")
  assert.equal(events[0].threadId, input.threadId)
  assert.equal(events[0].runId, input.runId)
  const end = events.at(-1)
  assert.ok(["RUN_ERROR", "RUN_FINISHED"].includes(end.type))
  await lastValueFrom(from(events).pipe(verifyEvents()))
  if (end.type === "RUN_ERROR") return
  assert.equal(end.runId, input.runId)
  assert.equal(end.threadId, input.threadId)
  class Replay extends AbstractAgent {
    run() {
      return from(events)
    }
  }
  const agent = new Replay({
    threadId: input.threadId,
    initialMessages: input.messages,
  })
  await agent.runAgent({ runId: input.runId })
  return agent.messages
}

function comparable(messages) {
  return messages
    .filter((m) => m.role !== "activity")
    .map((m) => ({
      role: m.role,
      id: m.id,
      content: m.content ?? "",
      toolCallId: m.toolCallId,
      toolCalls: m.toolCalls?.map(({ id, type, function: fn }) => ({
        id,
        type,
        name: fn.name,
        arguments: fn.arguments,
      })),
    }))
}

const traces = mkdtempSync(join(tmpdir(), "picobot-agui-"))
try {
  execFileSync(
    "go",
    [
      "test",
      "-tags",
      "goolm",
      "-count=1",
      "-run",
      "^(TestAGUIRun|TestBridgeTerminalToolStep)$",
      "./internal/testgateway",
    ],
    {
      cwd: join(repo, "app"),
      env: { ...process.env, PICOBOT_AGUI_TRACES: traces },
      stdio: "inherit",
    },
  )
  for (const scenario of [
    "stream",
    "nonstream",
    "split",
    "split-nonstream",
    "parallel",
    "keyless",
    "stream-only",
    "tool-only",
    "resume",
    "split-resume",
    "split-steer",
    "limit",
    "send-file",
    "a2ui",
    "loop",
    "cancel",
    "error",
  ]) {
    const { input, frames, history, followUp } = read(
      join(traces, scenario + ".json"),
    )
    RunAgentInputSchema.parse(input)
    for (const m of history) MessageSchema.parse(m)
    const messages = await check(frames, input)
    if (scenario === "error") assert.equal(messages, undefined)
    else if (scenario === "a2ui") {
      const snapshots = frames.filter(
        (f) =>
          f.type === "ACTIVITY_SNAPSHOT" && f.activityType === "a2ui-surface",
      )
      assert.equal(snapshots.length, 2)
      const live = messages.filter(
        (m) => m.role === "activity" && m.activityType === "a2ui-surface",
      )
      const records = history.filter((m) => m.metadata.a2ui)
      assert.equal(live.length, 1)
      assert.equal(records.length, 1)
      assert.equal(live[0].id, records[0].id)
      assert.deepEqual(live[0].content, records[0].metadata.a2ui)
      assert.deepEqual(live[0].content, snapshots[1].content)
      assert.deepEqual(
        live[0].content.versions[0].a2ui_operations,
        snapshots[0].content.a2ui_operations,
      )
      assert.deepEqual(
        comparable(messages.filter((m) => m.id !== live[0].id)),
        comparable(history.filter((m) => m.id !== live[0].id)),
        scenario,
      )
    } else if (scenario === "send-file") {
      // The generic SDK leaves CUSTOM deliveries to the client. Check
      // that the file and the receipt correspond to exactly two extra
      // journal records and neither contributes another assistant text.
      const files = frames.filter(
        (f) => f.type === "CUSTOM" && f.name === "picoclaw.media",
      )
      assert.equal(files.length, 1)
      const file = files[0].value
      const delivery = history.find((m) => m.id === file.messageId)
      assert.equal(delivery.role, "assistant")
      assert.equal(delivery.content, "")
      assert.equal(file.attachments[0].filename, "guide.txt")
      assert.deepEqual(delivery.metadata.attachments, file.attachments)
      const receipt = history.at(-1)
      assert.equal(receipt.role, "assistant")
      assert.equal(receipt.content, "")
      assert.equal(receipt.metadata.turnStatus, "completed")
      assert.equal(receipt.metadata.metrics.total_tokens, 15)
      const core = history.filter((m) => m !== delivery && m !== receipt)
      assert.deepEqual(comparable(messages), comparable(core), scenario)
    } else if (followUp) {
      RunAgentInputSchema.parse(followUp)
      // The SDK retains custom-retracted drafts. They must have distinct
      // IDs, and the replacement answer must stand alone even without a
      // Pico-specific subscriber. The UI test also checks draft removal.
      const removed = new Set(
        frames
          .filter(
            (e) => e.type === "CUSTOM" && e.name === "picoclaw.message.retract",
          )
          .map((e) => e.value.messageId),
      )
      assert.equal(removed.size, 3)
      assert.equal(messages.at(-1).content, "Revised")
      const live = messages.filter((m) => !removed.has(m.id))
      live.splice(1, 0, ...followUp.messages)
      assert.deepEqual(comparable(live), comparable(history), scenario)
    } else assert.deepEqual(comparable(messages), comparable(history), scenario)
    console.log(`Gateway ${scenario} passed`)
  }
  for (const scenario of read(
    join(repo, "testdata/protocol-fixtures/scenarios.json"),
  )) {
    const messages = await check(scenario.frames)
    if (scenario.name === "approval")
      assert.equal(messages[0].content.status, "approved")
    if (scenario.textFrames) await check(scenario.textFrames)
    console.log(`Fixture ${scenario.name} passed`)
  }
  execFileSync(
    process.execPath,
    [
      fileURLToPath(
        new URL("./vitest.mjs", import.meta.resolve("vitest/package.json")),
      ),
      "run",
      "src/features/chat/stream-fixtures.test.ts",
      "src/features/a2ui/surface.test.tsx",
    ],
    {
      cwd: join(repo, "web/frontend"),
      env: { ...process.env, PICOBOT_AGUI_TRACES: traces },
      stdio: "inherit",
    },
  )
} finally {
  rmSync(traces, { recursive: true, force: true })
}
