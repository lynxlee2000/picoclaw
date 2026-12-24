# Text to speech

Register a provider account, then add a speech synthesis model. The Gateway evaluates the `tts` purpose independently from transcription and chat. Review the upstream evidence, or document the capability when it is unknown. Enable the model, then set `voice.tts_model_name` to its internal ID.

```json
{"voice":{"tts_model_name":"MODEL_ID"}}
```

An empty selection uses the first eligible speech synthesis model in registry order. An unavailable explicit ID does not switch accounts. When no eligible model is available the TTS tool remains unavailable. The Gateway selects credentials only from the bound account.

The OpenAI-compatible adapter calls the speech endpoint under the account's base URL. The MiMo adapter uses chat completions. Configure the base URL on the provider account, including a required version prefix. Changing the account endpoint requires fresh authorization.

[Registry setup](../../../docs/guides/model-registry.md) · [Speech input](../asr/README.md)
