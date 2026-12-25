import { useQueryClient } from "@tanstack/react-query"
import { useEffect, useRef, useState } from "react"
import { useTranslation } from "react-i18next"
import { toast } from "sonner"

import {
  type MCPLogin,
  MCPOAuthError,
  type MCPServer,
  mcpOAuth,
} from "@/api/mcp"
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog"
import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"

function isSafeAuthURL(raw?: string): boolean {
  if (!raw) return false
  try {
    const parsed = new URL(raw)
    return parsed.protocol === "https:" || parsed.protocol === "http:"
  } catch {
    return false
  }
}

export function MCPOAuth({
  server,
  disabled,
}: {
  server: MCPServer
  disabled: boolean
}) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const [flow, setFlow] = useState<MCPLogin>()
  const [callback, setCallback] = useState("")
  const [busy, setBusy] = useState(false)
  const [confirmLogout, setConfirmLogout] = useState(false)
  const popup = useRef<Window | null>(null)
  const activeFlowRef = useRef<{ server: string; flowID: string } | null>(null)
  const mountedRef = useRef(true)

  function closePending() {
    popup.current?.close()
    popup.current = null
  }

  useEffect(() => {
    activeFlowRef.current =
      flow && flow.status === "pending"
        ? { server: server.name, flowID: flow.flow_id }
        : null
  }, [flow, server.name])

  useEffect(() => {
    mountedRef.current = true
    return () => {
      mountedRef.current = false
      closePending()
      const active = activeFlowRef.current
      if (active) {
        activeFlowRef.current = null
        void mcpOAuth(active.server, "cancel", active.flowID).catch(() => {})
      }
    }
  }, [])

  const name = server.name
  const failed = t(
    "pages.agent.mcp.oauth_error",
    "OAuth authorization failed or expired.",
  )
  const refresh = () =>
    void client.invalidateQueries({ queryKey: ["agents", "mcp"] })

  function oauthErrorMessage(err: unknown): string {
    if (err instanceof MCPOAuthError) {
      switch (err.code) {
        case "invalid_callback_url":
          return t(
            "pages.agent.mcp.oauth_invalid_callback",
            "Invalid redirect URL. Paste the full callback URL including state and code.",
          )
        case "login_in_progress":
          return t(
            "pages.agent.mcp.oauth_login_in_progress",
            "Another OAuth sign-in is already in progress for this server.",
          )
        case "flow_expired":
          return t(
            "pages.agent.mcp.oauth_flow_expired",
            "OAuth sign-in expired. Please start again.",
          )
        case "invalid_mcp_oauth":
          return t(
            "pages.agent.mcp.oauth_invalid_config",
            "MCP server OAuth configuration is invalid.",
          )
        case "logout_failed":
          return t(
            "pages.agent.mcp.oauth_logout_failed",
            "Failed to remove saved OAuth credentials.",
          )
      }
    }
    return failed
  }

  async function act(action: "login" | "logout" | "poll" | "cancel") {
    if (action === "login") {
      setCallback("")
      try {
        const tab = window.open("about:blank", "_blank")
        if (tab) {
          tab.opener = null
          if (tab.document?.body) {
            tab.document.body.textContent = t(
              "pages.agent.mcp.oauth_pending",
              "Waiting for authorization…",
            )
          }
          popup.current = tab
        }
      } catch {
        closePending()
      }
    } else closePending()
    setBusy(true)
    try {
      const next = await mcpOAuth(
        name,
        action,
        flow?.flow_id,
        action === "poll" ? callback.trim() : undefined,
      )
      if (!mountedRef.current) {
        closePending()
        if (action === "login" && next.status === "pending" && next.flow_id) {
          void mcpOAuth(name, "cancel", next.flow_id).catch(() => {})
        }
        return
      }
      if (next.status === "error") throw new Error()
      if (next.status === "pending") {
        activeFlowRef.current = { server: name, flowID: next.flow_id }
        setFlow(next)
        if (action === "poll") setCallback("")
      } else {
        activeFlowRef.current = null
        setFlow(undefined)
        setCallback("")
      }
      if (next.status === "success") refresh()
    } catch (err) {
      if (!mountedRef.current) return
      if (
        action === "cancel" &&
        err instanceof MCPOAuthError &&
        err.status === 404
      ) {
        closePending()
        activeFlowRef.current = null
        setFlow(undefined)
        setCallback("")
        return
      }
      if (
        action === "poll" &&
        err instanceof MCPOAuthError &&
        err.code === "invalid_callback_url"
      ) {
        toast.error(oauthErrorMessage(err))
        return
      }
      closePending()
      activeFlowRef.current = null
      setFlow(undefined)
      setCallback("")
      toast.error(oauthErrorMessage(err))
    } finally {
      if (mountedRef.current) {
        setBusy(false)
      }
    }
  }

  useEffect(() => {
    if (!flow || busy) return
    const controller = new AbortController()
    const timer = setTimeout(
      async () => {
        try {
          const next = await mcpOAuth(
            name,
            "poll",
            flow.flow_id,
            undefined,
            controller.signal,
          )
          if (controller.signal.aborted || !mountedRef.current) return
          if (next.status === "error") throw new Error()
          if (isSafeAuthURL(next.auth_url) && popup.current) {
            const tab = popup.current
            popup.current = null
            if (!tab.closed) tab.location.replace(next.auth_url!)
          }
          if (next.status === "pending") {
            setFlow(next)
          } else {
            activeFlowRef.current = null
            setFlow(undefined)
            setCallback("")
          }
          if (next.status === "success") {
            void client.invalidateQueries({ queryKey: ["agents", "mcp"] })
          }
        } catch (err) {
          if (!controller.signal.aborted && mountedRef.current) {
            closePending()
            activeFlowRef.current = null
            setFlow(undefined)
            setCallback("")
            const message =
              err instanceof MCPOAuthError && err.code === "flow_expired"
                ? t(
                    "pages.agent.mcp.oauth_flow_expired",
                    "OAuth sign-in expired. Please start again.",
                  )
                : failed
            toast.error(message)
          }
        }
      },
      flow.auth_url ? 1500 : 500,
    )
    return () => {
      clearTimeout(timer)
      controller.abort()
    }
  }, [flow, busy, name, client, failed, t])

  const safeAuthURL = isSafeAuthURL(flow?.auth_url) ? flow?.auth_url : undefined

  return (
    <>
      <Button
        size="sm"
        variant="outline"
        disabled={disabled || busy}
        onClick={() => void act("login")}
      >
        {t("pages.agent.mcp.oauth_login", "Sign in with OAuth")}
      </Button>
      {server.oauth_saved && (
        <Button
          size="sm"
          variant="outline"
          disabled={disabled || busy}
          onClick={() => setConfirmLogout(true)}
        >
          {t("pages.agent.mcp.oauth_logout", "Sign out")}
        </Button>
      )}
      <AlertDialog
        open={confirmLogout}
        onOpenChange={(open) => {
          if (!busy) setConfirmLogout(open)
        }}
      >
        <AlertDialogContent size="sm">
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t("pages.agent.mcp.oauth_logout_title", {
                name,
                defaultValue: "Sign out of {{name}}?",
              })}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {t("pages.agent.mcp.oauth_confirm", {
                name,
                defaultValue: "Remove saved credentials for {{name}}?",
              })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={busy}>
              {t("pages.agent.mcp.oauth_cancel", "Cancel")}
            </AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={busy}
              onClick={() => {
                setConfirmLogout(false)
                void act("logout")
              }}
            >
              {t("pages.agent.mcp.oauth_logout", "Sign out")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
      <Dialog
        open={!!flow}
        onOpenChange={(open) => {
          if (!open && !busy) void act("cancel")
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>OAuth · {name}</DialogTitle>
            <DialogDescription>
              {t("pages.agent.mcp.oauth_pending", "Waiting for authorization…")}
            </DialogDescription>
          </DialogHeader>
          {safeAuthURL && (
            <>
              <a
                className="text-primary underline"
                href={safeAuthURL}
                target="_blank"
                rel="noopener noreferrer"
              >
                {t("pages.agent.mcp.oauth_open", "Open authorization page")}
              </a>
              <details className="text-sm">
                <summary className="cursor-pointer">
                  {t(
                    "pages.agent.mcp.oauth_manual",
                    "Enter redirect URL manually",
                  )}
                </summary>
                <label className="mt-2 grid gap-2 text-sm">
                  {t(
                    "pages.agent.mcp.oauth_remote",
                    "If your browser cannot reach the gateway, paste the full redirect URL here.",
                  )}
                  <Input
                    type="password"
                    autoComplete="off"
                    value={callback}
                    placeholder={t(
                      "pages.agent.mcp.oauth_callback",
                      "Redirect URL",
                    )}
                    onChange={(e) => setCallback(e.target.value)}
                  />
                </label>
              </details>
            </>
          )}
          <div className="flex justify-end gap-2">
            <Button
              variant="outline"
              disabled={busy}
              onClick={() => void act("cancel")}
            >
              {t("pages.agent.mcp.oauth_cancel", "Cancel")}
            </Button>
            {safeAuthURL && callback.trim() && (
              <Button
                disabled={busy || !callback.trim()}
                onClick={() => void act("poll")}
              >
                {t("pages.agent.mcp.oauth_submit", "Submit")}
              </Button>
            )}
          </div>
        </DialogContent>
      </Dialog>
    </>
  )
}
