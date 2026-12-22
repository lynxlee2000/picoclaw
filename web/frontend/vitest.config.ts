import { readFileSync, readdirSync } from "node:fs"
import path from "node:path"

import react from "@vitejs/plugin-react"
import { defineConfig } from "vitest/config"

const traces = process.env.PICOBOT_AGUI_TRACES
const runs = traces
  ? readdirSync(traces)
      .filter((file) => file.endsWith(".json"))
      .map((file) => ({
        file,
        data: readFileSync(path.join(traces, file), "utf8"),
      }))
  : []

export default defineConfig({
  plugins: [react()],
  resolve: {
    alias: {
      "@": path.resolve(import.meta.dirname, "./src"),
    },
  },
  test: {
    server: { deps: { inline: ["@copilotkit/react-core"] } },
    environment: "jsdom",
    provide: { gatewayRuns: runs },
    setupFiles: ["./src/test/setup.ts"],
    include: ["src/**/*.{test,spec}.{ts,tsx}"],
    restoreMocks: true,
  },
})
