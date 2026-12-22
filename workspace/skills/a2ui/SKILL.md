---
name: a2ui
description: Create or update an interactive form, chart, comparison or MCP application when render_a2ui is available.
---

# Interactive surfaces

Use the tools exposed for the current conversation. If no renderer is available,
provide the answer in the conversation and state which interactions need a capable client.
Use read_a2ui_catalog with an advertised catalogId to inspect component properties.
Use the Basic catalog by default. Specify @catalogId on an extended component.
Do not invent a catalog or a tool.

## Collect input

Call render_a2ui with an array of A2UI 1.0 messages and a concise text summary.
Give every component an identifier and reference children by ID. Use a new
surfaceId per independent task. The following argument creates a form.

```json
{
  "text": "Choose a destination",
  "messages": [{
    "version": "1.0",
    "createSurface": {
      "surfaceId": "trip",
      "catalogId": "https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json",
      "dataModel": {"city": "Paris"},
      "components": [
        {"id":"root","component":"Column","children":["city","send"]},
        {"id":"city","component":"TextField","label":"City","value":{"@path":"/city"}},
        {"id":"send","component":"Button","child":"caption","action":{"event":{"name":"choose","context":{"city":{"@path":"/city"}}}}},
        {"id":"caption","component":"Text","text":"Choose"}
      ]
    }
  }]
}
```

Use @checks with Basic catalog validation functions for interactive validation.
Treat event values as user input. Validate submitted data before performing
business operations. An event never grants tool permissions.

## Update an existing surface

Use updateDataModel with surfaceId, path and value. Null deletes the value.
Use updateComponents with the complete replacements for changed components.
Retain stable component IDs. Send deleteSurface when the user dismisses the task.
The Gateway owns revisions. Never copy credentials or private form values into summaries.

## Charts and apps

Choose the custom catalog for Chart, Table, Diff and other specialized views.
For a large view, read the custom catalog in small groups with the optional
`components` argument, for example `["Code","Graphic"]`. Check each example
and its required fields. Code takes `code`. Graphic needs a four-number
`viewBox` string and an `elements` array whose shapes use `tag` (such as
`{"tag":"rect","width":30,"height":20}`). If validation fails, inspect
the named component and correct its fields before submitting again.
Bind data with @path. Use native controls and declared functions for simple changes.
Use a registered MCP tool for an application resource. When it returns a surfaceId,
keep the app component intact and place siblings beside it in the root Column.
Share non-sensitive values through /shared. Do not generate server capabilities,
authorize tool names, or overwrite /input, /result or /context.
Use the isolated Html component for generated standalone content without host access.
