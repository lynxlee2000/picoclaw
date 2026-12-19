import bridge from "./bridge.js?raw"
import { type CanvasDoc } from "./types"

const libraries: Record<string, string[]> = {
  ui: ["ui.css"],
  lucide: ["lucide-mini.js"],
  chart: ["chart.min.js"],
  katex: ["katex.min.css", "katex.min.js"],
  mermaid: ["mermaid.min.js"],
  d3: ["d3-mini.min.js"],
}
const cache = new Map<string, Promise<string>>()
async function asset(file: string) {
  const response = await fetch(
    "/api/genui/assets/" + encodeURIComponent(file),
    { credentials: "same-origin" },
  )
  if (!response.ok)
    throw Error(`Missing runtime: ${file} (${response.status})`)
  return response.text()
}
export function theme() {
  const dark = document.documentElement.classList.contains("dark")
  const vars: Record<string, string> = {
    "--font-sans": "system-ui,sans-serif",
    "--font-mono": "ui-monospace,monospace",
    "--radius-sm": "4px",
    "--radius": "8px",
    "--radius-lg": "14px",
    "--shadow-sm": "0 1px 3px #0001",
    "--shadow-md": "0 6px 20px #0002",
    "--ease-snappy": "cubic-bezier(.2,.8,.2,1)",
  }
  const colors = dark
    ? "#17171a #1f1f24 #27272d #1f1f24 #fafafa #b5b5bf #9696a2 #ffffff20 #ffffff38 #91b9ff #91b9ff24 #10131a #4ade80 #fbbf24 #fb7185"
    : "#fcfcfd #fff #f2f2f4 #fff #17171a #686b76 #797983 #17171a14 #17171a24 #1f4f9e #1f4f9e24 #fff #15803d #a16207 #be123c"
  "bg surface surface-2 surface-elevated text text-muted text-subtle line line-strong accent accent-soft accent-fg success warning danger"
    .split(" ")
    .forEach((k, i) => (vars["--" + k] = colors.split(" ")[i]))
  "xs sm base lg xl 2xl 3xl"
    .split(" ")
    .forEach(
      (k, i) => (vars["--text-" + k] = [12, 14, 16, 18, 20, 24, 30][i] + "px"),
    )
  return { dark, vars }
}
const svgSanitizerScript = `(() => {
  const raw = document.getElementById("__pico_svg_src")?.textContent || ""
  const doc = new DOMParser().parseFromString(raw, "image/svg+xml")
  const svg = doc.documentElement
  if (!svg || svg.nodeName.toLowerCase() !== "svg" || doc.querySelector("parsererror")) {
    document.querySelector("main").textContent = "Invalid SVG"
    return
  }
  const blocked = new Set(["script", "foreignobject", "iframe", "object", "embed"])
  const clean = (el) => {
    for (const child of Array.from(el.children)) {
      if (blocked.has(child.localName.toLowerCase())) {
        child.remove()
        continue
      }
      for (const attr of Array.from(child.attributes)) {
        const name = attr.name.toLowerCase()
        if (name.startsWith("on") || ((name === "href" || name === "xlink:href") && /^\\s*(javascript:|data:text\\/html)/i.test(attr.value))) {
          child.removeAttribute(attr.name)
        }
      }
      clean(child)
    }
  }
  for (const attr of Array.from(svg.attributes)) {
    if (attr.name.toLowerCase().startsWith("on")) svg.removeAttribute(attr.name)
  }
  clean(svg)
  document.querySelector("main").appendChild(document.importNode(svg, true))
})()`

function escapeHTML(s: string) {
  return s
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;")
}

export async function canvasHTML(
  doc: CanvasDoc,
  inline: boolean,
  load = asset,
  nonce = "",
) {
  const ids = new Set(doc.libs)
  if (doc.kind === "html") ids.add("ui")
  if (doc.kind === "mermaid") ids.add("mermaid")
  const files = Object.entries(libraries)
    .filter(([id]) => ids.has(id))
    .flatMap(([, files]) => files)
  const imports = await Promise.all(
    files.map(async (file) => {
      if (load === asset && !cache.has(file))
        cache.set(
          file,
          load(file).catch((error) => {
            cache.delete(file)
            throw error
          }),
        )
      const raw = await (load === asset ? cache.get(file)! : load(file))
      return file.endsWith(".css")
        ? "<style>" + raw + "</style>"
        : "<script>" + raw.replace(/<\/script/gi, "<\\/script") + "</script>"
    }),
  )
  const bridgeInvocation =
    "(" +
    bridge.trim() +
    ")(" +
    JSON.stringify(theme()) +
    "," +
    JSON.stringify(inline ? "inline" : "stage") +
    "," +
    JSON.stringify(nonce) +
    ")"
  const head =
    "<!doctype html><head><meta charset=utf-8><meta http-equiv=\"Content-Security-Policy\" content=\"default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data: blob:; font-src data:; media-src blob: data:; connect-src 'none'; base-uri 'none'; form-action 'none'; frame-src 'none'\"><style>*{box-sizing:border-box}body{margin:0;color:var(--text);font:14px/1.5 var(--font-sans)}button{background:var(--surface-2);color:inherit;border:1px solid var(--line);border-radius:var(--radius)}svg{max-width:100%;height:auto}</style><script>" +
    bridgeInvocation +
    "</script>" +
    imports.join("") +
    "</head>"
  if (doc.kind === "mermaid")
    return (
      head +
      '<body><main></main><script>async function draw(t){mermaid.initialize({startOnLoad:false,securityLevel:"strict",theme:t.dark?"dark":"default"});document.querySelector("main").innerHTML=(await mermaid.render("diagram",' +
      JSON.stringify(doc.source).replaceAll("<", "\\u003c") +
      ")).svg}draw(picoclaw.theme);picoclaw.onThemeChange(draw)</script>"
    )
  if (doc.kind === "svg")
    return (
      head +
      '<body><main style="display:grid;place-items:center"></main><textarea id="__pico_svg_src" hidden>' +
      escapeHTML(doc.source) +
      "</textarea><script>" +
      svgSanitizerScript +
      "</script></body>"
    )
  return (
    head +
    doc.source.replace(
      /<script\b[^>]*\bsrc\s*=\s*["']?\/_pico\/lib\/[\w.-]+["']?[^>]*>\s*<\/script>|<link\b[^>]*\bhref\s*=\s*["']?\/_pico\/(?:lib\/)?[\w.-]+["']?[^>]*>/gi,
      "",
    )
  )
}
