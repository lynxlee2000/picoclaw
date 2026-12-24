---
lang: zh
title: "提供商与模型配置"
description: "如果你想看 agent 分发和轻量模型路由的完整示例，请看 路由使用指南。该设计同时支持多 Agent 场景，提供灵活的 Provider 选择：."
---
# 🔌 提供商与模型配置

> 返回 [README](../project/README.zh.md)

### 提供商 (Providers)

> **请先阅读[供应商账号与模型配置](model-registry.zh.md)。** 当前版本需要重新创建账号、模型、授权和各项选择。下表提供服务商入口，实际可创建的协议以网关返回的列表为准。

| 提供商               | 用途                         | 获取 API Key                                                         |
| -------------------- | ---------------------------- | -------------------------------------------------------------------- |
| `gemini`             | LLM (Gemini 直连)            | [aistudio.google.com](https://aistudio.google.com)                   |
| `zhipu`              | LLM (智谱直连)               | [bigmodel.cn](https://bigmodel.cn)                                   |
| `volcengine`         | LLM (火山引擎直连)           | [volcengine.com](https://www.volcengine.com/activity/codingplan?utm_campaign=PicoClaw&utm_content=PicoClaw&utm_medium=devrel&utm_source=OWO&utm_term=PicoClaw) |
| `openrouter`         | LLM (推荐，可访问所有模型)   | [openrouter.ai](https://openrouter.ai)                               |
| `anthropic`          | LLM (Claude 直连)            | [console.anthropic.com](https://console.anthropic.com)               |
| `openai`             | LLM (GPT 直连)               | [platform.openai.com](https://platform.openai.com)                   |
| `venice`             | LLM (Venice AI 直连)         | [venice.ai](https://venice.ai)                                       |
| `deepseek`           | LLM (DeepSeek 直连)          | [platform.deepseek.com](https://platform.deepseek.com)               |
| `qwen`               | LLM (通义千问)               | [dashscope.console.aliyun.com](https://dashscope.console.aliyun.com) |
| `groq`               | LLM + **语音转录** (Whisper) | [console.groq.com](https://console.groq.com)                         |
| `cerebras`           | LLM (Cerebras 直连)          | [cerebras.ai](https://cerebras.ai)                                   |
| `vivgrid`            | LLM (Vivgrid 直连)           | [vivgrid.com](https://vivgrid.com)                                   |
| `moonshot`           | LLM (Kimi/Moonshot 直连)     | [platform.moonshot.cn](https://platform.moonshot.cn)                 |
| `minimax`            | LLM (Minimax 直连)           | [platform.minimaxi.com](https://platform.minimaxi.com)              |
| `avian`              | LLM (Avian 直连)             | [avian.io](https://avian.io)                                         |
| `mistral`            | LLM (Mistral 直连)           | [console.mistral.ai](https://console.mistral.ai)                    |
| `longcat`            | LLM (Longcat 直连)           | [longcat.ai](https://longcat.ai)                                     |
| `modelscope`         | LLM (ModelScope 直连)        | [modelscope.cn](https://modelscope.cn)                               |
| `mimo`               | LLM (小米 MiMo 直连)         | [platform.xiaomimimo.com](https://platform.xiaomimimo.com)           |

### 模型配置

在「模型供应商」中配置一个账号，获取目录或手动添加模型，再启用并选择用途。同一服务可以有多个账号。账号名与上游模型名均可重复，业务选择使用网关生成的模型 ID。新建模型不自动成为默认项。

#### 语音转录

在「语音输入」选择自动、本地或云端。指定云端模型时使用具有转写能力的内部 ID。语音转文字和语音合成分别配置。详见[转写说明](../../pkg/audio/asr/README.zh.md)。

#### 对话、图片与语音

使用 `agents.defaults.model_name` 和有序的 `model_fallbacks` 选择对话链。`agents.defaults.auxiliary.vision` 处理读图，生图工具和 `voice.model_name`、`voice.tts_model_name` 各自独立。配置了转写目标后不会自动切换到另一个云账号。详见[网关接口](../reference/gateway-api.md#account-and-model-management)。

#### 模型参数与密钥

全局参数在 `model_registry.global_params` 中配置。单模型 `params` 优先，清除覆盖后恢复继承。密钥和 OAuth 绑定保存在网关，UI 仅显示是否配置。请按[安全存储说明](model-registry.zh.md#安全存储)准备网关凭据环境。

## 📝 API Key 对比

| 服务 | 价格 | 适用场景 |
| --- | --- | --- |
| **OpenRouter** | 免费: 200K tokens/月 | 多模型聚合 (Claude, GPT-4 等) |
| **火山引擎 CodingPlan** | ¥9.9/首月 | 最适合国内用户，多种 SOTA 模型（豆包、DeepSeek 等） |
| **智谱 (Zhipu)** | 免费: 200K tokens/月 | 适合中国用户 |
| **Brave Search** | $5/1000 次查询 | 网络搜索功能 |
| **SearXNG** | 免费（自建） | 隐私优先的元搜索引擎（70+ 搜索引擎） |
| **Groq** | 免费额度可用 | 极速推理 (Llama, Mixtral) |
| **Cerebras** | 免费额度可用 | 极速推理 (Llama, Qwen 等) |
| **LongCat** | 免费: 最多 5M tokens/天 | 极速推理 |
| **ModelScope (魔搭)** | 免费: 2000 次请求/天 | 推理 (Qwen, GLM, DeepSeek 等) |
