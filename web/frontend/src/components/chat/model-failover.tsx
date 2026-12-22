import { IconAlertTriangle } from "@tabler/icons-react"
import { useTranslation } from "react-i18next"

import type { ChatModelFailover, ChatModelFailoverFailure } from "@/store/chat"

function modelFailoverFailureLabel(failure: ChatModelFailoverFailure): string {
  const display = failure.display_name?.trim()
  if (display) {
    return display
  }
  if (failure.provider && failure.model) {
    return `${failure.provider}/${failure.model}`
  }
  return failure.model?.trim() || failure.provider?.trim() || "—"
}

function modelFailoverFallbackLabel(failover: ChatModelFailover): string {
  const display = failover.fallback_display_name?.trim()
  if (display) {
    return display
  }
  if (failover.fallback_provider && failover.fallback_model) {
    return `${failover.fallback_provider}/${failover.fallback_model}`
  }
  return (
    failover.fallback_model?.trim() || failover.fallback_provider?.trim() || ""
  )
}

export function ModelFailoverItem({
  failover,
  fallbackContent,
}: {
  failover?: ChatModelFailover
  fallbackContent: string
}) {
  const { t } = useTranslation()

  if (!failover) {
    const text = fallbackContent.trim()
    if (!text) {
      return null
    }
    return (
      <div className="text-muted-foreground my-1 flex items-start gap-2 rounded-xl border border-amber-500/30 bg-amber-500/5 px-3 py-2 text-[13px] leading-5">
        <IconAlertTriangle
          aria-hidden="true"
          className="mt-0.5 size-3.5 shrink-0 text-amber-600 dark:text-amber-400"
        />
        <span className="min-w-0 [overflow-wrap:anywhere]">{text}</span>
      </div>
    )
  }

  const fallbackModel = modelFailoverFallbackLabel(failover)

  return (
    <div className="my-1 rounded-xl border border-amber-500/30 bg-amber-500/5 px-3 py-2.5 text-[13px] leading-5">
      <div className="flex items-center gap-1.5 font-medium text-amber-700 dark:text-amber-400">
        <IconAlertTriangle aria-hidden="true" className="size-3.5 shrink-0" />
        <span>{t("chat.modelFailover.title")}</span>
      </div>
      <div className="mt-1.5 space-y-1">
        {failover.failures.map((failure, index) => {
          const reason = failure.reason
            ? t(`chat.modelFailover.reasons.${failure.reason}`, {
                defaultValue: failure.reason,
              })
            : ""
          const detail = failure.message?.trim() ?? ""
          return (
            <div
              key={`${failure.provider ?? ""}-${failure.model ?? ""}-${index}`}
              className="text-muted-foreground [overflow-wrap:anywhere]"
            >
              <span className="text-foreground/85 font-medium">
                {modelFailoverFailureLabel(failure)}
              </span>
              {failure.skipped ? (
                <span>
                  {" — "}
                  {t("chat.modelFailover.skipped", {
                    detail: detail || t("chat.modelFailover.cooldown"),
                  })}
                </span>
              ) : (
                <span>
                  {" — "}
                  {reason && (
                    <span className="text-foreground/70">{reason}</span>
                  )}
                  {reason && detail ? ": " : ""}
                  {detail}
                  {failure.status !== undefined && (
                    <span className="text-muted-foreground/70">
                      {" "}
                      ({failure.status})
                    </span>
                  )}
                </span>
              )}
            </div>
          )
        })}
      </div>
      <div className="text-muted-foreground mt-1.5">
        {failover.exhausted
          ? t("chat.modelFailover.exhausted")
          : t("chat.modelFailover.fallbackTo", {
              model: fallbackModel || t("chat.modelFailover.unknownModel"),
            })}
      </div>
    </div>
  )
}
