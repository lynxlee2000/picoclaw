const shapes = new Set([
  "g",
  "circle",
  "ellipse",
  "line",
  "path",
  "polygon",
  "polyline",
  "rect",
  "text",
])
const attributes = new Set([
  "x",
  "x1",
  "x2",
  "y",
  "y1",
  "y2",
  "width",
  "height",
  "rx",
  "ry",
  "cx",
  "cy",
  "r",
  "d",
  "points",
  "opacity",
  "stroke-width",
  "stroke-linecap",
  "stroke-linejoin",
  "stroke-dasharray",
  "stroke-opacity",
  "fill-rule",
  "fill-opacity",
  "font-size",
  "font-weight",
  "text-anchor",
  "transform",
  "fill",
  "stroke",
])
// Keep the accepted geometry subset in sync with MyGo and the Gateway.
// Reject the complete object if any shape cannot be represented safely.
export function graphicSource(p: Record<string, unknown>) {
  const fields =
    typeof p.viewBox === "string" ? p.viewBox.trim().split(/\s+/) : []
  const dims = fields.map(Number)
  const ratio = dims[2] / dims[3]
  if (
    fields.length !== 4 ||
    !dims.every((v) => Number.isFinite(v) && Math.abs(v) <= 1e6) ||
    dims[2] <= 0 ||
    dims[3] <= 0 ||
    ratio < 0.001 ||
    ratio > 1000
  )
    throw Error("Invalid Graphic viewport")
  const ns = "http://www.w3.org/2000/svg"
  const svg = document.createElementNS(ns, "svg")
  svg.setAttribute("viewBox", fields.join(" "))
  const encoder = new TextEncoder()
  let count = 0
  function draw(parent: Element, items: unknown, depth: number) {
    if (depth > 16 || !Array.isArray(items))
      throw Error("Invalid Graphic children")
    for (const row of items) {
      if (++count > 512) throw Error("Graphic exceeds node budget")
      if (!row || !shapes.has(row.tag)) throw Error("Invalid Graphic shape")
      const element = document.createElementNS(ns, row.tag)
      for (const [key, value] of Object.entries(row)) {
        if (key === "children" || key === "tag" || key === "text") continue
        if (!attributes.has(key)) throw Error("Invalid Graphic attribute")
        const raw = String(value)
        if (/[<>'";\\]|url/i.test(raw) || encoder.encode(raw).length > 65536)
          throw Error("Invalid Graphic attribute value")
        element.setAttribute(key, raw)
      }
      if (Object.hasOwn(row, "text")) {
        if (row.tag !== "text") throw Error("Unexpected Graphic text")
        element.textContent = String(row.text)
      }
      if (Object.hasOwn(row, "children")) {
        if (row.tag !== "g") throw Error("Unexpected Graphic group")
        draw(element, row.children, depth + 1)
      }
      parent.append(element)
    }
  }
  draw(svg, p.elements ?? [], 0)
  return new XMLSerializer().serializeToString(svg)
}
