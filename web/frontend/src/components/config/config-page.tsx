import { IconCode, IconDeviceFloppy, IconTag } from "@tabler/icons-react"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"
import { useEffect, useRef, useState } from "react"
import { useTranslation } from "react-i18next"
import { toast } from "sonner"

import { getAppConfig, patchAppConfig, resetAppConfig } from "@/api/channels"
import { postLauncherDashboardSetup } from "@/api/launcher-auth"
import { getModels, modelLabel } from "@/api/models"
import { isSettingsConflict, readEditorConfig } from "@/api/settings"
import {
  getAutoStartStatus,
  getLauncherConfig,
  getSystemVersionInfo,
  setAutoStartEnabled as updateAutoStartEnabled,
  setLauncherConfig as updateLauncherConfig,
} from "@/api/system"
import { ConfigChangeNotice } from "@/components/config-change-notice"
import {
  AgentDefaultsSection,
  AuxiliaryModelFields,
  CronSection,
  DevicesSection,
  EvolutionSection,
  ExecSection,
  LauncherSection,
  RuntimeSection,
} from "@/components/config/config-sections"
import {
  type CoreConfigForm,
  EMPTY_FORM,
  EMPTY_LAUNCHER_FORM,
  type LauncherForm,
  type TurnProfileForm,
  buildConfigPatch,
  buildFormFromConfig,
  buildLauncherConfigPatch,
} from "@/components/config/form-model"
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
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { showSaveSuccessOrRestartToast } from "@/lib/restart-required"
import { refreshGatewayState } from "@/store/gateway"

