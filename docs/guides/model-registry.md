# Model registry

[中文说明](model-registry.zh.md) · [Gateway HTTP API](../reference/gateway-api.md#account-and-model-management)

**Breaking configuration change.** Use a matching Gateway, PicoBot, CLI and Web launcher. Recreate provider accounts, credentials, models and selections after updating. The Gateway never imports `model_list`, the old provider/key map, address-indexed catalogs or old model aliases. Existing chat history and unrelated channel settings do not supply active bindings.

## First conversation

1. Start the Gateway with an empty registry. Pair a device as usual or let PicoBot on the desktop connect to its local Gateway. You can use settings without a chat model.
2. Open **Settings → Providers** in PicoBot or **Models** in the launcher. Add an account with a display name, protocol and API base. Use the address reachable from the Gateway. An account can be empty.
3. Configure authentication on that account. For keyless endpoints choose **No authentication** only if supported. For OAuth, create an OAuth account first and sign in to that account.
4. Fetch the catalog or add the exact upstream model ID manually. New models start disabled. Fetching again preserves selections, overrides and the enable switch. A missing result is flagged and kept.
5. Review capabilities. For an unknown use, an administrator can cite the provider's documentation. An explicit negative or a missing adapter blocks selection. Enable the model and choose **Set as default**. You can decline this step without losing the model.
6. Send a message, then restart the Gateway to check the saved selection. To return to an empty setup, clear the default and its fallback chain, then release any other references shown by the deletion preview.

## Credentials

For a fresh encrypted installation, run `picoclaw onboard --enc` on the Gateway host. Do not replace an existing key file used by other settings. Make the same passphrase available to the Gateway process through its credential provider or `PICOCLAW_KEY_PASSPHRASE`. Configure `PICOCLAW_SSH_KEY_PATH` if the key is not in its default location. Keep these values out of client configuration and command history.

If the Gateway cannot encrypt a new credential, it rejects the write. The account can still be created without credentials. Stored bindings are kept under `provider_secrets` in `.security.yml`, keyed by provider ID. The host may provision a protected `file://` reference relative to the configuration directory. Remote key inputs accept key material only. The UI never returns a stored key. Blank input retains the current group. Replace the whole group or explicitly clear it. A change of protocol or address requires separate authorization.

## A local endpoint from the CLI

Use an upstream ID actually served by your endpoint. In the commands below replace `MODEL_ID` with the internal ID printed by `model add`, and supply the relevant document reference when the catalog has no capability information.

```sh
picoclaw model add --api-base http://127.0.0.1:8000/v1 --no-auth --model organization/model --name local
picoclaw model
picoclaw model declare MODEL_ID chat 'Provider manual, chat inputs and outputs'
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
