import {
  IconArrowDown,
  IconArrowUp,
  IconCheck,
  IconChevronRight,
  IconDatabase,
  IconLoader2,
  IconPlus,
  IconRefresh,
  IconSettings,
  IconTrash,
  IconX,
} from "@tabler/icons-react"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import { useSetAtom } from "jotai"
import { useEffect, useRef, useState } from "react"
import { useTranslation } from "react-i18next"
import { toast } from "sonner"

import {
  type Account,
  type Impact,
  type ModelInfo,
  type Purpose,
  type Registry,
  RegistryError,
  eligibleModels,
  getRegistry,
  modelLabel,
  registryRequest,
  updateDefaultChain,
  writeRegistry,
} from "@/api/models"
import { PageHeader } from "@/components/page-header"
import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogTitle,
} from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Switch } from "@/components/ui/switch"
import { modelsRevisionAtom } from "@/store/models"

import { type Editor, RegistryEditor, selectStyle } from "./registry-editor"

type Question = {
  title: string
  description: string
  action?: () => void
  bindings?: Impact["references"]
  revision?: string
}
interface Flow {
  flow_id: string
  auth_url?: string
  verify_url?: string
  user_code?: string
  interval?: number
  status: string
  error?: string
}
const loadKey = ["provider-registry"]

