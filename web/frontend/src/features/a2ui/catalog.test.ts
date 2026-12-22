import { expect, it } from "vitest"

import definition from "../../../../../pkg/a2ui/schema/custom.json"
import { customCatalog, legacyCatalog } from "./catalog"
import { customID, legacyCustomID } from "./protocol"

it("loads both catalog generations", () => {
  expect(customCatalog.id).toBe(customID)
  expect(legacyCatalog.id).toBe(legacyCustomID)
  expect(customCatalog.components.size).toBe(39)
})

for (const [name, entry] of Object.entries(definition.components)) {
  it(`accepts the published ${name} example in the Web SDK`, () => {
    const api = customCatalog.components.get(name)!
    for (const { component, ...props } of entry.examples) {
      expect(component).toBe(name)
      const parsed = api.schema.safeParse(props)
      expect(parsed.success, JSON.stringify(parsed)).toBe(true)
    }
  })
}
