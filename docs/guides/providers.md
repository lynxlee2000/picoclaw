---
description: "Configure PicoClaw model providers: OpenAI-compatible endpoints, Anthropic, Gemini, local models, routing, and per-task model choice."
title: "Providers & Model Configuration"
---
# 🔌 Providers & Model Configuration

> Back to [Guides](./)

### Providers

> **Start with [the registry guide](model-registry.md).** Recreate accounts, grants, models and selections for this release. The table lists service websites. Use the protocol choices returned by your Gateway to see which accounts you can create.

| Provider     | Purpose                                 | Get API Key                                                  |
| ------------ | --------------------------------------- | ------------------------------------------------------------ |
| `gemini`     | LLM (Gemini direct)                     | [aistudio.google.com](https://aistudio.google.com)           |
| `zhipu`      | LLM (Zhipu direct)                      | [bigmodel.cn](https://bigmodel.cn)                           |
| `zai`        | LLM (Z.AI Coding Plan)                | [z.ai](https://z.ai/manage-apikey/apikey-list)           |
| `volcengine` | LLM(Volcengine direct)                  | [volcengine.com](https://www.volcengine.com/activity/codingplan?utm_campaign=PicoClaw&utm_content=PicoClaw&utm_medium=devrel&utm_source=OWO&utm_term=PicoClaw)                 |
| `openrouter` | LLM (recommended, access to all models) | [openrouter.ai](https://openrouter.ai)                       |
| `anthropic`  | LLM (Claude direct)                     | [console.anthropic.com](https://console.anthropic.com)       |
| `openai`     | LLM (GPT direct)                        | [platform.openai.com](https://platform.openai.com)           |
| `venice`     | LLM (Venice AI direct)                  | [venice.ai](https://venice.ai)                               |
| `nearai`     | LLM (NEAR AI Cloud TEE inference)       | [near.ai](https://near.ai)                                   |
| `deepseek`   | LLM (DeepSeek direct)                   | [platform.deepseek.com](https://platform.deepseek.com)       |
| `qwen`       | LLM (Qwen direct)                       | [dashscope.console.aliyun.com](https://dashscope.console.aliyun.com) |
| `groq`       | LLM + **Voice transcription** (Whisper) | [console.groq.com](https://console.groq.com)                 |
| `cerebras`   | LLM (Cerebras direct)                   | [cerebras.ai](https://cerebras.ai)                           |
| `vivgrid`    | LLM (Vivgrid direct)                    | [vivgrid.com](https://vivgrid.com)                           |
| `nvidia`     | LLM (NVIDIA NIM)                        | [build.nvidia.com](https://build.nvidia.com)                 |
| `moonshot`   | LLM (Kimi/Moonshot direct)              | [platform.moonshot.cn](https://platform.moonshot.cn)         |
| `minimax`    | LLM (Minimax direct)                    | [platform.minimaxi.com](https://platform.minimaxi.com)      |
| `avian`      | LLM (Avian direct)                      | [avian.io](https://avian.io)                                 |
| `mistral`    | LLM (Mistral direct)                    | [console.mistral.ai](https://console.mistral.ai)            |
| `longcat`    | LLM (Longcat direct)                    | [longcat.ai](https://longcat.ai)                             |
| `modelscope` | LLM (ModelScope direct)                 | [modelscope.cn](https://modelscope.cn)                       |
| `mimo`       | LLM (Xiaomi MiMo direct)                | [platform.xiaomimimo.com](https://platform.xiaomimimo.com)   |

### Model configuration

Use **Providers** to create an account. Fetch the catalog or add exact upstream model IDs, enable eligible entries, and choose the default separately. Names can repeat across accounts. Use the server-generated model IDs everywhere a model is selected.

#### Voice transcription

Select an eligible internal ID in `voice.model_name`. Leave it empty for automatic selection. The Gateway evaluates the actual transcription adapter and account, including credentials. A pinned choice never silently changes to a different cloud account. [Dictation settings](configuration.md#picobot-dictation)

#### Voice synthesis

Choose a separate eligible model ID in `voice.tts_model_name`. Speech synthesis and transcription are independent uses.

#### Automatic model failover

Set the primary with `agents.defaults.model_name` and order backup IDs in `model_fallbacks`. Use `agents.defaults.auxiliary.vision` for image input. Configure the image generation tool separately. Removing or disabling a model requires clearing every explicit reference first.

#### Tool schema compatibility

On supported adapters, set `params.tool_schema_transform` to `simple` to simplify tool schemas. Clear the override to use the adapter default. The model view lists supported parameter names and their allowed values in `parameter_rules`.

#### Parameters and credentials

Configure sampling in `model_registry.global_params` and override individual values in a model's `params`. Clear an override to inherit again. Credentials are bound to account IDs on the Gateway. [Storage and CLI guide](model-registry.md#credentials) · [HTTP contract](../reference/gateway-api.md#account-and-model-management)

## 📝 API Key Comparison

| Service          | Pricing                  | Use Case                              |
| ---------------- | ------------------------ | ------------------------------------- |
| **OpenRouter**   | Free: 200K tokens/month  | Multiple models (Claude, GPT-4, etc.) |
| **Volcengine CodingPlan** | ¥9.9/first month | Best for Chinese users, multiple SOTA models (Doubao, DeepSeek, etc.) |
| **Zhipu**        | Free: 200K tokens/month  | Suitable for Chinese users                |
| **Brave Search** | $5/1000 queries          | Web search functionality              |
| **SearXNG**      | Free (self-hosted)       | Privacy-focused metasearch (70+ engines) |
| **Groq**         | Free tier available      | Fast inference (Llama, Mixtral)       |
| **Cerebras**     | Free tier available      | Fast inference (Llama, Qwen, etc.)    |
| **LongCat**      | Free: up to 5M tokens/day | Fast inference                       |
| **ModelScope**   | Free: 2000 requests/day  | Inference (Qwen, GLM, DeepSeek, etc.) |

---

<div align="center">
  <img src="https://raw.githubusercontent.com/afjcjsbx/picoclaw/main/assets/logo.jpg" alt="PicoClaw Meme" width="512">
</div>
