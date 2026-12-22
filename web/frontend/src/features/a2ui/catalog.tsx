import {
  type ReactA2uiComponentProps,
  createComponentImplementation,
} from "@a2ui/react"
import {
  Catalog,
  type ComponentApi,
  copyLoadedDefinition,
} from "@a2ui/web_core/v1_0"
import type { FC } from "react"

import definition from "../../../../../pkg/a2ui/schema/custom.json"
import legacy from "../../../../../pkg/a2ui/schema/custom_v1.json"
import { BusinessView } from "./widgets"

// JSON-sourced schemas have no finite compile-time property type. Widen the
// factory boundary only; validation and binding stay entirely in the SDK.
export const implement = createComponentImplementation as unknown as (
  api: ComponentApi,
  view: FC<ReactA2uiComponentProps<Record<string, unknown>>>,
) => ComponentApi
function buildCatalog(schema: ReturnType<typeof Catalog.fromJson>) {
  return schema.withEntries(
    [...schema.components.values()].map((api) => {
      const entry = implement(api, ({ props, buildChild, context }) => (
        <BusinessView
          name={api.name}
          props={props}
          buildChild={buildChild}
          dispatch={(action) => context.dispatchAction(action)}
        />
      ))
      copyLoadedDefinition(api, entry)
      return entry
    }),
    [],
  )
}
export const customCatalog = buildCatalog(Catalog.fromJson(definition))
export const legacyCatalog = buildCatalog(Catalog.fromJson(legacy))
