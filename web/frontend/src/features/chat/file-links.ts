const MAX_FILE_PATH_LENGTH = 512
const MAX_URL_SCHEME_LENGTH = 32
const MAX_HTML_TAG_LENGTH = 2048
const MAX_INLINE_SPAN_LENGTH = 2048

const EXTENSIONLESS_FILENAMES = new Set([
  "makefile",
  "dockerfile",
  "jenkinsfile",
  "vagrantfile",
  "procfile",
  "brewfile",
  "gemfile",
  "rakefile",
  "justfile",
  "taskfile",
  "license",
  "readme",
  "changelog",
])

const STANDALONE_EXTENSIONS = new Set([
  "txt",
  "md",
  "yaml",
  "yml",
  "json",
  "go",
  "py",
  "ts",
  "tsx",
  "js",
  "jsx",
  "css",
  "html",
  "toml",
  "sh",
  "pdf",
  "csv",
  "xml",
  "sql",
  "log",
  "conf",
  "mod",
  "sum",
  "env",
  "lock",
  "ini",
  "cfg",
  "rs",
  "c",
  "h",
  "cpp",
  "java",
])

const PUBLIC_HOSTNAME_TLDS =
  /\.(?:com|org|net|io|dev|ai|app|gov|edu|co|me|gg|xyz)$/i
const PATH_SEGMENT_RE = /^[A-Za-z0-9._@+-]+$/
const STANDALONE_PART_RE = /^[A-Za-z0-9_@+-]+$/
const EXTENSION_RE = /^[A-Za-z][A-Za-z0-9]{0,9}$/
const DOTFILE_RE = /^\.[A-Za-z][A-Za-z0-9._-]*$/
const BEFORE_BLOCK_RE = /[A-Za-z0-9_./:\\@-]/
const AFTER_BLOCK_RE = /[A-Za-z0-9_/\\]/

const AUTOLINK_STICKY_PATTERN =
  /<(?:[a-z][a-z0-9+.-]{0,31}:\/\/[^\s<>]+|mailto:[^\s<>]+|[^\s<>@]+@[^\s<>@]+)>/iy
