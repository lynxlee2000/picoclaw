import { useState } from "react"
import type { FormEvent } from "react"
import { useTranslation } from "react-i18next"

import {
  type Account,
  type ModelInfo,
  type Registry,
  modelLabel,
  purposes,
} from "@/api/models"
import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"

export const selectStyle =
  "border-input bg-background focus-visible:ring-ring/40 h-9 w-full min-w-0 rounded-md border px-3 text-sm shadow-xs focus-visible:ring-2"
export type Editor =
  | { kind: "add" | "configure"; account?: Account }
  | { kind: "manual"; account: Account }
  | { kind: "global" }
  | { kind: "params" | "purposes"; model: ModelInfo }
  | { kind: "login"; account: Account }

interface Props {
  registry: Registry
  edit: Editor
  busy: boolean
  close: () => void
  apply: (route: string, method: string, body: unknown) => Promise<void>
}

export function RegistryEditor({ registry, edit, busy, close, apply }: Props) {
  const { t } = useTranslation()
  const label = (key: string) => t("registry." + key)
  const account = "account" in edit ? edit.account : undefined
  const model = "model" in edit ? edit.model : undefined
  const [protocol, setProtocol] = useState(account?.protocol ?? "openai")
  const [auth, setAuth] = useState<string>(account?.auth_type ?? "api_key")
  const [address, setAddress] = useState(account?.api_base ?? "")
  const option = registry.protocols.find((p) => p.id === protocol)
  const targetChanged =
    !!account &&
    (protocol !== account.protocol ||
      address !== account.api_base ||
      auth !== account.auth_type)
  const params = model?.params ?? registry.global
  const fields = model?.parameters ?? [
    "temperature",
    "max_tokens",
    "context_window",
  ]
  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (busy) return
    const form = event.currentTarget
    const data = new FormData(form)
    const get = (key: string) => String(data.get(key) ?? "").trim()
    const keys = data
      .getAll("key")
      .map((k) => String(k).trim())
      .filter(Boolean)
    form
      .querySelectorAll<HTMLInputElement>('input[type="password"]')
      .forEach((field) => {
        field.value = ""
      })
    switch (edit.kind) {
      case "add":
      case "configure": {
        const body = {
          name: get("name"),
          protocol,
          api_base: address.trim(),
          auth_type: auth,
          ...(keys.length ? { key_action: "replace", api_keys: keys } : {}),
        }
        void apply(
          account ? "providers/" + account.provider_id : "providers",
          account ? "PATCH" : "POST",
          body,
        )
        return
      }
      case "manual":
        void apply(
          "providers/" + edit.account.provider_id + "/models",
          "POST",
          { upstream_id: get("id"), name: get("name") },
        )
        return
      case "login":
        void apply("oauth/login", "POST", {
          provider_id: edit.account.provider_id,
          method: "token",
          token: get("token"),
        })
        return
      case "params":
      case "global": {
        const changes: Record<string, unknown> = {}
        for (const field of fields) {
          const value = get(field)
          changes[field] = !value
            ? null
            : field === "streaming"
              ? value === "true"
              : model?.parameter_rules[field]?.choices
                ? value
                : Number(value)
        }
        if (model)
          void apply("models/by-id/" + model.model_id, "PATCH", {
            params: changes,
          })
        else void apply("models/params", "PATCH", changes)
        return
      }
      case "purposes": {
        const declarations: Record<string, string> = {}
        for (const use of purposes) if (get(use)) declarations[use] = get(use)
        void apply(
          "models/by-id/" + edit.model.model_id + "/declarations",
          "PUT",
          { declarations },
        )
      }
    }
  }
  const [keyFields, setKeyFields] = useState(1)
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !busy) close()
      }}
    >
      <DialogContent className="max-h-[90svh] overflow-y-auto sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>{label(edit.kind)}</DialogTitle>
          <DialogDescription className="break-all">
            {model ? modelLabel(model) : (account?.name ?? label("setupHint"))}
          </DialogDescription>
        </DialogHeader>
        <form
          className="grid gap-4 [&_label]:grid [&_label]:gap-1.5 [&_label]:text-sm"
          onSubmit={submit}
        >
          {(edit.kind === "add" || edit.kind === "configure") && (
            <>
              <label>
                {label("name")}
                <Input
                  name="name"
                  defaultValue={account?.name}
                  maxLength={120}
                  required
                  autoComplete="off"
                />
              </label>
              <label>
                {label("protocol")}
                <select
                  className={selectStyle}
                  value={protocol}
                  onChange={(e) => {
                    const id = e.target.value
                    setProtocol(id)
                    setAddress("")
                    setAuth(
                      id === "antigravity"
                        ? "oauth"
                        : registry.protocols.find((p) => p.id === id)
                              ?.empty_api_key_allowed
                          ? "none"
                          : "api_key",
                    )
                  }}
                >
                  {registry.protocols.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.display_name || p.id}
                    </option>
                  ))}
                </select>
              </label>
              <label>
                {label("base")}
                <Input
                  type="url"
                  value={address}
                  onChange={(e) => setAddress(e.target.value)}
                  placeholder={option?.default_api_base}
                  autoComplete="off"
                />
              </label>
              <label>
                {label("auth")}
                <select
                  className={selectStyle}
                  value={auth}
                  onChange={(e) => setAuth(e.target.value)}
                >
                  {protocol !== "antigravity" && (
                    <option value="api_key">{label("keys")}</option>
                  )}
                  {protocol !== "antigravity" && (
                    <option value="none">{label("none")}</option>
                  )}
                  {["openai", "anthropic", "antigravity"].includes(
                    protocol,
                  ) && <option value="oauth">OAuth</option>}
                </select>
              </label>
              {auth === "api_key" && registry.secure_storage && (
                <div
                  key={JSON.stringify([protocol, address, auth])}
                  className="space-y-2"
                >
                  {Array.from({ length: keyFields }, (_, i) => (
                    <label key={i}>
                      {label("keys")} {i + 1}
                      <Input
                        type="password"
                        name="key"
                        autoComplete="new-password"
                      />
                    </label>
                  ))}
                  <Button
                    variant="outline"
                    size="sm"
                    type="button"
                    onClick={() => setKeyFields((n) => n + 1)}
                  >
                    + {label("keys")}
                  </Button>
                  <p className="text-muted-foreground text-xs">
                    {label("keyHint")}
                  </p>
                </div>
              )}
              {auth !== "none" && !registry.secure_storage && (
                <p className="text-muted-foreground text-sm">
                  {label("locked")}
                </p>
              )}
              {targetChanged && (
                <label className="text-destructive">
                  <span>
                    <input type="checkbox" required /> {label("changeTarget")}
                  </span>
                </label>
              )}
            </>
          )}
          {edit.kind === "manual" && (
            <>
              <label>
                {label("upstream")}
                <Input name="id" required autoComplete="off" />
              </label>
              <label>
                {label("name")}
                <Input name="name" autoComplete="off" />
              </label>
              <p className="text-muted-foreground text-sm">
                {label("newHint")}
              </p>
            </>
          )}
          {edit.kind === "login" && (
            <label>
              OAuth token
              <Input
                type="password"
                name="token"
                required
                autoComplete="new-password"
              />
            </label>
          )}
          {(edit.kind === "global" || edit.kind === "params") && (
            <>
              <p className="text-muted-foreground text-xs">
                {label("inherit")}
              </p>
              {fields.map((k) => (
                <label key={k}>
                  {labelField(k, label)}
                  {model?.parameter_rules[k]?.choices ? (
                    <select
                      name={k}
                      className={selectStyle}
                      defaultValue={String(params[k] ?? "")}
                    >
                      <option value="">{label("choose")}</option>
                      {model.parameter_rules[k].choices?.map((o) => (
                        <option key={o} value={o}>
                          {o}
                        </option>
                      ))}
                    </select>
                  ) : (
                    <Input
                      type="number"
                      step={k === "temperature" ? 0.01 : 1}
                      min={
                        model?.parameter_rules[k]?.minimum ??
                        (k === "temperature" ? 0 : 1)
                      }
                      max={
                        model?.parameter_rules[k]?.maximum ??
                        (k === "temperature" ? 2 : 2147483647)
                      }
                      name={k}
                      placeholder={String(
                        model ? (registry.global[k] ?? "") : "",
                      )}
                      defaultValue={String(params[k] ?? "")}
                    />
                  )}
                </label>
              ))}
            </>
          )}
          {edit.kind === "purposes" &&
            purposes.map((use) => {
              const a = edit.model.upstream_evidence?.[use],
                b = edit.model.gateway_evidence?.[use]
              const status =
                a === false || b === false
                  ? "denied"
                  : edit.model.problems[use] === "no_adapter"
                    ? "noAdapter"
                    : a || b
                      ? "supported"
                      : null
              return (
                <label key={use}>
                  <span className="flex items-center justify-between">
                    {label(use)}
                    {status && (
                      <span className="text-muted-foreground">
                        {label(status)}
                      </span>
                    )}
                  </span>
                  {!status && (
                    <Input
                      name={use}
                      placeholder={label("document")}
                      maxLength={1024}
                      defaultValue={edit.model.declarations?.[use]?.document}
                    />
                  )}
                </label>
              )
            })}
          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              onClick={close}
              disabled={busy}
            >
              {label("cancel")}
            </Button>
            <Button disabled={busy} type="submit">
              {busy ? label("apply") : label("save")}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

function labelField(k: string, label: (k: string) => string) {
  return ["temperature", "max_tokens", "context_window"].includes(k)
    ? label(k)
    : k
}
