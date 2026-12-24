import { describe, expect, it } from "vitest"

import { EMPTY_FORM, buildConfigPatch, buildFormFromConfig } from "./form-model"

describe("buildFormFromConfig auxiliary models", () => {
  it("reads compaction and vision model names", () => {
    const form = buildFormFromConfig({
      agents: {
        defaults: {
          auxiliary: {
            compaction: "cheap-model",
            vision: "vision-model",
          },
        },
      },
    })

    expect(form.auxiliaryCompaction).toBe("cheap-model")
    expect(form.auxiliaryVision).toBe("vision-model")
  })

  it("defaults missing auxiliary slots to empty", () => {
    const form = buildFormFromConfig({
      agents: { defaults: {} },
    })

    expect(form.auxiliaryCompaction).toBe(EMPTY_FORM.auxiliaryCompaction)
    expect(form.auxiliaryVision).toBe(EMPTY_FORM.auxiliaryVision)
  })

  it("ignores non-string auxiliary values", () => {
    const form = buildFormFromConfig({
      agents: {
        defaults: {
          auxiliary: {
            compaction: 42,
            vision: ["not-a-model"],
          },
        },
      },
    })

    expect(form.auxiliaryCompaction).toBe("")
    expect(form.auxiliaryVision).toBe("")
  })

  it("reads tools.image_generate.model_name", () => {
    const form = buildFormFromConfig({
      tools: {
        image_generate: {
          enabled: true,
          model_name: "image-model",
        },
      },
    })

    expect(form.imageGenerateModelName).toBe("image-model")
  })

  it("defaults missing or non-string image_generate model_name to empty", () => {
    expect(buildFormFromConfig({}).imageGenerateModelName).toBe(
      EMPTY_FORM.imageGenerateModelName,
    )
    expect(
      buildFormFromConfig({
        tools: { image_generate: { model_name: 123 } },
      }).imageGenerateModelName,
    ).toBe("")
  })
})

describe("buildConfigPatch save contract", () => {
  it("ignores deprecated summarize_message_threshold=0 and omits it from the patch", () => {
    const form = buildFormFromConfig({
      agents: {
        defaults: {
          workspace: "~/.picoclaw/workspace",
          summarize_message_threshold: 0,
        },
      },
    })

    const patch = buildConfigPatch(form) as {
      agents: { defaults: Record<string, unknown> }
    }
    expect(patch.agents.defaults).not.toHaveProperty(
      "summarize_message_threshold",
    )
  })

  it("does not write a second copy of registry parameters", () => {
    const form = buildFormFromConfig({
      agents: {
        defaults: {
          workspace: "~/.picoclaw/workspace",
          context_window: 65536,
          max_tokens: 128,
        },
      },
    })
    const patch = buildConfigPatch(form) as {
      agents: { defaults: Record<string, unknown> }
    }
    expect(patch.agents.defaults).not.toHaveProperty("context_window")
    expect(patch.agents.defaults).not.toHaveProperty("max_tokens")
  })
})
