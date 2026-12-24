import { IconAdjustments } from "@tabler/icons-react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"
import { useState } from "react"
import { useTranslation } from "react-i18next"
import { toast } from "sonner"

import {
  isSettingsConflict,
  readEditorConfig,
  settingsClient,
} from "@/api/settings"
import { ConfigChangeNotice } from "@/components/config-change-notice"
import { PageHeader } from "@/components/page-header"
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from "@/components/ui/alert-dialog"
import { Button } from "@/components/ui/button"
import { Textarea } from "@/components/ui/textarea"
import { showSaveSuccessOrRestartToast } from "@/lib/restart-required"
import { refreshGatewayState } from "@/store/gateway"

export function RawConfigPage() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()

  const [send] = useState(() => settingsClient())
  const [draft, setDraft] = useState<{ text: string; etag: string } | null>(
    null,
  )
  const { data: snapshot, isLoading } = useQuery({
    queryKey: ["config", "editor"],
    queryFn: ({ signal }) => readEditorConfig(signal),
  })

  const mutation = useMutation({
    mutationFn: async (submission: { text: string; etag: string }) => {
      const res = await send("/api/config", {
        method: "PUT",
        headers: {
          "Content-Type": "application/json",
          "If-Match": submission.etag,
        },
        body: submission.text,
      })
      if (!res.ok) {
        throw Object.assign(new Error("Failed to save config"), {
          status: res.status,
        })
      }
    },
    onSuccess: async (_, submitted) => {
      await queryClient.invalidateQueries({ queryKey: ["config"] })
      setDraft((value) => (value === submitted ? null : value))
      void refreshGatewayState({ force: true }).then((gateway) => {
        showSaveSuccessOrRestartToast(
          t,
          t("pages.config.save_success"),
          t("navigation.config"),
          gateway?.restartRequired === true,
        )
      })
    },
    onError: (error) => {
      if (isSettingsConflict(error)) {
        toast.error(t("registry.conflict"))
        void queryClient.invalidateQueries({ queryKey: ["config"] })
        return
      }
      toast.error(t("pages.config.save_error"))
    },
  })

  const isDirty = draft !== null
  const effectiveEditorValue =
    draft?.text ?? (snapshot ? JSON.stringify(snapshot.value, null, 2) : "")
  const edit = (text: string) => {
    if (!snapshot) return
    setDraft((previous) => ({ text, etag: previous?.etag ?? snapshot.etag }))
  }

  const handleSave = () => {
    if (!draft || mutation.isPending) return
    try {
      JSON.parse(draft.text)
      mutation.mutate(draft)
    } catch {
      toast.error(t("pages.config.invalid_json"))
    }
  }

  const handleFormat = () => {
    try {
      const formatted = JSON.stringify(
        JSON.parse(effectiveEditorValue),
        null,
        2,
      )
      edit(formatted)
      toast.success(t("pages.config.format_success"))
    } catch (error) {
      toast.error(
        t(
          "pages.config.format_error",
          error instanceof Error ? error.message : "Invalid JSON format.",
        ),
      )
    }
  }

  const [showResetDialog, setShowResetDialog] = useState(false)

  const confirmReset = () => {
    setDraft(null)
    toast.info(t("pages.config.reset_success"))
    setShowResetDialog(false)
  }

  return (
    <div className="flex h-full flex-col">
      <PageHeader title={t("pages.config.raw_json_title")}>
        <Button variant="outline" asChild>
          <Link to="/config">
            <IconAdjustments className="size-4" />
            {t("pages.config.back_to_visual")}
          </Link>
        </Button>
      </PageHeader>

      <div className="flex min-h-0 flex-1 flex-col p-1 lg:p-3 lg:p-6">
        <div className="mx-auto flex h-full min-h-0 w-full max-w-[1000px] flex-col">
          {isLoading ? (
            <div className="flex flex-1 items-center justify-center">
              <p>{t("labels.loading")}</p>
            </div>
          ) : (
            <div className="flex min-h-0 flex-1 flex-col gap-3">
              {isDirty && (
                <ConfigChangeNotice
                  kind="save"
                  title={t("common.saveChangesTitle")}
                  description={t("pages.config.unsaved_changes")}
                  className="shrink-0"
                />
              )}
              <div className="relative min-h-0 flex-1 overflow-hidden rounded-lg border shadow-sm">
                <Textarea
                  value={effectiveEditorValue}
                  disabled={!snapshot || mutation.isPending}
                  onChange={(e) => edit(e.target.value)}
                  wrap="off"
                  className="h-full min-h-0 resize-none overflow-auto border-0 bg-transparent px-4 py-3 font-mono text-sm [overflow-wrap:normal] whitespace-pre shadow-none focus-visible:ring-0"
                  placeholder={t("pages.config.json_placeholder")}
                />
              </div>
              <div className="flex shrink-0 justify-end gap-2">
                <Button
                  variant="outline"
                  onClick={handleFormat}
                  disabled={mutation.isPending}
                >
                  {t("pages.config.format")}
                </Button>
                <AlertDialog
                  open={showResetDialog}
                  onOpenChange={setShowResetDialog}
                >
                  <AlertDialogTrigger asChild>
                    <Button
                      variant="outline"
                      disabled={!isDirty}
                      onClick={() => setShowResetDialog(true)}
                    >
                      {t("common.reset")}
                    </Button>
                  </AlertDialogTrigger>
                  <AlertDialogContent>
                    <AlertDialogHeader>
                      <AlertDialogTitle>
                        {t("pages.config.reset_confirm_title")}
                      </AlertDialogTitle>
                      <AlertDialogDescription>
                        {t("pages.config.reset_confirm_desc")}
                      </AlertDialogDescription>
                    </AlertDialogHeader>
                    <AlertDialogFooter>
                      <AlertDialogCancel>
                        {t("common.cancel")}
                      </AlertDialogCancel>
                      <AlertDialogAction onClick={confirmReset}>
                        {t("common.confirm")}
                      </AlertDialogAction>
                    </AlertDialogFooter>
                  </AlertDialogContent>
                </AlertDialog>
                <Button
                  onClick={handleSave}
                  disabled={mutation.isPending || !isDirty || !snapshot}
                >
                  {mutation.isPending ? t("common.saving") : t("common.save")}
                </Button>
              </div>
            </div>
          )}
        </div>
      </div>
    </div>
  )
}
