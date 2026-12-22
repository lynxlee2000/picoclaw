# Schema provenance

The wire schemas, common types, catalog definition and renderer capabilities
come from [google/A2UI at e5b34f5](https://github.com/google/A2UI/tree/e5b34f59902b75d491eb3a9221aefa97351d8ab4/specification/v1_0/json).
The [Basic](https://github.com/google/A2UI/blob/e5b34f59902b75d491eb3a9221aefa97351d8ab4/catalogs/basic/v1/catalog.json)
and [MCP](https://github.com/google/A2UI/blob/e5b34f59902b75d491eb3a9221aefa97351d8ab4/catalogs/mcp/v1/catalog.json)
catalogs are saved as basic.json and mcp.json. See LICENSE for Apache-2.0.
Keep the upstream identifiers intact. Go resolves references to local embedded
documents. Component identifiers use Unicode XID ranges because RE2 lacks
those character classes.

PicoClaw owns custom.json. Both renderers use its catalog ID. Bump that ID
for incompatible property changes. A renderer must explicitly opt in to each
catalog it can render. Run the Go schema tests, the React integration tests
and the native gallery tests together after any change.

## PicoClaw catalog versions

The current catalog is [v2](custom.json). Keep [v1](custom_v1.json) frozen
for existing checkpoints and older clients. Both use A2UI 1.0. A client
advertising both versions receives v2 in agent guidance. Existing messages
keep their original catalog IDs, including archived HTML restrictions.

For each new component, provide a description, an example without the common
envelope, and a negative case in [custom_test.go](../custom_test.go). Use
the upstream dynamic types for scalar bindings. Put reusable structured
types in `$defs` and reference them locally so filtered catalog reads include
the transitive definitions. Keep the top-level envelope open for
`ComponentCommon`. The Gateway closes it after composing the two schemas.

The Gateway checks populated absolute field bindings on each checkpoint.
Relative template paths, function results and edits local to a renderer
depend on client state. Resource checks, graph expansion and SVG geometry
budgets remain runtime checks even for schema-valid inputs.
