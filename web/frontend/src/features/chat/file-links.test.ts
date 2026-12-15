import { describe, expect, it } from "vitest"

import { filePathMatches, linkifyMarkdownPaths } from "./file-links"

describe("filePathMatches", () => {
  it("ignores ordinary slash prose and dates", () => {
    const prose =
      "Choose yes/no and/or input/output over TCP/IP with CI/CD on 2026/12/15 or /clear"
    expect(filePathMatches(prose)).toEqual([])
  })

  it("matches genuine relative, rooted, unix, windows, and standalone file paths", () => {
    const text =
      "Files: src/app.ts, ./scripts/run.sh, ~/notes/todo.md, /etc/hosts, C:\\Users\\dev\\a.txt, and README.md."
    expect(filePathMatches(text).map((m) => m.path)).toEqual([
      "src/app.ts",
      "./scripts/run.sh",
      "~/notes/todo.md",
      "/etc/hosts",
      "C:\\Users\\dev\\a.txt",
      "README.md",
    ])
  })

  it("ignores bare URLs containing file-like segments", () => {
    expect(
      filePathMatches("Visit https://example.com/src/app.ts?file=README.md"),
    ).toEqual([])
  })
})

describe("linkifyMarkdownPaths", () => {
  it("does not corrupt slash prose, existing markdown links, images, or HTML attributes", () => {
    const input = [
      "Use yes/no, and/or, input/output, TCP/IP, CI/CD, 2026/12/15.",
      "Read [README.md](https://example.com) and [`src/app.ts`](https://example.com/a).",
      'Preview <img src="foo/bar.png"> and <a href="src/app.ts">README.md</a></div>.',
      "![diagram](docs/arch.png)",
    ].join("\n")

    expect(linkifyMarkdownPaths(input)).toBe(input)
  })

  it("linkifies plain file paths and inline-code paths with alias resolution", () => {
    const input = "Edited `chat-page.tsx` and src/store/chat.ts"
    expect(
      linkifyMarkdownPaths(input, {
        "chat-page.tsx": "src/components/chat/chat-page.tsx",
      }),
    ).toBe(
      "Edited [chat-page.tsx](/api/files/preview?path=src%2Fcomponents%2Fchat%2Fchat-page.tsx) and [src/store/chat.ts](/api/files/preview?path=src%2Fstore%2Fchat.ts)",
    )
  })

  it("leaves fenced code blocks untouched", () => {
    const input = "```ts\nimport x from './src/app.ts'\n```"
    expect(linkifyMarkdownPaths(input)).toBe(input)
  })

  it("handles paths with line numbers and surrounding punctuation cleanly", () => {
    expect(filePathMatches("See (src/app.ts:42) and pkg/Makefile;").map((m) => m.path)).toEqual([
      "src/app.ts",
      "pkg/Makefile",
    ])
  })

  it("scales linearly on long continuous text and unclosed delimiters without quadratic backtracking", () => {
    for (const sample of [
      "a".repeat(32_000),
      "<".repeat(16_000),
      "[".repeat(16_000),
      "`a ".repeat(8_000),
    ]) {
      const start = performance.now()
      const output = linkifyMarkdownPaths(sample)
      const elapsedMs = performance.now() - start

      expect(output).toBe(sample)
      expect(elapsedMs).toBeLessThan(100)
    }
  })
})
