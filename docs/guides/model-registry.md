# Model registry

[中文说明](model-registry.zh.md) · [Gateway HTTP API](../reference/gateway-api.md#account-and-model-management)

**Breaking configuration change.** Use a matching Gateway, PicoBot, CLI and Web launcher. Recreate provider accounts, credentials, models and selections after updating. The Gateway never imports `model_list`, the old provider/key map, address-indexed catalogs or old model aliases. Existing chat history and unrelated channel settings do not supply active bindings.

PicoBot groups request formats by provider. OpenAI defaults to OpenAI Compatible (`openai`, `/chat/completions`) for both official and custom addresses. Select OpenAI Responses (`openai-responses`) explicitly for `/responses`. Select Anthropic Messages (`anthropic-messages`) for the native Anthropic API. OAuth uses dedicated adapters.

For providers without a dedicated protocol family, such as DeepSeek, PicoBot offers OpenAI Compatible (default), OpenAI Responses, Anthropic Messages and Google Gemini. Choose a format supported by your endpoint. The account keeps its provider ID in `protocol` and stores the selection in `chat_format`. Choosing Anthropic Messages on the default DeepSeek connection uses [DeepSeek’s Anthropic endpoint](https://api-docs.deepseek.com/guides/anthropic_api/). Custom base URLs are preserved.

## First conversation

1. Start the Gateway with an empty registry. Pair a device as usual or let PicoBot on the desktop connect to its local Gateway. You can use settings without a chat model.
2. Open **Settings → Providers** in PicoBot or **Models** in the launcher. Add an account with a display name, protocol and API base. Use the address reachable from the Gateway. An account can be empty.
3. Configure authentication on that account. For keyless endpoints choose **No authentication** only if supported. For OAuth, create an OAuth account first and sign in to that account.
4. Fetch the catalog or add the exact upstream model ID manually. New models start disabled. Fetching again preserves selections, overrides and the enable switch. A missing result is flagged and kept.
5. Review the capabilities and their sources. Use the refresh icon in the model editor header to match an existing model again. An explicit negative or a missing adapter blocks selection. Enable the model and choose **Set as default**. You can decline this step without losing the model.
6. Send a message, then restart the Gateway to check the saved selection. To return to an empty setup, clear the default and its fallback chain, then release any other references shown by the deletion preview.

## Capability discovery

Adding a model or refreshing a provider automatically matches capabilities. Provider metadata takes priority. External catalogs fill gaps. The Gateway does not assign purposes by model name. Image input and generation are independent. Multimodal audio alone does not establish support for dedicated speech endpoints.

For all endpoints, including proxies and custom addresses, the Gateway downloads the [public models.dev catalog](https://models.dev/api.json) and matches the exact, case-sensitive model ID or an explicit canonical ID locally. It sends no account details, credentials or model list. The in-memory cache lasts six hours. Missing entries and network failures preserve saved evidence. Chat requests never fetch the catalog. Duplicate IDs prefer the canonical record, then the exact ID and more complete metadata. Display names and arbitrary suffixes are never used for matching.

Run `picoclaw model info MODEL_ID` to inspect merged `metadata`, individual `metadata_by_source` records, capability decisions and effective parameters. Catalogs can report the family, dates, input and output modalities, token limits, reasoning modes, tool calling, structured output, attachments, temperature support and base pricing per million tokens. Absent flags mean unknown.

Model overrides take priority over global settings. Known limits cap effective values while preserving saved preferences. The maximum output is a ceiling on the usual request budget. Effort choices are restricted to the intersection of supported levels. Toggles and numeric reasoning budgets are displayed separately.

Run `picoclaw model discover MODEL_ID` to match an existing model again. Admins can fill gaps or override discovered fields under **Capabilities** in PicoBot. Inputs and outputs are complete sets. Select text on both sides for chat. Provider refresh preserves edits. Refresh a single model and save to replace custom capabilities with catalog values. Overrides do not add transport support.

## Credentials

For a fresh encrypted installation, run `picoclaw onboard --enc` on the Gateway host. Do not replace an existing key file used by other settings. Make the same passphrase available to the Gateway process through its credential provider or `PICOCLAW_KEY_PASSPHRASE`. Configure `PICOCLAW_SSH_KEY_PATH` if the key is not in its default location. Keep these values out of client configuration and command history.

Without a passphrase, the Gateway saves new API keys and OAuth tokens in plaintext in `.security.yml` (mode `0600`). With a passphrase, encryption failures block the write. Stored bindings are kept under `provider_secrets` in `.security.yml`, keyed by provider ID. The host may provision a protected `file://` reference relative to the configuration directory. Remote key inputs accept key material only. PicoBot loads the selected account’s keys for authenticated administrators into masked password fields. Toggle the eye to select and copy plaintext. Erase a field and save to remove that key. Closing discards changes. Changing provider, address or authentication requires separate authorization. Switching formats on the same connection keeps keys and models.

## A local endpoint from the CLI

Use a local endpoint that advertises chat support in its model catalog. Replace `MODEL_ID` and `PROVIDER_ID` with the internal IDs printed by `model add`.

```sh
picoclaw model add --api-base http://127.0.0.1:8000/v1 --no-auth --model organization/model --name local
picoclaw model
picoclaw model refresh PROVIDER_ID
picoclaw model enable MODEL_ID
picoclaw model MODEL_ID
picoclaw status
```

To add a key-based account, provide `PICOCLAW_MODEL_API_KEY` through a private environment and omit `--no-auth`. To work with multiple accounts for one service, run `picoclaw model provider NAME PROTOCOL --auth oauth`, then `picoclaw auth login --provider PROVIDER_ID`. Use `picoclaw model add --provider-id PROVIDER_ID --model UPSTREAM_ID` to add a model to that account. `picoclaw auth logout --provider PROVIDER_ID` affects only that account. `picoclaw model clear` clears the default chat model and its ordered fallback list.

## Storage and routing

The following fragment is sufficient for a new model domain. The top-level configuration schema remains version 3.

```json
{
  "version": 3,
  "model_registry": {
    "schema_version": 1,
    "providers": [],
    "models": [],
    "global_params": {}
  },
  "agents": { "defaults": { "model_name": "", "model_fallbacks": [] } }
}
```

- The Gateway generates immutable `provider_id` and `model_id` values. Each upstream ID is unique within its account after trimming whitespace. Uppercase letters and slashes are preserved. A label or protocol does not identify an account.
- `agents.defaults.model_name`, `model_fallbacks`, `auxiliary.title`, `auxiliary.compaction`, `auxiliary.vision`, `image_model_fallbacks`, `routing.light_model`, Agent and subagent model fields, image and video tools, `voice.model_name` and `voice.tts_model_name` refer to internal IDs. Image input and image generation are independent.
- Set `temperature`, `max_tokens` and `context_window` under `model_registry.global_params`. An enabled model inherits these values unless its `params` overrides them. The API uses null to remove an override. Temperature zero is explicit. A model's effective maximum output must fit inside its context window.
- Account keys rotate when a business request starts. Listing, testing and checking status do not advance that cursor. A permitted failure can try another key before a configured model fallback. A cloud recording is never resubmitted automatically.
- An explicitly denied or unavailable selection remains visible for repair. Resolve it by clearing or replacing that use. Unrelated changes remain possible.
