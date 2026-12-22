# Web surface host

Run `pnpm install --frozen-lockfile` and `pnpm dev` here. Open
[/a2ui.html?demo](http://localhost:5173/a2ui.html?demo) on the Vite development
server to exercise the renderer without a model. The development sample
loads the official MCP Apps client inside the sandbox. Change the name and
submit to inspect the emitted action. Increment the counter to check that
the A2UI metric updates. Its app has no tool permissions. The sample is
excluded from the production build.

## Rendering and trust boundaries

- The Gateway sends a replacement AG-UI activity per surface. The Web client
  keeps the activity in its journal row. CopilotKit's public activity hook
  mounts [the host](src/features/a2ui/surface.tsx) for `a2ui-surface`.
- The host creates an official A2UI 1.0 message processor, scopes its lifetime
  to the session and revision, and renders the resulting model with
  `@a2ui/react`. Basic components and functions come from the versioned Basic
  Catalog. [Business components](src/features/a2ui/widgets.tsx) use the
  [shared JSON catalog](../../pkg/a2ui/schema/custom.json) and the official
  binder. A failed render displays an error. It cannot switch protocols.
- The MCP catalog's `McpApp` hosts trusted server resources. Its SDK checks
  allowed tools and synchronizes declared paths. The Gateway authorizes the
  operation again. Requests resolve by session and request ID and abort on
  disposal, disconnect or timeout. The host forwards model context changes
  only for apps with a declared model-context binding.
- The separate `Html` component uses the SDK's static sandbox proxy without
  an app bridge. Generated scripts run in an opaque-origin inner iframe with
  a restrictive additional CSP. The launcher permits same-origin framing
  only for the proxy document. Serve both `a2ui-sandbox/sandbox.html` and
  `a2ui-sandbox/sandbox.js` alongside the compiled assets.

## Earlier revisions

The version selector browses up to four archived checkpoints, newest first.
Read-only views omit MCP transports and URL launchers and never mount archived
HTML. Source and export use the selected checkpoint's A2UI message array as
plain JSON. The download excludes session routing, other revisions and transient form edits.
Like the source view it may contain live application data. Treat it as private.

## Dependency notes

The pinned A2UI 0.19.0 core and MCP catalog 0.3.1 inspect Zod 3 schema
descriptors in their generic binder. Their package-scoped Zod overrides
and the React 0.17.2 declaration patch keep those descriptors consistent.
The host uses Zod 4. The sandbox 0.1.1 patch sends only the embedding origin
as the proxy iframe's referrer. The launcher's default no-referrer policy
otherwise prevents the official proxy from authenticating its parent.
Recheck both patches when updating the SDKs.

Run `pnpm test` for component, action, frame isolation, reconnect and history
tests. Run `pnpm test:ag-ui` for real local Gateway traces, then `pnpm build`
for TypeScript and production assets. Use `pnpm build:backend` to refresh
the launcher embed before building the Go executable.
