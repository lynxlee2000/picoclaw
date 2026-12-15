import {
  IconBook,
  IconBrandGithub,
  IconLanguage,
  IconLoader2,
  IconLogout,
  IconMoon,
  IconPlayerPlay,
  IconPower,
  IconRefresh,
  IconSun,
} from "@tabler/icons-react"
import * as React from "react"
import { useTranslation } from "react-i18next"

import { postLauncherDashboardLogout } from "@/api/launcher-auth"
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog.tsx"
import { Button } from "@/components/ui/button.tsx"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu.tsx"
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "@/components/ui/tooltip"
import { useGateway } from "@/hooks/use-gateway.ts"
import { useTheme } from "@/hooks/use-theme.ts"

export function AppSidebarControls() {
  const { i18n, t } = useTranslation()
  const { theme, toggleTheme } = useTheme()
  const {
    state: gwState,
    loading: gwLoading,
    canStart,
    embedded,
    startReason,
    restartRequired,
    start,
    restart,
    stop,
    error: gwError,
  } = useGateway()

  const isRunning = gwState === "running"
  const transitioning =
    gwState === "starting" || gwState === "restarting" || gwState === "stopping"
  const isStopped = gwState === "stopped" || gwState === "unknown"
  const gatewayDisabled =
    embedded || gwLoading || transitioning || (!isRunning && !canStart)
  const [showStopDialog, setShowStopDialog] = React.useState(false)
  const [showLogoutDialog, setShowLogoutDialog] = React.useState(false)

  const handleLogout = async () => {
    await postLauncherDashboardLogout()
    globalThis.location.assign("/launcher-login")
  }

  const handleGatewayToggle = () => {
    if (gatewayDisabled) return
    if (isRunning) {
      setShowStopDialog(true)
    } else {
      void start()
    }
  }

  const handleGatewayRestart = () => {
    if (gatewayDisabled || !restartRequired || !canStart) return
    void restart()
  }

  const confirmStop = () => {
    setShowStopDialog(false)
    stop()
  }

  const gatewayLabel = embedded
    ? t("header.gateway.status.embedded")
    : transitioning
      ? t(`header.gateway.status.${gwState}`)
      : t(
          isRunning
            ? "header.gateway.action.stop"
            : "header.gateway.action.start",
        )
  const gatewayTooltip = embedded
    ? gatewayLabel
    : (gwError ?? (!canStart && startReason ? startReason : gatewayLabel))
  const docsLabel = t("tour.docs.title")
  const githubLabel = t("header.github")
  const languageLabel = t("header.language", { defaultValue: "Language" })
  const themeLabel =
    theme === "dark"
      ? t("header.lightMode", { defaultValue: "Light mode" })
      : t("header.darkMode", { defaultValue: "Dark mode" })

  return (
    <>
      <AlertDialog open={showStopDialog} onOpenChange={setShowStopDialog}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t("header.gateway.stopDialog.title")}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {t("header.gateway.stopDialog.description")}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t("common.cancel")}</AlertDialogCancel>
            <AlertDialogAction
              onClick={confirmStop}
              className="bg-destructive text-destructive-foreground hover:bg-destructive/90"
            >
              {t("header.gateway.stopDialog.confirm")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <AlertDialog open={showLogoutDialog} onOpenChange={setShowLogoutDialog}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t("header.logout.tooltip")}</AlertDialogTitle>
            <AlertDialogDescription>
              {t("header.logout.description")}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t("common.cancel")}</AlertDialogCancel>
            <AlertDialogAction onClick={() => void handleLogout()}>
              {t("header.logout.confirm")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <div className="flex flex-wrap items-center justify-center gap-1 group-data-[collapsible=icon]:flex-col">
        {restartRequired && !embedded && (
          <Tooltip delayDuration={700}>
            <TooltipTrigger asChild>
              <Button
                variant="secondary"
                size="icon-sm"
                className="size-8 bg-amber-500/15 text-amber-700 hover:bg-amber-500/25 hover:text-amber-800 dark:text-amber-300 dark:hover:bg-amber-500/25"
                onClick={handleGatewayRestart}
                disabled={gatewayDisabled || !canStart}
                aria-label={t("header.gateway.action.restart")}
                title={t("header.gateway.action.restart")}
              >
                <IconRefresh className="size-4" />
              </Button>
            </TooltipTrigger>
            <TooltipContent>
              {t("header.gateway.restartRequired")}
            </TooltipContent>
          </Tooltip>
        )}

        <Tooltip
          delayDuration={gwError || (!canStart && startReason) ? 0 : 700}
        >
          <TooltipTrigger asChild>
            <span
              className={
                gatewayDisabled && startReason
                  ? "cursor-not-allowed"
                  : undefined
              }
              tabIndex={gatewayDisabled && startReason ? 0 : undefined}
            >
              <Button
                variant={
                  embedded || transitioning
                    ? "secondary"
                    : isRunning
                      ? "destructive"
                      : "default"
                }
                size="icon-sm"
                className={`size-8 ${
                  isStopped ? "bg-green-500 text-white hover:bg-green-600" : ""
                } ${gatewayDisabled ? "pointer-events-none" : ""}`}
                data-tour="gateway-button"
                onClick={handleGatewayToggle}
                disabled={gatewayDisabled}
                aria-label={gatewayLabel}
                title={gatewayLabel}
              >
                {gwLoading || transitioning ? (
                  <IconLoader2 className="size-4 animate-spin opacity-70" />
                ) : isRunning ? (
                  <IconPower className="size-4 opacity-80" />
                ) : (
                  <IconPlayerPlay className="size-4 opacity-80" />
                )}
              </Button>
            </span>
          </TooltipTrigger>
          <TooltipContent>{gatewayTooltip}</TooltipContent>
        </Tooltip>

        {/* Docs Link */}
        <Tooltip delayDuration={700}>
          <TooltipTrigger asChild>
            <Button
              variant="ghost"
              size="icon-sm"
              className="size-8"
              data-tour="docs-button"
              aria-label={docsLabel}
              title={docsLabel}
              asChild
            >
              <a
                href="https://afjcjsbx.github.io/picoclaw/"
                target="_blank"
                rel="noreferrer"
              >
                <IconBook className="size-4.5" />
              </a>
            </Button>
          </TooltipTrigger>
          <TooltipContent>{docsLabel}</TooltipContent>
        </Tooltip>

        {/* GitHub Repository Link */}
        <Tooltip delayDuration={700}>
          <TooltipTrigger asChild>
            <Button
              variant="ghost"
              size="icon-sm"
              className="size-8"
              aria-label={githubLabel}
              title={githubLabel}
              asChild
            >
              <a
                href="https://github.com/afjcjsbx/picoclaw"
                target="_blank"
                rel="noreferrer"
              >
                <IconBrandGithub className="size-4.5" />
              </a>
            </Button>
          </TooltipTrigger>
          <TooltipContent>{githubLabel}</TooltipContent>
        </Tooltip>

        {/* Language Switcher */}
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button
              variant="ghost"
              size="icon-sm"
              className="size-8"
              aria-label={languageLabel}
              title={languageLabel}
            >
              <IconLanguage className="size-4.5" />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent side="top" align="center">
            <DropdownMenuItem onClick={() => i18n.changeLanguage("en")}>
              English
            </DropdownMenuItem>
            <DropdownMenuItem onClick={() => i18n.changeLanguage("zh")}>
              简体中文
            </DropdownMenuItem>
            <DropdownMenuItem onClick={() => i18n.changeLanguage("cs")}>
              Čeština
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>

        {/* Theme Toggle */}
        <Button
          variant="ghost"
          size="icon-sm"
          className="size-8"
          onClick={toggleTheme}
          aria-label={themeLabel}
          title={themeLabel}
        >
          {theme === "dark" ? (
            <IconSun className="size-4.5" />
          ) : (
            <IconMoon className="size-4.5" />
          )}
        </Button>

        {/* Logout */}
        <Tooltip delayDuration={700}>
          <TooltipTrigger asChild>
            <Button
              variant="ghost"
              size="icon-sm"
              className="size-8"
              onClick={() => setShowLogoutDialog(true)}
              aria-label={t("header.logout.tooltip")}
              title={t("header.logout.tooltip")}
            >
              <IconLogout className="size-4.5" />
            </Button>
          </TooltipTrigger>
          <TooltipContent>{t("header.logout.tooltip")}</TooltipContent>
        </Tooltip>
      </div>
    </>
  )
}