const HTML_TAG_STICKY_PATTERN =
  /<\/?([A-Za-z][A-Za-z0-9-]*)(?:\s+(?:[^>"'\n]|"[^"\n]*"|'[^'\n]*')*)?\s*\/?>/y
const REFERENCE_DEF_STICKY_PATTERN = /[ \t]{0,3}\[[^\]\n]+\]:[ \t]*\S+/y

function isAsciiLetter(code: number): boolean {
  return (code >= 65 && code <= 90) || (code >= 97 && code <= 122)
}

function isUrlSchemeChar(code: number): boolean {
  return (
    isAsciiLetter(code) ||
    (code >= 48 && code <= 57) || // 0-9
    code === 43 || // +
    code === 45 || // -
    code === 46 // .
  )
}

function isPathTokenChar(code: number): boolean {
  return (
    isAsciiLetter(code) ||
    (code >= 48 && code <= 57) || // 0-9
    code === 46 || // .
    code === 95 || // _
    code === 64 || // @
    code === 43 || // +
    code === 45 || // -
    code === 126 || // ~
    code === 47 || // /
    code === 92 // \
  )
}

function isTrailingPunctuation(code: number): boolean {
  return (
    code === 46 || // .
    code === 44 || // ,
    code === 59 || // ;
    code === 58 || // :
    code === 33 || // !
    code === 63 // ?
  )
}

function isUrlTerminator(code: number): boolean {
  return (
    code <= 32 || // ASCII control + space
    code === 60 || // <
    code === 62 || // >
    code === 40 || // (
    code === 41 || // )
    code === 160 || // NBSP
    code === 0x3000 // fullwidth space
  )
}

// Linear O(N) bare-URL span scanner anchored on "://" so long continuous
// alphanumeric text never triggers regex backtracking.
function findUrlSpans(value: string): Array<{ start: number; end: number }> {
  const spans: Array<{ start: number; end: number }> = []
  let searchFrom = 0
  while (searchFrom < value.length) {
    const sep = value.indexOf("://", searchFrom)
    if (sep < 0) break

    let schemeStart = sep
    const minSchemeStart = Math.max(0, sep - MAX_URL_SCHEME_LENGTH)
    while (
      schemeStart > minSchemeStart &&
      isUrlSchemeChar(value.charCodeAt(schemeStart - 1))
    ) {
      schemeStart -= 1
    }

    if (
      schemeStart < sep &&
      isAsciiLetter(value.charCodeAt(schemeStart)) &&
      (schemeStart === 0 || !isUrlSchemeChar(value.charCodeAt(schemeStart - 1)))
    ) {
      let end = sep + 3
      while (end < value.length && !isUrlTerminator(value.charCodeAt(end))) {
        end += 1
      }
      if (end > sep + 3) {
        spans.push({ start: schemeStart, end })
        searchFrom = end
        continue
      }
    }

    searchFrom = sep + 3
  }
  return spans
}

function isValidMatchedPath(path: string): boolean {
  if (!path || path.length > MAX_FILE_PATH_LENGTH) return false

  // 1. Windows absolute path: C:\dir\file
  if (
    path.length >= 4 &&
    isAsciiLetter(path.charCodeAt(0)) &&
    path[1] === ":" &&
    path[2] === "\\"
  ) {
    const parts = path.slice(3).split("\\")
    return (
      parts.length >= 1 && parts.every((part) => PATH_SEGMENT_RE.test(part))
    )
  }

  // 2. Explicitly rooted home/relative path: ~/..., ./..., ../...
  if (
    path.startsWith("~/") ||
    path.startsWith("./") ||
    path.startsWith("../")
  ) {
    const rest = path.startsWith("../") ? path.slice(3) : path.slice(2)
    if (!rest) return false
    const parts = rest.split("/")
    return (
      parts.length >= 1 && parts.every((part) => PATH_SEGMENT_RE.test(part))
    )
  }

  // 3. Multi-segment Unix absolute path: /dir/file (at least one letter so
  //    numeric dates like /2026/12/15 are excluded).
  if (path.startsWith("/")) {
    const parts = path.slice(1).split("/")
    return (
      parts.length >= 2 &&
      parts.every((part) => PATH_SEGMENT_RE.test(part)) &&
      /[A-Za-z]/.test(path)
    )
  }

  // 4. Relative multi-segment path ending in an extension, dotfile, or
  //    well-known extensionless filename (e.g. src/app.ts, app/.env, pkg/Makefile).
  if (path.includes("/")) {
    const parts = path.split("/")
    if (
      parts.length < 2 ||
      !parts.every((part) => PATH_SEGMENT_RE.test(part))
    ) {
      return false
    }
    if (PUBLIC_HOSTNAME_TLDS.test(parts[0] ?? "")) {
      return false
    }
    const last = parts[parts.length - 1] ?? ""
    if (EXTENSIONLESS_FILENAMES.has(last.toLowerCase())) {
      return true
    }
    if (DOTFILE_RE.test(last)) {
      return true
    }
    const dot = last.lastIndexOf(".")
    if (dot >= 0) {
      const ext = last.slice(dot + 1)
      return EXTENSION_RE.test(ext)
    }
    return false
  }

  // Reject unrooted backslash tokens that are not Windows absolute paths.
  if (path.includes("\\")) {
    return false
  }

  // 5. Standalone filename with a recognized extension (e.g. README.md).
  const dotParts = path.split(".")
  if (dotParts.length < 2) return false
  const ext = dotParts[dotParts.length - 1] ?? ""
  if (!STANDALONE_EXTENSIONS.has(ext.toLowerCase())) {
    return false
  }
  for (let i = 0; i < dotParts.length - 1; i += 1) {
    if (!STANDALONE_PART_RE.test(dotParts[i] ?? "")) {
      return false
    }
  }
  return true
}

// Single-pass O(N) tokenizer + anchored candidate validator.
export function filePathMatches(value: string) {
  const matches: Array<{ start: number; end: number; path: string }> = []
  if (!value) return matches

  const urlSpans = findUrlSpans(value)
  let urlIndex = 0
  let i = 0
  const len = value.length

  while (i < len) {
    if (!isPathTokenChar(value.charCodeAt(i))) {
      i += 1
      continue
    }

    const rawStart = i
    // Recognize Windows drive letter prefix ("C:\...") as part of one token.
    if (
      i + 2 < len &&
      isAsciiLetter(value.charCodeAt(i)) &&
      value.charCodeAt(i + 1) === 58 && // :
      value.charCodeAt(i + 2) === 92 // \
    ) {
      i += 3
    }
    while (i < len && isPathTokenChar(value.charCodeAt(i))) {
      i += 1
    }
    const rawEnd = i

    if (rawEnd - rawStart > MAX_FILE_PATH_LENGTH) {
      continue
    }

    if (rawStart > 0 && BEFORE_BLOCK_RE.test(value[rawStart - 1] ?? "")) {
      continue
    }

    let end = rawEnd
    while (end > rawStart && isTrailingPunctuation(value.charCodeAt(end - 1))) {
      end -= 1
    }
    if (end <= rawStart) continue

    if (end < len && AFTER_BLOCK_RE.test(value[end] ?? "")) {
      continue
    }

    while (urlIndex < urlSpans.length && urlSpans[urlIndex].end <= rawStart) {
      urlIndex += 1
    }
    if (
      urlIndex < urlSpans.length &&
      rawStart < urlSpans[urlIndex].end &&
      end > urlSpans[urlIndex].start
    ) {
      continue
    }

    const path = value.slice(rawStart, end)
    if (!isValidMatchedPath(path)) continue

    matches.push({ start: rawStart, end, path })
  }

  return matches
}

export function isFilePath(value: string): boolean {
  const trimmed = value.trim()
  if (!trimmed) return false
  const [match] = filePathMatches(trimmed)
  return !!match && match.start === 0 && match.end === trimmed.length
}

function resolveFilePath(
  path: string,
  aliases?: Record<string, string>,
): string {
  return path.includes("/") || path.includes("\\")
    ? path
    : (aliases?.[path] ?? path)
}

export function filePreviewLink(
  path: string,
  aliases?: Record<string, string>,
): string {
  const label = path.replace(/[\\[\]]/g, "\\$&")
  const target = resolveFilePath(path, aliases)
  return `[${label}](/api/files/preview?path=${encodeURIComponent(target)})`
}

export function linkifyFileText(
  value: string,
  aliases?: Record<string, string>,
): string {
  let result = ""
  let offset = 0
  for (const { start, end, path } of filePathMatches(value)) {
    result += value.slice(offset, start) + filePreviewLink(path, aliases)
    offset = end
  }
  return offset > 0 ? result + value.slice(offset) : value
}

function scanInlineCodeEnd(text: string, start: number): number {
  let tickCount = 0
  while (text[start + tickCount] === "`") {
    tickCount += 1
  }
  let index = start + tickCount
  const limit = Math.min(text.length, start + MAX_INLINE_SPAN_LENGTH)
  while (index < limit && text[index] !== "\n") {
    if (text[index] === "`") {
      let closeCount = 0
      while (text[index + closeCount] === "`") {
        closeCount += 1
      }
      if (closeCount === tickCount) {
        return index + closeCount
      }
      index += closeCount
      continue
    }
    index += 1
  }
  return -1
}

function scanMarkdownLinkEnd(text: string, start: number): number {
  let index = start
  if (text[index] === "!") {
    index += 1
  }
  if (text[index] !== "[") {
    return -1
  }

  const limit = Math.min(text.length, start + MAX_INLINE_SPAN_LENGTH)
  // Scan balanced [...] label, skipping escapes and inline code spans.
  let bracketDepth = 1
  index += 1
  while (index < limit && bracketDepth > 0) {
    const ch = text[index]
    if (ch === "\n") {
      return -1
    }
    if (ch === "\\" && index + 1 < limit) {
      index += 2
      continue
    }
    if (ch === "`") {
      const codeEnd = scanInlineCodeEnd(text, index)
      if (codeEnd > 0) {
        index = codeEnd
        continue
      }
    }
    if (ch === "[") {
      bracketDepth += 1
    } else if (ch === "]") {
      bracketDepth -= 1
    }
    index += 1
  }
  if (bracketDepth !== 0) {
    return -1
  }

  // Inline link/image: [...](...)
  if (text[index] === "(") {
    let parenDepth = 1
    index += 1
    while (index < limit && parenDepth > 0) {
      const ch = text[index]
      if (ch === "\n") {
        return -1
      }
      if (ch === "\\" && index + 1 < limit) {
        index += 2
        continue
      }
      if (ch === "(") {
        parenDepth += 1
      } else if (ch === ")") {
        parenDepth -= 1
      }
      index += 1
    }
    return parenDepth === 0 ? index : -1
  }

  // Reference-style link/image: [...][ref]
  if (text[index] === "[") {
    index += 1
    while (index < limit) {
      const ch = text[index]
      if (ch === "\n" || ch === "[") {
        return -1
      }
      if (ch === "\\" && index + 1 < limit) {
        index += 2
        continue
      }
      if (ch === "]") {
        return index + 1
      }
      index += 1
    }
  }

  return -1
}

function findNextLinkMarker(block: string, from: number): number {
  const inlineIdx = block.indexOf("](", from)
  const refIdx = block.indexOf("][", from)
  if (inlineIdx < 0) return refIdx
  if (refIdx < 0) return inlineIdx
  return Math.min(inlineIdx, refIdx)
}

function linkifyMarkdownBlock(
  block: string,
  aliases?: Record<string, string>,
): string {
  let result = ""
  let plainStart = 0
  let index = 0
  let anchorDepth = 0
  let noMoreCommentClose = false
  let noMoreCloseAngle = false
  let nextLinkMarker = findNextLinkMarker(block, 0)
  let nextBacktick = block.indexOf("`", 0)

  const flushPlain = (end: number) => {
    if (end <= plainStart) return
    const chunk = block.slice(plainStart, end)
    result += anchorDepth > 0 ? chunk : linkifyFileText(chunk, aliases)
  }

  while (index < block.length) {
    const ch = block[index]

    // Skip reference link definitions at the start of a line: [ref]: https://...
    if (index === 0 || block[index - 1] === "\n") {
      REFERENCE_DEF_STICKY_PATTERN.lastIndex = index
      const refMatch = REFERENCE_DEF_STICKY_PATTERN.exec(block)
      if (refMatch) {
        flushPlain(index)
        result += refMatch[0]
        index += refMatch[0].length
        plainStart = index
        continue
      }
    }

    // Inline code spans: convert to preview link only when standalone path
    // outside of HTML anchors.
    if (ch === "`") {
      if (nextBacktick <= index) {
        nextBacktick = block.indexOf("`", index + 1)
      }
      const codeEnd =
        nextBacktick > index && nextBacktick - index <= MAX_INLINE_SPAN_LENGTH
          ? scanInlineCodeEnd(block, index)
          : -1
      if (codeEnd > 0) {
        flushPlain(index)
        const segment = block.slice(index, codeEnd)
        const code = segment.match(/^(`+)([\s\S]*)\1$/)
        result +=
          anchorDepth === 0 && code && isFilePath(code[2])
            ? filePreviewLink(code[2].trim(), aliases)
            : segment
        index = codeEnd
        plainStart = index
        continue
      }
    }

    // Existing markdown links and images: emit verbatim without nesting links.
    if (ch === "[" || (ch === "!" && block[index + 1] === "[")) {
      if (nextLinkMarker >= 0 && nextLinkMarker < index) {
        nextLinkMarker = findNextLinkMarker(block, index)
      }
      const linkEnd =
        nextLinkMarker > index &&
        nextLinkMarker - index <= MAX_INLINE_SPAN_LENGTH
          ? scanMarkdownLinkEnd(block, index)
          : -1
      if (linkEnd > 0) {
        flushPlain(index)
        result += block.slice(index, linkEnd)
        index = linkEnd
        plainStart = index
        continue
      }
    }

    // HTML comments, autolinks, and HTML tags (including attributes).
    if (ch === "<") {
      if (!noMoreCommentClose && block.startsWith("<!--", index)) {
        const commentEnd = block.indexOf("-->", index + 4)
        if (commentEnd >= 0) {
          flushPlain(index)
          const end = commentEnd + 3
          result += block.slice(index, end)
          index = end
          plainStart = index
          continue
        }
        noMoreCommentClose = true
      }
      if (!noMoreCloseAngle) {
        const closeBracket = block.indexOf(">", index + 1)
        if (closeBracket < 0) {
          noMoreCloseAngle = true
        } else if (closeBracket - index <= MAX_HTML_TAG_LENGTH) {
          AUTOLINK_STICKY_PATTERN.lastIndex = index
          const autolink = AUTOLINK_STICKY_PATTERN.exec(block)
          if (autolink) {
            flushPlain(index)
            result += autolink[0]
            index += autolink[0].length
            plainStart = index
            continue
          }
          HTML_TAG_STICKY_PATTERN.lastIndex = index
          const tag = HTML_TAG_STICKY_PATTERN.exec(block)
          if (tag) {
            flushPlain(index)
            const rawTag = tag[0]
            const tagName = tag[1].toLowerCase()
            if (tagName === "a") {
              if (rawTag.startsWith("</")) {
                anchorDepth = Math.max(0, anchorDepth - 1)
              } else if (!rawTag.endsWith("/>")) {
                anchorDepth += 1
              }
            }
            result += rawTag
            index += rawTag.length
            plainStart = index
            continue
          }
        }
      }
    }

    index += 1
  }

  flushPlain(block.length)
  return result
}

export function linkifyMarkdownPaths(
  value: string,
  aliases?: Record<string, string>,
): string {
  return value
    .split(/(```[\s\S]*?```|~~~[\s\S]*?~~~)/g)
    .map((block) => {
      if (block.startsWith("```") || block.startsWith("~~~")) return block
      return linkifyMarkdownBlock(block, aliases)
    })
    .join("")
}
