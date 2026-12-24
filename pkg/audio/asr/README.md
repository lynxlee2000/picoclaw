# Speech recognition

Configure **PicoBot → Settings → Voice input**. Cloud accounts and local speech models both live on the Gateway. A phone connected to a remote Gateway sends its recording there, including in local mode.

| Mode | Behavior |
| --- | --- |
| `auto` | Use an eligible cloud transcriber if one exists. Otherwise use the Gateway's installed local model. A failed cloud request is never sent again automatically. |
| `local` | Use only the Gateway's local model. An administrator must explicitly approve the first download. |
| `cloud` | Use only the selected cloud account. When no eligible model is available the Gateway reports `asr_unavailable`. |

## Cloud model

Create an account and fetch its catalog or add the exact upstream ID. The Gateway supports Whisper-style endpoints, ElevenLabs `scribe_v1` and compatible audio-input chat adapters. A chat model needs separate transcription evidence. For an unknown capability an administrator can cite the provider's documentation. Enable the model before selecting it.

Set `voice.model_name` to the registered internal ID. An empty value selects the first eligible transcriber in registry order. An explicit ID never chooses a different cloud account. Missing credentials disqualify a key-based account. An explicitly keyless custom endpoint must also have an appropriate adapter.

## Local model

```json
{
  "voice": {
    "provider": "auto",
    "model_name": "",
    "local": {
      "model": "qwen3-asr-0.6b-q8",
      "device": "auto",
      "vad_enabled": true,
      "idle_timeout_seconds": 300
    }
  }
}
```

Use `auto`, `cpu` or `gpu` for the device. The idle timeout is an integer from 1 to 86400 seconds. Verify available devices and model readiness in the Gateway's audio status. Approval to download never starts recording in the background. Transcribed text stays in the composer for review.

[Account and model setup](../../../docs/guides/model-registry.md) · [Gateway API](../../../docs/reference/gateway-api.md)