export function ModelsPage({ credentials = false }: { credentials?: boolean }) {
  const { t } = useTranslation()
  const label = (key: string) => t("registry." + key)
  const cache = useQueryClient()
  const bump = useSetAtom(modelsRevisionAtom)
  const query = useQuery({
    queryKey: loadKey,
    queryFn: getRegistry,
    retry: false,
  })
  const data = query.data
  const [busy, setBusy] = useState(false)
  const [edit, setEdit] = useState<Editor | null>(null)
  const [question, ask] = useState<Question | null>(null)
  const [search, filter] = useState("")
  const [flow, setFlow] = useState<Flow | null>(null)
  const [polling, setPolling] = useState(false)

  const reload = async () => {
    bump((n) => n + 1)
    await Promise.all([
      cache.invalidateQueries({ queryKey: ["models"] }),
      cache.invalidateQueries({ queryKey: ["config"] }),
    ])
    return (await query.refetch({ throwOnError: true })).data
  }
  const report = async (error: unknown) => {
    if (error instanceof RegistryError) {
      if (error.status === 412 || error.status === 428) {
        setEdit(null)
        ask(null)
        toast.error(label("conflict"))
        await query.refetch()
        return
      }
      if (
        error.code === "capabilities_unknown" ||
        error.code === "capability_source_unavailable"
      ) {
        toast.error(
          label(
            error.code === "capabilities_unknown"
              ? "unknown"
              : "discoveryUnavailable",
          ),
        )
        return
      }
      if (error.paths.length) {
        toast.error(label("error"), { description: error.paths.join(" · ") })
        return
      }
    }
    toast.error(label("error"), {
      description: error instanceof RegistryError ? error.code : undefined,
    })
  }
  const run = async (
    fn: () => Promise<unknown>,
    changed = false,
    offer?: string,
  ) => {
    if (busy) return
    setBusy(true)
    try {
      const status = await fn()
      if (changed) {
        setEdit(null)
        const next = await reload()
        toast.success(label(status === "pending_start" ? "pending" : "saved"))
        if (offer && next && !next.default_model) {
          const m = eligibleModels(next.models, "chat").find(
            (item) => item.model_id === offer,
          )
          if (m)
            ask({
              title: label("offer"),
              description: modelLabel(m),
              action: () => void commitChain(next, offer, next.fallback_chain),
            })
        }
      }
    } catch (error) {
      await report(error)
    } finally {
      setBusy(false)
    }
  }
  const write = (path: string, method: string, body: unknown, offer?: string) =>
    run(() => writeRegistry(path, method, body, data?.etag ?? ""), true, offer)
  const commitChain = (current: Registry, primary: string, chain: string[]) =>
    run(() => updateDefaultChain(primary, chain, current.etag), true)
  const changeChain = (primary: string, chain: string[]) => {
    if (!data) return
    const commit = () => void commitChain(data, primary, chain)
    if (primary === "")
      ask({
        title: label("clear"),
        description: label("clearChain"),
        action: commit,
      })
    else commit()
  }
  const remove = (route: string, title: string) =>
    void run(async () => {
      const { value, etag } = await registryRequest<Impact>(route + "/impact")
      if (!data || etag !== data.etag)
        throw new RegistryError(412, "config_changed")
      if (value.references.length) {
        ask({
          title: label("refs"),
          description: title,
          bindings: value.references,
          revision: etag,
        })
      } else if (value.preview_id) {
        const endpoint =
          route + "?preview_id=" + encodeURIComponent(value.preview_id)
        ask({
          title: label("removeTitle"),
          description:
            title + "\n" + label("count") + " · " + value.model_count,
          action: () => void write(endpoint, "DELETE", undefined),
        })
      }
    })
  const probe = (route: string) =>
    void run(async () => {
      const { value } = await registryRequest<{
        success: boolean
        latency_ms: number
      }>(route, "POST")
      if (!value.success) throw new RegistryError(400, "probe_failed")
      toast.success(label("testOK") + " · " + value.latency_ms + " ms")
    })
  const oauth = (account: Account) => {
    if (account.configured) {
      ask({
        title: label("logout"),
        description: account.name,
        action: () =>
          void write("oauth/logout", "POST", {
            provider_id: account.provider_id,
          }),
      })
    } else if (account.protocol === "anthropic")
      setEdit({ kind: "login", account })
    else
      void run(async () => {
        const { value } = await registryRequest<Flow>(
          "oauth/login",
          "POST",
          {
            provider_id: account.provider_id,
            method: account.protocol === "openai" ? "device_code" : "browser",
          },
          data?.etag,
        )
        setFlow(value)
      })
  }
  const poll = () =>
    void run(async () => {
      if (!flow) return
      const { value } = await registryRequest<Flow>(
        "oauth/flows/" + encodeURIComponent(flow.flow_id) + "/poll",
        "POST",
      )
      if (value.status === "success") {
        setFlow(null)
        await reload()
        toast.success(label("saved"))
      } else if (value.status === "pending") setFlow(value)
      else {
        setFlow(null)
        throw new RegistryError(409, value.error || "authorization_failed")
      }
    })

  const oauthCallbacksRef = useRef({ reload, report, label })
  useEffect(() => {
    oauthCallbacksRef.current = { reload, report, label }
  })

  const activeFlowID = flow?.status === "pending" ? flow.flow_id : ""
  const activeFlowInterval = flow?.interval

  useEffect(() => {
    if (!activeFlowID) return
    const controller = new AbortController()
    let timer: ReturnType<typeof setTimeout> | undefined
    const toDelayMs = (seconds?: number) => Math.max(1, seconds ?? 2) * 1000

    const schedule = (ms: number) => {
      timer = setTimeout(() => {
        void tick()
      }, ms)
    }

    const tick = async () => {
      if (controller.signal.aborted) return
      setPolling(true)
      try {
        const { value } = await registryRequest<Flow>(
          "oauth/flows/" + encodeURIComponent(activeFlowID) + "/poll",
          "POST",
          undefined,
          undefined,
          controller.signal,
        )
        if (controller.signal.aborted) return
        if (value.status === "success") {
          setFlow(null)
          await oauthCallbacksRef.current.reload()
          if (!controller.signal.aborted) {
            toast.success(oauthCallbacksRef.current.label("saved"))
          }
        } else if (value.status === "pending") {
          setFlow(value)
          schedule(toDelayMs(value.interval ?? activeFlowInterval))
        } else {
          setFlow(null)
          await oauthCallbacksRef.current.report(
            new RegistryError(409, value.error || "authorization_failed"),
          )
        }
      } catch (error) {
        if (controller.signal.aborted) return
        setFlow(null)
        await oauthCallbacksRef.current.report(error)
      } finally {
        if (!controller.signal.aborted) {
          setPolling(false)
        }
      }
    }

    schedule(toDelayMs(activeFlowInterval))
    return () => {
      controller.abort()
      if (timer !== undefined) clearTimeout(timer)
      setPolling(false)
    }
  }, [activeFlowID, activeFlowInterval])

  const needle = search.trim().toLowerCase()
  const groups = (data?.accounts ?? [])
    .map((account) => {
      const all =
        data?.models.filter((m) => m.provider_id === account.provider_id) ?? []
      const match = [account.name, account.protocol, account.api_base]
        .join(" ")
        .toLowerCase()
        .includes(needle)
      return {
        account,
        models: match
          ? all
          : all.filter((m) => modelLabel(m).toLowerCase().includes(needle)),
        match,
      }
    })
    .filter((row) => row.match || row.models.length)
  const setImage = (id: string, enabled: boolean) =>
    void write("settings/config", "PATCH", {
      tools: { image_generate: { model_name: id, enabled } },
    })
  const authTarget = flow?.auth_url ?? flow?.verify_url
  return (
    <div className="flex h-full min-h-0 flex-col">
      <PageHeader title={label(credentials ? "credentials" : "title")}>
        <Button
          aria-label={label("retry")}
          variant="ghost"
          size="icon-sm"
          disabled={busy || query.isFetching}
          onClick={() => void query.refetch()}
        >
          <IconRefresh className={query.isFetching ? "animate-spin" : ""} />
        </Button>
        <Button
          size="sm"
          disabled={busy || !data}
          onClick={() => setEdit({ kind: "add" })}
        >
          <IconPlus />
          {label("add")}
        </Button>
      </PageHeader>
      <main className="min-h-0 flex-1 overflow-y-auto">
        <div className="mx-auto max-w-5xl space-y-6 px-4 pt-5 pb-16 sm:px-7">
          {(query.isPending || busy) && (
            <p role="status" className="text-muted-foreground text-sm">
              {busy ? label("apply") : t("labels.loading")}
            </p>
          )}
          {query.isError && (
            <p role="alert" className="text-destructive text-sm">
              {label("error")}{" "}
              <Button variant="outline" onClick={() => void query.refetch()}>
                {label("retry")}
              </Button>
            </p>
          )}
          {data && data.accounts.length === 0 && (
            <section className="flex flex-col items-center gap-3 rounded-2xl border border-dashed px-6 py-16 text-center">
              <IconDatabase className="text-muted-foreground size-8" />
              <h3 className="font-semibold">{label("setup")}</h3>
              <p className="text-muted-foreground max-w-md text-sm">
                {label("setupHint")}
              </p>
              <Button onClick={() => setEdit({ kind: "add" })}>
                <IconPlus />
                {label("add")}
              </Button>
            </section>
          )}
          {data && data.accounts.length > 0 && (
            <>
              {!credentials && (
                <section className="bg-card space-y-4 rounded-xl border p-5">
                  <div className="flex items-center justify-between gap-4">
                    <h3 className="font-semibold">{label("default")}</h3>
                    <Button
                      variant="outline"
                      size="sm"
                      disabled={busy}
                      onClick={() => setEdit({ kind: "global" })}
                    >
                      <IconSettings />
                      {label("global")}
                    </Button>
                  </div>
                  <ModelSelect
                    models={data.models}
                    value={data.default_model}
                    purpose="chat"
                    disabled={busy}
                    onChange={(id) => changeChain(id, data.fallback_chain)}
                  />
                  {data.default_model && (
                    <div className="space-y-2">
                      <p className="text-muted-foreground text-sm">
                        {label("fallbacks")}
                      </p>
                      {data.fallback_chain.map((id, i) => {
                        const m = data.models.find(
                          (item) => item.model_id === id,
                        )
                        const move = (step: number) => {
                          const next = [...data.fallback_chain]
                          next.splice(i, 1)
                          next.splice(i + step, 0, id)
                          changeChain(data.default_model, next)
                        }
                        return (
                          <div
                            key={id}
                            className="flex items-center gap-2 text-sm"
                          >
                            <span className="truncate">
                              {i + 1}. {m ? modelLabel(m) : label("invalid")}
                            </span>
                            <Button
                              variant="ghost"
                              size="icon-sm"
                              className="ml-auto"
                              aria-label={label("up")}
                              disabled={busy || i === 0}
                              onClick={() => move(-1)}
                            >
                              <IconArrowUp />
                            </Button>
                            <Button
                              variant="ghost"
                              size="icon-sm"
                              aria-label={label("down")}
                              disabled={
                                busy || i === data.fallback_chain.length - 1
                              }
                              onClick={() => move(1)}
                            >
                              <IconArrowDown />
                            </Button>
                            <Button
                              variant="ghost"
                              size="icon-sm"
                              aria-label={label("remove")}
                              disabled={busy}
                              onClick={() =>
                                changeChain(
                                  data.default_model,
                                  data.fallback_chain.filter((x) => x !== id),
                                )
                              }
                            >
                              <IconX />
                            </Button>
                          </div>
                        )
                      })}
                      <ModelSelect
                        models={data.models.filter(
                          (m) =>
                            m.model_id !== data.default_model &&
                            !data.fallback_chain.includes(m.model_id),
                        )}
                        value=""
                        purpose="chat"
                        empty={label("fallbackAdd")}
                        disabled={busy}
                        onChange={(id) => {
                          if (id)
                            changeChain(data.default_model, [
                              ...data.fallback_chain,
                              id,
                            ])
                        }}
                      />
                    </div>
                  )}
                  <div className="grid gap-4 border-t pt-4 sm:grid-cols-2">
                    <label className="grid min-w-0 gap-2 text-sm">
                      {label("vision")}
                      <ModelSelect
                        models={data.models}
                        purpose="vision"
                        value={data.vision}
                        disabled={busy}
                        onChange={(id) =>
                          void write("settings/config", "PATCH", {
                            agents: { defaults: { auxiliary: { vision: id } } },
                          })
                        }
                      />
                    </label>
                    <label className="grid min-w-0 gap-2 text-sm">
                      {label("image_generation")}
                      <ModelSelect
                        models={data.models}
                        purpose="image_generation"
                        value={data.image}
                        disabled={busy}
                        onChange={(id) => {
                          if (!id && data.generate)
                            ask({
                              title: label("clear"),
                              description: label("clearImage"),
                              action: () => setImage("", false),
                            })
                          else setImage(id, data.generate)
                        }}
                      />
                    </label>
                  </div>
                  <label className="flex items-center justify-between text-sm">
                    {label("imageTool")}
                    <Switch
                      checked={data.generate}
                      onCheckedChange={(value) => setImage(data.image, value)}
                      disabled={!data.image || busy}
                    />
                  </label>
                </section>
              )}
              <div className="flex flex-wrap items-center justify-between gap-3">
                <h3 className="font-semibold">
                  {label("accounts")}{" "}
                  <span className="text-muted-foreground ml-1 text-sm font-normal">
                    {data.accounts.length}
                  </span>
                </h3>
                <Input
                  type="search"
                  className="sm:max-w-72"
                  value={search}
                  onChange={(e) => filter(e.target.value)}
                  placeholder={label("search")}
                  aria-label={label("search")}
                />
              </div>
              {groups.map(({ account, models }) => {
                const route = "providers/" + account.provider_id
                return (
                  <section
                    key={account.provider_id}
                    className="bg-card divide-y overflow-hidden rounded-xl border"
                  >
                    <div className="flex flex-wrap items-center gap-4 p-4">
                      <div className="bg-muted text-muted-foreground grid size-10 place-items-center rounded-xl text-lg font-semibold">
                        {account.name.slice(0, 1).toUpperCase()}
                      </div>
                      <div className="min-w-0 flex-1">
                        <h4 className="flex flex-wrap items-center gap-2 font-medium">
                          <span className="truncate">{account.name}</span>
                          <span className="bg-muted rounded-md px-2 py-0.5 text-xs">
                            {account.protocol}
                          </span>
                        </h4>
                        <p
                          className="text-muted-foreground truncate text-xs"
                          title={account.api_base}
                        >
                          {account.api_base} · {account.provider_id.slice(-6)}
                        </p>
                        <p className="text-muted-foreground mt-1 text-xs">
                          {label(
                            account.configured ? "configured" : "notConfigured",
                          )}{" "}
                          · {account.enabled_count}/{account.model_count}{" "}
                          {label("enabled")}
                        </p>
                      </div>
                      <div className="flex flex-wrap items-center gap-1">
                        {account.auth_type === "oauth" && (
                          <Button
                            size="sm"
                            variant="outline"
                            disabled={busy}
                            onClick={() => oauth(account)}
                          >
                            {label(account.configured ? "logout" : "login")}
                          </Button>
                        )}
                        {account.can_fetch && (
                          <Button
                            size="sm"
                            variant="ghost"
                            disabled={busy}
                            onClick={() => probe(route + "/test")}
                          >
                            {label("test")}
                          </Button>
                        )}
                        <Button
                          size="sm"
                          variant="outline"
                          disabled={busy}
                          onClick={() =>
                            setEdit({ kind: "configure", account })
                          }
                        >
                          {label("configure")}
                        </Button>
                        {account.auth_type === "api_key" &&
                          account.configured && (
                            <Button
                              size="sm"
                              variant="ghost"
                              disabled={busy}
                              onClick={() =>
                                ask({
                                  title: label("clearKeys"),
                                  description: account.name,
                                  action: () =>
                                    void write(route, "PATCH", {
                                      key_action: "clear",
                                    }),
                                })
                              }
                            >
                              {label("clearKeys")}
                            </Button>
                          )}
                        <Button
                          size="icon-sm"
                          variant="ghost"
                          className="text-destructive"
                          aria-label={label("remove") + " " + account.name}
                          disabled={busy}
                          onClick={() => remove(route, account.name)}
                        >
                          <IconTrash />
                        </Button>
                      </div>
                    </div>
                    {!credentials && (
                      <>
                        <div className="flex flex-wrap items-center gap-2 px-4 py-3">
                          {account.can_fetch && (
                            <Button
                              size="sm"
                              variant="outline"
                              disabled={busy}
                              onClick={() =>
                                void write(
                                  route + "/refresh",
                                  "POST",
                                  undefined,
                                )
                              }
                            >
                              <IconRefresh />
                              {label("fetch")}
                            </Button>
                          )}
                          <Button
                            variant="ghost"
                            size="sm"
                            disabled={busy}
                            onClick={() => setEdit({ kind: "manual", account })}
                          >
                            <IconPlus />
                            {label("manual")}
                          </Button>
                          {!models.length && (
                            <span className="text-muted-foreground text-sm">
                              {label("empty")}
                            </span>
                          )}
                        </div>
                        {models.map((m) => {
                          const endpoint = "models/by-id/" + m.model_id
                          return (
                            <details
                              key={m.model_id}
                              className="group/row px-4"
                            >
                              <summary className="flex cursor-pointer list-none flex-wrap items-center gap-3 py-3">
                                <IconChevronRight className="text-muted-foreground size-4 group-open/row:rotate-90" />
                                <span className="min-w-0 flex-1">
                                  <span className="block truncate text-sm font-medium">
                                    {m.name || m.upstream_id}
                                  </span>
                                  <span className="text-muted-foreground block truncate font-mono text-xs">
                                    {m.upstream_id}
                                  </span>
                                </span>
                                {m.missing && (
                                  <span className="text-muted-foreground text-xs">
                                    {label("missing")}
                                  </span>
                                )}
                                {m.model_id === data.default_model && (
                                  <span className="text-primary inline-flex items-center gap-1 text-xs">
                                    <IconCheck className="size-4" />
                                    {label("default")}
                                  </span>
                                )}
                                <span className="text-muted-foreground text-xs">
                                  {!m.enabled
                                    ? label("disabled")
                                    : m.eligible.map(label).join(" · ") ||
                                      label("unknown")}
                                </span>
                                <Switch
                                  checked={m.enabled}
                                  aria-label={
                                    label("enabled") + " " + m.upstream_id
                                  }
                                  disabled={busy}
                                  onCheckedChange={(on) =>
                                    void write(
                                      endpoint,
                                      "PATCH",
                                      { enabled: on },
                                      on ? m.model_id : undefined,
                                    )
                                  }
                                />
                              </summary>
                              <div className="flex flex-wrap items-center gap-2 pb-4 sm:pl-7">
                                {m.eligible.includes("chat") &&
                                  m.model_id !== data.default_model && (
                                    <Button
                                      size="sm"
                                      disabled={busy}
                                      onClick={() =>
                                        changeChain(
                                          m.model_id,
                                          data.fallback_chain,
                                        )
                                      }
                                    >
                                      {label("selectDefault")}
                                    </Button>
                                  )}
                                <Button
                                  disabled={busy}
                                  variant="outline"
                                  size="sm"
                                  onClick={() =>
                                    setEdit({ kind: "purposes", model: m })
                                  }
                                >
                                  {label("purposes")}
                                </Button>
                                <Button
                                  disabled={busy}
                                  variant="outline"
                                  size="sm"
                                  onClick={() =>
                                    setEdit({ kind: "params", model: m })
                                  }
                                >
                                  {label("params")}
                                </Button>
                                {m.eligible.includes("chat") && (
                                  <Button
                                    disabled={busy}
                                    variant="ghost"
                                    size="sm"
                                    onClick={() =>
                                      ask({
                                        title: label("probe"),
                                        description: label("charge"),
                                        action: () => probe(endpoint + "/test"),
                                      })
                                    }
                                  >
                                    {label("probe")}
                                  </Button>
                                )}
                                <Button
                                  disabled={busy}
                                  variant="ghost"
                                  className="text-destructive ml-auto"
                                  size="icon-sm"
                                  aria-label={
                                    label("remove") + " " + m.upstream_id
                                  }
                                  onClick={() =>
                                    remove(endpoint, modelLabel(m))
                                  }
                                >
                                  <IconTrash />
                                </Button>
                              </div>
                            </details>
                          )
                        })}
                      </>
                    )}
                  </section>
                )
              })}
            </>
          )}
        </div>
      </main>
      {edit && data && (
        <RegistryEditor
          registry={data}
          edit={edit}
          busy={busy}
          close={() => setEdit(null)}
          apply={write}
        />
      )}
      <Dialog
        open={!!question}
        onOpenChange={(open) => {
          if (!open) ask(null)
        }}
      >
        <DialogContent>
          <DialogTitle>{question?.title}</DialogTitle>
          <DialogDescription className="break-all whitespace-pre-wrap">
            {question?.description}
          </DialogDescription>
          {question?.bindings && (
            <div className="grid max-h-[50vh] gap-3 overflow-y-auto">
              {question.bindings.map((ref) => {
                const selected = data?.models.find(
                  (m) => m.model_id === ref.model_id,
                )
                const name = selected ? modelLabel(selected) : ref.model_id
                const revision = question.revision
                return (
                  <div
                    key={ref.path}
                    className="flex flex-wrap items-center justify-between gap-3 border-t pt-3 text-sm"
                  >
                    <div className="min-w-0 flex-1 break-all">
                      <div>{name}</div>
                      <code className="text-muted-foreground text-xs">
                        {ref.path}
                      </code>
                    </div>
                    {ref.path.startsWith("sessions[") ? (
                      <span>{label("sessionInUse")}</span>
                    ) : (
                      <Button
                        variant="outline"
                        disabled={busy || !revision}
                        onClick={() =>
                          ask({
                            title: label("release"),
                            description: [
                              name,
                              ref.path,
                              label("releaseHint"),
                            ].join("\n"),
                            action: () =>
                              void run(
                                () =>
                                  writeRegistry(
                                    "models/by-id/" +
                                      encodeURIComponent(ref.model_id) +
                                      "/release",
                                    "POST",
                                    ref,
                                    revision ?? "",
                                  ),
                                true,
                              ),
                          })
                        }
                      >
                        {label("release")}
                      </Button>
                    )}
                  </div>
                )
              })}
            </div>
          )}
          <DialogFooter>
            <Button variant="outline" onClick={() => ask(null)}>
              {label("cancel")}
            </Button>
            {question?.action && (
              <Button
                disabled={busy}
                onClick={() => {
                  ask(null)
                  question?.action?.()
                }}
              >
                {question.title}
              </Button>
            )}
          </DialogFooter>
        </DialogContent>
      </Dialog>
      <Dialog
        open={!!flow}
        onOpenChange={(open) => {
          if (!open) setFlow(null)
        }}
      >
        <DialogContent>
          <DialogTitle>{label("login")}</DialogTitle>
          <DialogDescription
            className={flow?.user_code ? undefined : "sr-only"}
          >
            {flow?.user_code || label("oauthPending")}
          </DialogDescription>
          {flow?.status === "pending" && (
            <p
              role="status"
              className="text-muted-foreground flex items-center gap-2 text-sm"
            >
              <IconLoader2 className="size-4 animate-spin" />
              {label("oauthPending")}
            </p>
          )}
          {authTarget?.startsWith("https://") && (
            <a
              className="text-primary underline"
              href={authTarget}
              target="_blank"
              rel="noreferrer"
            >
              {label("openAuth")}
            </a>
          )}
          <Button onClick={poll} disabled={busy || polling}>
            {label("poll")}
          </Button>
        </DialogContent>
      </Dialog>
    </div>
  )
}

function ModelSelect({
  models,
  value,
  purpose,
  empty,
  disabled,
  onChange,
}: {
  models: ModelInfo[]
  value: string
  purpose: Purpose
  empty?: string
  disabled: boolean
  onChange: (id: string) => void
}) {
  const { t } = useTranslation()
  const choices = eligibleModels(models, purpose)
  return (
    <select
      aria-label={empty || t("registry." + purpose)}
      className={selectStyle}
      value={value}
      onChange={(e) => onChange(e.target.value)}
      disabled={disabled}
    >
      <option value="">{empty || t("registry.choose")}</option>
      {value && !choices.some((m) => m.model_id === value) && (
        <option disabled value={value}>
          {t("registry.invalid")}
        </option>
      )}
      {choices.map((m) => (
        <option key={m.model_id} value={m.model_id}>
          {modelLabel(m)}
        </option>
      ))}
    </select>
  )
}
