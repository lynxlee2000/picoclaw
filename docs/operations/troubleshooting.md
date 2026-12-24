---
description: "Fixes for common PicoClaw problems: invalid model IDs, OpenRouter free-tier routing, channels that fail to connect, and how to read the logs."
---
# Troubleshooting

## Unknown model ID or missing chat default

Run `picoclaw model` to inspect the account, ID, enable switch and eligible uses. Recreate old accounts and selections using the [registry guide](../guides/model-registry.md). Keep the upstream ID intact, including path and case. Use the internal ID for default and fallback selections.

Verify account authorization. If new provider evidence rules out a capability, release or replace the affected selection. A manual declaration cannot override the denial.

## OpenCode Go returns 400 "Model is unavailable"

**Symptom:** A model entry sets `provider` explicitly and repeats the provider
name in `model`:

```json
{"provider": "opencode-go", "model": "opencode-go/glm-5.3-flash"}
```

OpenCode Go answers `400 Upstream request failed: Model is unavailable`.

**Cause:** OpenCode Go model IDs are flat. Repeating the provider name breaks
both PicoClaw's endpoint routing (the vendor prefix is used to pick the wire
protocol) and the upstream model lookup.

**Fix:** Use the bare model ID:

```json
{"provider": "opencode-go", "model": "glm-5.3-flash"}
```

Current builds drop a redundant `opencode-go/` prefix before routing, so the
prefixed form also works. The misleading upstream error remains possible for a
genuinely unknown model ID.
