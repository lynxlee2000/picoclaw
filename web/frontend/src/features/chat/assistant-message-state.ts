import type {
  ChatApproval,
  ChatApprovalStatus,
  ChatModelFailover,
  ChatModelFailoverFailure,
} from "@/store/chat"

export function normalizeApprovalStatus(
  value: unknown,
): ChatApprovalStatus | undefined {
  if (typeof value !== "string") {
    return undefined
  }
  switch (value.trim().toLowerCase()) {
    case "approved":
      return "approved"
    case "denied":
      return "denied"
    case "expired":
      return "expired"
    case "cancelled":
    case "canceled":
      return "cancelled"
    default:
      return undefined
  }
}

export function parseApproval(value: unknown): ChatApproval | undefined {
  if (!value || typeof value !== "object" || Array.isArray(value)) {
    return undefined
  }

  const raw = value as Record<string, unknown>
  const token = typeof raw.token === "string" ? raw.token.trim() : ""
  if (!token) {
    return undefined
  }

  const command =
    typeof raw.command === "string" && raw.command.trim()
      ? raw.command
      : undefined
  const reason =
    typeof raw.reason === "string" && raw.reason.trim() ? raw.reason : undefined
  const rawExpiresAt = raw.expiresAt
  const numericExpiresAt =
    typeof rawExpiresAt === "number"
      ? rawExpiresAt
      : typeof rawExpiresAt === "string" && rawExpiresAt.trim()
        ? Number(rawExpiresAt)
        : Number.NaN
  const expiresAt = Number.isFinite(numericExpiresAt)
    ? numericExpiresAt
    : undefined
  const status = normalizeApprovalStatus(raw.status)

  return {
    token,
    ...(command ? { command } : {}),
    ...(reason ? { reason } : {}),
    ...(expiresAt !== undefined ? { expiresAt } : {}),
    ...(status ? { status } : {}),
  }
}

function toOptionalString(value: unknown): string | undefined {
  if (typeof value !== "string") {
    return undefined
  }
  const trimmed = value.trim()
  return trimmed || undefined
}

function toOptionalNumber(value: unknown): number | undefined {
  if (value === null || value === undefined || value === "") {
    return undefined
  }
  const numeric = typeof value === "number" ? value : Number(value)
  return Number.isFinite(numeric) ? numeric : undefined
}

function parseModelFailoverFailure(
  raw: unknown,
): ChatModelFailoverFailure | undefined {
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) {
    return undefined
  }
  const value = raw as Record<string, unknown>
  const model = toOptionalString(value.model)
  const provider = toOptionalString(value.provider)
  if (!model && !provider) {
    return undefined
  }
  const displayName = toOptionalString(value.display_name)
  const reason = toOptionalString(value.reason)
  const status = toOptionalNumber(value.status)
  const message = toOptionalString(value.message)
  const durationMs = toOptionalNumber(value.duration_ms)
  return {
    ...(provider ? { provider } : {}),
    ...(model ? { model } : {}),
    ...(displayName ? { display_name: displayName } : {}),
    ...(reason ? { reason } : {}),
    ...(status !== undefined ? { status } : {}),
    ...(message ? { message } : {}),
    ...(value.skipped === true ? { skipped: true } : {}),
    ...(durationMs !== undefined ? { duration_ms: durationMs } : {}),
  }
}

export function parseModelFailover(
  raw: unknown,
): ChatModelFailover | undefined {
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) {
    return undefined
  }
  const value = raw as Record<string, unknown>
  const failures = Array.isArray(value.failures)
    ? value.failures
        .map(parseModelFailoverFailure)
        .filter((failure): failure is ChatModelFailoverFailure =>
          Boolean(failure),
        )
    : []
  if (failures.length === 0) {
    return undefined
  }
  const fallbackProvider = toOptionalString(value.fallback_provider)
  const fallbackModel = toOptionalString(value.fallback_model)
  const fallbackDisplayName = toOptionalString(value.fallback_display_name)
  return {
    failures,
    ...(fallbackProvider ? { fallback_provider: fallbackProvider } : {}),
    ...(fallbackModel ? { fallback_model: fallbackModel } : {}),
    ...(fallbackDisplayName
      ? { fallback_display_name: fallbackDisplayName }
      : {}),
    ...(value.exhausted === true ? { exhausted: true } : {}),
  }
}

export function applyText(
  previous: string,
  content: { delta: string; snapshot?: boolean },
) {
  return content.snapshot ? content.delta : previous + content.delta
}
