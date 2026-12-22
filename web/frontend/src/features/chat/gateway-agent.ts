import { AbstractAgent } from "@ag-ui/client"
import type { BaseEvent, Message, RunAgentInput } from "@ag-ui/core"
import { lastValueFrom, of } from "rxjs"

// One agent per pane. The controller serializes socket frames, so the SDK
// can start each projection at the latest journal checkpoint, even if an
// HTTP history refresh replaced the affected row between two deltas.
export class GatewayAgent extends AbstractAgent {
  run(input: RunAgentInput) {
    return of(input.forwardedProps as BaseEvent)
  }
  async project(runId: string, frame: BaseEvent, seed: Message[]) {
    this.messages = seed
    try {
      const input = this.prepareRunAgentInput({ runId, forwardedProps: frame })
      const change = await lastValueFrom(
        this.apply(input, this.run(input), []),
        {
          defaultValue: { messages: seed },
        },
      )
      return change.messages ?? seed
    } finally {
      this.messages = []
    }
  }
}
