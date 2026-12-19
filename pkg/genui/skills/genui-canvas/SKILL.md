---
name: genui-canvas
description: Build offline diagrams or interactive sandbox apps.
---
Render directly with `render_canvas` and revise in place with `id` + `edits`. Never scrape session logs. Write and send an `.html` file via `send_file` only if the user explicitly requests an export.

Supply a stable id, title, kind, source, summary and fallback_text. Choose only negotiated kinds and libraries. Send full source for new content or option changes. Each edit needs old_text matching once and new_text.

- `svg` renders a static image. Provide a complete svg with viewBox. Omit scripts and events.
- `mermaid` accepts plain diagram source for flows, sequences, state machines, classes and ER diagrams. Omit Markdown fences.
- `html` supports custom interactions, simulations and prototypes. Make controls keyboard accessible and responsive. Use inline with frameless chrome for a focused visual, stage with toolbar for a longer task.

HTML runs offline. Skip CDNs, remote assets and external fonts. Declare each required ID in `libs` and load its files under `/_pico/lib/` with script or stylesheet tags. Use ui → ui.css, chart → chart.min.js, d3 → d3-mini.min.js, mermaid → mermaid.min.js, katex → katex.min.css and katex.min.js, lucide → lucide-mini.js. Mini builds are subsets.

Use `body { background:var(--bg); color:var(--text) }` and `.panel { background:var(--surface); border-color:var(--accent) }`. Never override `--bg`, `--surface` or `--text` on `:root`, and size to content instead of `vh`. Draw once with `window.picoclaw.theme` and repaint via `window.picoclaw.onThemeChange(draw)`.

Keep edits local. For explicit submission set `interactive:true` and call `await window.picoclaw.sendAction("review", {choice:selected}, "Review my selection")` from a click handler. Keep the payload small and show failures. Resolution confirms delivery only. A click grants no external permissions.