export function ConfigPage() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [form, setForm] = useState<CoreConfigForm>(EMPTY_FORM)
  const [baseline, setBaseline] = useState<CoreConfigForm>(EMPTY_FORM)
  const [launcherForm, setLauncherForm] =
    useState<LauncherForm>(EMPTY_LAUNCHER_FORM)
  const [launcherBaseline, setLauncherBaseline] =
    useState<LauncherForm>(EMPTY_LAUNCHER_FORM)
  const [autoStartEnabled, setAutoStartEnabled] = useState(false)
  const [autoStartBaseline, setAutoStartBaseline] = useState(false)
  const [saving, setSaving] = useState(false)
  const [showFactoryResetDialog, setShowFactoryResetDialog] = useState(false)

  const [baseRevision, setBaseRevision] = useState("")
  const lastAppliedDataRef = useRef<typeof data>(undefined)
  const configDirty = JSON.stringify(form) !== JSON.stringify(baseline)
  const { data, isLoading, error } = useQuery({
    queryKey: ["config", "editor"],
    queryFn: async () => {
      const controller = new AbortController()
      const timer = setTimeout(() => controller.abort(), 5000)
      try {
        return await readEditorConfig(controller.signal)
      } finally {
        clearTimeout(timer)
      }
    },
  })

  const { data: launcherConfig, isLoading: isLauncherLoading } = useQuery({
    queryKey: ["system", "launcher-config"],
    queryFn: getLauncherConfig,
  })

  const {
    data: modelsData,
    isLoading: isModelsLoading,
    error: modelsError,
  } = useQuery({
    queryKey: ["models"],
    queryFn: getModels,
    staleTime: 60_000,
  })

  const { data: versionInfo } = useQuery({
    queryKey: ["system", "version"],
    queryFn: getSystemVersionInfo,
    staleTime: 5 * 60 * 1000,
  })

  const {
    data: autoStartStatus,
    isLoading: isAutoStartLoading,
    error: autoStartError,
  } = useQuery({
    queryKey: ["system", "autostart"],
    queryFn: getAutoStartStatus,
  })

  useEffect(() => {
    if (!data || configDirty || data === lastAppliedDataRef.current) return
    lastAppliedDataRef.current = data
    if (data.etag === baseRevision) return
    const parsed = buildFormFromConfig(data.value)
    setBaseRevision(data.etag)
    setForm(parsed)
    setBaseline(parsed)
  }, [data, configDirty, baseRevision])

  useEffect(() => {
    if (!launcherConfig) return
    const parsed: LauncherForm = {
      port: String(launcherConfig.port),
      publicAccess: launcherConfig.public,
      allowedCIDRsText: (launcherConfig.allowed_cidrs ?? []).join("\n"),
      allowLocalhostBypass: launcherConfig.allow_localhost_bypass ?? true,
      trustedProxyCIDRsText: (launcherConfig.trusted_proxy_cidrs ?? []).join(
        "\n",
      ),
      dashboardPassword: "",
      dashboardPasswordConfirm: "",
    }
    setLauncherForm(parsed)
    setLauncherBaseline(parsed)
  }, [launcherConfig])

  useEffect(() => {
    if (!autoStartStatus) return
    setAutoStartEnabled(autoStartStatus.enabled)
    setAutoStartBaseline(autoStartStatus.enabled)
  }, [autoStartStatus])

  const primaryModelName = (modelsData?.default_model ?? "").trim()
  const models = modelsData?.models ?? []
  const namesFor = (purpose: "chat" | "vision" | "image_generation") =>
    models
      .filter((m) => m.enabled && m.eligible.includes(purpose))
      .map((m) => m.model_id)
  const allModelNames = namesFor("image_generation")
  const auxiliaryModelNames = namesFor("chat")
  const visionModelNames = namesFor("vision")
  const labels = Object.fromEntries(
    models.map((m) => [m.model_id, modelLabel(m)]),
  )

  useEffect(() => {
    if (isLoading || typeof window === "undefined") return
    const targetId = window.location.hash.replace(/^#/, "")
    if (!targetId) return
    document.getElementById(targetId)?.scrollIntoView({ behavior: "smooth" })
  }, [isLoading])

  const launcherSettingsDirty =
    launcherForm.port !== launcherBaseline.port ||
    launcherForm.publicAccess !== launcherBaseline.publicAccess ||
    launcherForm.allowedCIDRsText !== launcherBaseline.allowedCIDRsText ||
    launcherForm.allowLocalhostBypass !==
      launcherBaseline.allowLocalhostBypass ||
    launcherForm.trustedProxyCIDRsText !==
      launcherBaseline.trustedProxyCIDRsText
  const launcherPasswordDirty =
    launcherForm.dashboardPassword.trim() !== "" ||
    launcherForm.dashboardPasswordConfirm.trim() !== ""
  const launcherDirty = launcherSettingsDirty || launcherPasswordDirty
  const autoStartDirty = autoStartEnabled !== autoStartBaseline
  const isDirty = configDirty || launcherDirty || autoStartDirty

  const autoStartSupported = autoStartStatus?.supported !== false
  const autoStartHint = autoStartError
    ? t("pages.config.autostart_load_error")
    : !autoStartSupported
      ? t("pages.config.autostart_unsupported")
      : t("pages.config.autostart_hint")

  const updateField = <K extends keyof CoreConfigForm>(
    key: K,
    value: CoreConfigForm[K],
  ) => {
    setForm((prev) => ({ ...prev, [key]: value }))
  }

  const updateLauncherField = <K extends keyof LauncherForm>(
    key: K,
    value: LauncherForm[K],
  ) => {
    setLauncherForm((prev) => ({ ...prev, [key]: value }))
  }

  const handleTurnProfileFieldChange = <K extends keyof TurnProfileForm>(
    key: K,
    value: TurnProfileForm[K],
  ) => {
    updateField("turnProfile", { ...form.turnProfile, [key]: value })
  }

  const handleReset = () => {
    setForm(baseline)
    setLauncherForm(launcherBaseline)
    setAutoStartEnabled(autoStartBaseline)
    toast.info(t("pages.config.reset_success"))
  }

  const handleFactoryReset = async () => {
    try {
      const result = await resetAppConfig(baseRevision)
      if (result?.etag) {
        setBaseRevision(result.etag)
      }
      const fresh = await getAppConfig()
      const parsed = buildFormFromConfig(fresh)
      setForm(parsed)
      setBaseline(parsed)
      await queryClient.invalidateQueries({ queryKey: ["config"] })
      await refreshGatewayState()
      toast.success(t("pages.config.factory_reset_success"))
    } catch (err) {
      if (isSettingsConflict(err)) {
        toast.error(t("registry.conflict"))
        void queryClient.invalidateQueries({ queryKey: ["config"] })
        return
      }
      toast.error(
        err instanceof Error
          ? err.message
          : t("pages.config.factory_reset_error"),
      )
    } finally {
      setShowFactoryResetDialog(false)
    }
  }

  const handleSave = async () => {
    let configPatched = false
    let refreshedGateway = false
    try {
      setSaving(true)

      // Validate all dirty sections up front before mutating any config.
      const password = launcherForm.dashboardPassword.trim()
      const confirm = launcherForm.dashboardPasswordConfirm.trim()
      if (launcherPasswordDirty) {
        if (!password) {
          throw new Error(t("pages.config.dashboard_password_required"))
        }
        if (password !== confirm) {
          throw new Error(t("pages.config.dashboard_password_mismatch"))
        }
        if (Array.from(password).length < 8) {
          throw new Error(t("pages.config.dashboard_password_min_length"))
        }
      }

      const launcherSettingsPatch = launcherSettingsDirty
        ? buildLauncherConfigPatch(launcherForm)
        : null

      if (autoStartDirty && !autoStartSupported) {
        throw new Error(t("pages.config.autostart_unsupported"))
      }

      const configPatch = configDirty ? buildConfigPatch(form) : null

      if (configPatch) {
        const result = await patchAppConfig(configPatch, baseRevision)
        configPatched = true
        if (result?.etag) {
          setBaseRevision(result.etag)
        }
        setBaseline(form)
        queryClient.invalidateQueries({ queryKey: ["config"] })
      }

      if (launcherSettingsPatch) {
        const savedLauncherConfig = await updateLauncherConfig(
          launcherSettingsPatch,
        )
        const parsedLauncherBaseline: LauncherForm = {
          port: String(savedLauncherConfig.port),
          publicAccess: savedLauncherConfig.public,
          allowedCIDRsText: (savedLauncherConfig.allowed_cidrs ?? []).join(
            "\n",
          ),
          allowLocalhostBypass:
            savedLauncherConfig.allow_localhost_bypass ?? true,
          trustedProxyCIDRsText: (
            savedLauncherConfig.trusted_proxy_cidrs ?? []
          ).join("\n"),
          dashboardPassword: "",
          dashboardPasswordConfirm: "",
        }
        setLauncherBaseline(parsedLauncherBaseline)
        setLauncherForm({
          ...parsedLauncherBaseline,
          dashboardPassword: launcherForm.dashboardPassword,
          dashboardPasswordConfirm: launcherForm.dashboardPasswordConfirm,
        })
        queryClient.setQueryData(
          ["system", "launcher-config"],
          savedLauncherConfig,
        )
      }

      if (launcherPasswordDirty) {
        const result = await postLauncherDashboardSetup(password, confirm)
        if (!result.ok) {
          throw new Error(result.error)
        }

        setLauncherForm((prev) => ({
          ...prev,
          dashboardPassword: "",
          dashboardPasswordConfirm: "",
        }))
      }

      if (autoStartDirty) {
        const status = await updateAutoStartEnabled(autoStartEnabled)
        setAutoStartEnabled(status.enabled)
        setAutoStartBaseline(status.enabled)
        queryClient.setQueryData(["system", "autostart"], status)
      }

      const gateway = await refreshGatewayState({ force: true })
      refreshedGateway = true
      showSaveSuccessOrRestartToast(
        t,
        t("pages.config.save_success"),
        t("navigation.config"),
        gateway?.restartRequired === true,
      )
    } catch (err) {
      if (isSettingsConflict(err)) {
        toast.error(t("registry.conflict"))
        void queryClient.invalidateQueries({ queryKey: ["config"] })
        return
      }
      if (configPatched && !refreshedGateway) {
        await refreshGatewayState({ force: true }).catch(() => {})
      }
      toast.error(
        err instanceof Error ? err.message : t("pages.config.save_error"),
      )
    } finally {
      setSaving(false)
    }
  }

  const factoryResetButton = (
    <AlertDialog
      open={showFactoryResetDialog}
      onOpenChange={setShowFactoryResetDialog}
    >
      <AlertDialogTrigger asChild>
        <Button variant="destructive" disabled={saving}>
          {t("pages.config.factory_reset")}
        </Button>
      </AlertDialogTrigger>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>
            {t("pages.config.factory_reset_confirm_title")}
          </AlertDialogTitle>
          <AlertDialogDescription>
            {t("pages.config.factory_reset_confirm_desc")}
          </AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>{t("common.cancel")}</AlertDialogCancel>
          <AlertDialogAction onClick={handleFactoryReset}>
            {t("pages.config.factory_reset_confirm")}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )

  const actionButtons = (
    <div className="flex justify-end gap-2">
      {factoryResetButton}
      <Button
        variant="outline"
        onClick={handleReset}
        disabled={!isDirty || saving}
      >
        {t("common.reset")}
      </Button>
      <Button onClick={handleSave} disabled={!isDirty || saving}>
        <IconDeviceFloppy className="size-4" />
        {saving ? t("common.saving") : t("common.save")}
      </Button>
    </div>
  )

  return (
    <div className="flex h-full flex-col">
      <PageHeader
        title={t("navigation.config")}
        titleExtra={
          versionInfo && (
            <Badge
              variant="secondary"
              className="gap-1 font-mono text-[11px] font-normal opacity-80"
            >
              <IconTag className="size-3 opacity-70" />
              {versionInfo.version}
            </Badge>
          )
        }
        children={
          <Button variant="outline" asChild>
            <Link to="/config/raw">
              <IconCode className="size-4" />
              {t("pages.config.open_raw")}
            </Link>
          </Button>
        }
      />
      <div className="flex-1 overflow-auto p-3 lg:p-6">
        <div className="mx-auto w-full max-w-[1000px] space-y-6">
          {isLoading ? (
            <div className="text-muted-foreground py-6 text-sm">
              {t("labels.loading")}
            </div>
          ) : error ? (
            <div className="space-y-4">
              <div className="text-destructive py-6 text-sm">
                {t("pages.config.load_error")}
              </div>
              <div className="flex justify-end">{factoryResetButton}</div>
            </div>
          ) : (
            <div className="space-y-6">
              <LauncherSection
                launcherForm={launcherForm}
                onFieldChange={updateLauncherField}
                disabled={saving || isLauncherLoading}
              />

              <AgentDefaultsSection
                form={form}
                onFieldChange={updateField}
                onTurnProfileFieldChange={handleTurnProfileFieldChange}
              >
                <AuxiliaryModelFields
                  form={form}
                  onFieldChange={updateField}
                  modelNames={auxiliaryModelNames}
                  visionModelNames={visionModelNames}
                  labels={labels}
                  allModelNames={allModelNames}
                  primaryModelName={primaryModelName}
                  modelsLoading={isModelsLoading}
                  modelsError={Boolean(modelsError)}
                />
              </AgentDefaultsSection>

              <RuntimeSection form={form} onFieldChange={updateField} />

              <EvolutionSection form={form} onFieldChange={updateField} />

              <ExecSection form={form} onFieldChange={updateField} />

              <CronSection form={form} onFieldChange={updateField} />

              <DevicesSection
                form={form}
                onFieldChange={updateField}
                autoStartEnabled={autoStartEnabled}
                autoStartHint={autoStartHint}
                autoStartDisabled={
                  isAutoStartLoading ||
                  Boolean(autoStartError) ||
                  !autoStartSupported ||
                  saving
                }
                onAutoStartChange={setAutoStartEnabled}
              />

              {!isDirty && actionButtons}
            </div>
          )}
        </div>
      </div>
      {isDirty && (
        <div className="border-border/70 bg-background/95 supports-backdrop-filter:bg-background/80 shrink-0 border-t px-3 py-3 shadow-[0_-12px_30px_rgba(15,23,42,0.10)] backdrop-blur lg:px-6">
          <div className="mx-auto flex w-full max-w-[1000px] flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
            <div className="flex-1">
              <ConfigChangeNotice
                kind="save"
                title={t("common.saveChangesTitle")}
                description={t("pages.config.unsaved_changes")}
              />
            </div>
            {actionButtons}
          </div>
        </div>
      )}
    </div>
  )
}
