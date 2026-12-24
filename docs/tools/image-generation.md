---
description: "Generate images with an eligible model in the current chat."
---
# Image generation

Use the [registry](../guides/model-registry.md) to configure a model with the `image_generation` purpose. The Gateway implements image generation for OpenAI, Gemini and OpenRouter. Image input and image generation are independent capabilities.

Choose the provider account and model under **Settings → Models** and enable the image tool. To make the equivalent configuration change, replace `MODEL_ID` with the internal ID from the registry.

```json
{"tools":{"image_generate":{"enabled":true,"model_name":"MODEL_ID"}}}
```

The Gateway resolves credentials from the selected account. To clear this selection, disable the image tool in the same edit or beforehand.

The tool accepts a prompt and an optional `aspect_ratio` (`square`, `landscape`, or `portrait`) for OpenAI and Gemini. OpenRouter receives only the model and prompt, so it uses the model's default image shape. The tool generates one image per call. Downloads are limited by `agents.defaults.max_media_size` (20 MB by default).
