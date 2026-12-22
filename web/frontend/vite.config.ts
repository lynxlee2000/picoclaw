import { readFileSync } from "node:fs"
import { createRequire } from "node:module"
import path from "path"

import tailwindcss from "@tailwindcss/vite"
import { tanstackRouter } from "@tanstack/router-plugin/vite"
import react from "@vitejs/plugin-react"
import { defineConfig } from "vite"

const requireAsset = createRequire(import.meta.url)
const assets = ["sandbox.html", "sandbox.js"].map((name) => ({
  fileName: "a2ui-sandbox/" + name,
  source: readFileSync(requireAsset.resolve("@a2ui/sandbox/sandbox/" + name)),
}))

export default defineConfig({
  plugins: [
    {
      name: "a2ui-sandbox",
      configureServer(server) {
        server.middlewares.use((req, res, next) => {
          const asset = assets.find(
            (a) => "/" + a.fileName === req.url?.split("?")[0],
          )
          if (!asset) return next()
          res.setHeader(
            "Content-Type",
            asset.fileName.endsWith(".js")
              ? "application/javascript"
              : "text/html",
          )
          const proxy = asset.fileName.endsWith(".html")
          res.setHeader("X-Content-Type-Options", "nosniff")
          res.setHeader("Cache-Control", "no-cache")
          res.setHeader("Referrer-Policy", "no-referrer")
          res.setHeader("X-Frame-Options", proxy ? "SAMEORIGIN" : "DENY")
          if (proxy)
            res.setHeader(
              "Content-Security-Policy",
              "frame-ancestors 'self'; object-src 'none'",
            )
          res.end(asset.source)
        })
      },
      generateBundle() {
        for (const asset of assets) this.emitFile({ type: "asset", ...asset })
      },
    },
    tanstackRouter({
      target: "react",
      autoCodeSplitting: true,
    }),
    react(),
    tailwindcss(),
  ],
  resolve: {
    alias: {
      "@": path.resolve(import.meta.dirname, "./src"),
    },
  },
  build: {
    chunkSizeWarningLimit: 2048,
  },
  server: {
    fs: {
      allow: [
        import.meta.dirname,
        path.resolve(import.meta.dirname, "../../pkg/a2ui/schema"),
      ],
    },
    proxy: {
      "/api": {
        target: "http://localhost:18800",
        changeOrigin: false,
      },
      "/pico/media": {
        target: "http://localhost:18800",
        changeOrigin: true,
      },
      "/pico/ws": {
        target: "ws://localhost:18800",
        ws: true,
      },
    },
  },
})
