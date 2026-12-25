# 供应商账号与模型配置

[English](model-registry.md) · [Gateway 接口](../reference/gateway-api.md#account-and-model-management)

**本版需要重新配置模型。** 请配套更新 Gateway、PicoBot、Web 管理端和 CLI。旧 `model_list`、模型密钥绑定、目录缓存和名称选择不会导入、转换或双写。已有聊天记录和无关通道配置保留。

## 第一次使用

1. 没有模型也能启动网关并进行配对。桌面端可启动本地网关，手机连接已有的网关。
2. 在 PicoBot「设置 → 模型供应商」或 Web「模型管理」中创建账号。显示名称可重复。地址应当从网关所在设备可达。可以先保存不含模型和凭据的账号。
3. 配置 API 密钥、OAuth 或明确支持的免认证方式。密钥按账号保存，管理员打开连接配置后，密钥默认隐藏。点击眼睛显示明文后可选中复制。删空某行并保存即可移除该密钥，关闭窗口则放弃修改。更换供应商、地址或认证方式需重新授权。同一连接切换协议会保留密钥和模型。
4. 获取目录，或按大小写输入完整上游 ID 手动添加。新增模型默认禁用。重复刷新保留启用状态、参数和选择，上游漏报的模型会标注并保留。
5. 打开模型详情查看自动发现的能力和来源。点击模型编辑窗口右上角的刷新图标可重新匹配。上游明确否定或网关缺少适配时，该用途不可选。完整输入模态只有 text 的模型不能用于图片理解。
6. 启用合格的对话模型后，点击「设为默认」。也可稍后在「模型配置」中选择。发送对话并重启后核对默认选择。
7. 要删除最后一个模型，先清空默认和其对话回退链，再按影响清单解除其他独立引用。取消删除不会写入配置。

在 PicoBot 的连接配置中选择供应商后，可选协议会按供应商显示。OpenAI 默认使用 OpenAI Compatible（`openai`，`/chat/completions`）。需要 `/responses` 时手动选择 OpenAI Responses（`openai-responses`）。官方地址和自定义地址遵循同一规则。Anthropic 原生接口请选择 Anthropic Messages（`anthropic-messages`）。OAuth 使用专用接口。

DeepSeek 等没有专属协议分组的供应商可选择 OpenAI Compatible（默认）、OpenAI Responses、Anthropic Messages 或 Google Gemini。列表展示 Gateway 提供的通用格式，需按上游实际支持情况选择。配置中的 `protocol` 保留供应商 ID，`chat_format` 单独保存对话格式。DeepSeek 官方默认地址在选择 Anthropic Messages 时使用 [DeepSeek 的 Anthropic 接口](https://api-docs.deepseek.com/guides/anthropic_api/)，自定义地址保持原值。

## 能力发现

添加模型或刷新供应商目录时，网关自动匹配能力。上游目录优先，外部目录补充缺失字段。网关不按模型名称预设用途。图片输入和图片生成分别判断，支持音频对话也不代表有独立的转写或语音合成接口。模型仍需启用、有可用凭据且网关具备对应适配器。

官方服务、中转服务和自定义地址都使用同一套发现逻辑。网关下载 [models.dev 公开目录](https://models.dev/api.json)，在本地按区分大小写的完整上游模型 ID 或目录明确提供的规范 ID 匹配，不上传账号、密钥或模型列表。进程内缓存有效期为 6 小时。网络失败或未命中时保留上次保存的结果。日常对话不访问公开目录。同一 ID 有多条记录时，优先采用目录标识的原始模型记录，再按精确 ID 和字段完整度选择。自定义别名不会按名称猜测。

运行 `picoclaw model info MODEL_ID` 可查看合并后的 `metadata`、分来源的 `metadata_by_source`、用途判定和生效参数。目录可能提供模型系列、版本日期、输入输出模态、上下文与输入输出 token 上限、思考开关、强度或预算、工具调用、结构化输出、附件、温度支持和每百万 token 基础价格。缺失的开关表示未知。

模型参数覆盖全局配置。运行时在已知上限内使用生效值，保留原始配置。模型的最大输出表示上限，未指定输出长度时沿用默认请求预算并按上限缩小。只有目录提供思考强度档位时，才按网关可传递的档位取交集。数值预算和开关单独展示。

已有模型也可运行 `picoclaw model discover MODEL_ID` 重新匹配。对于私有服务，运行 `picoclaw model refresh PROVIDER_ID` 获取上游元数据。管理员可在 PicoBot「模型能力」中补全未知能力或覆盖自动值。输入和输出分别保存为完整集合，对话模型应在两侧都选择文本。刷新供应商目录会保留自定义设置。单独刷新模型后，点击保存可用最新目录值替换自定义能力。能力修改不会新增网关传输适配器。

## 安全存储

新安装可在网关主机执行 `picoclaw onboard --enc` 初始化加密。已有其他配置在使用的密钥文件不要覆盖。通过网关凭据设施或 `PICOCLAW_KEY_PASSPHRASE` 提供相同口令。若不使用默认密钥文件，设置 `PICOCLAW_SSH_KEY_PATH`。不要把口令发给客户端。

受保护绑定在 `.security.yml` 的 `provider_secrets` 下以账号 ID 区分。网关管理员还可配置相对配置目录的 `file://` 引用。远程输入框不接受文件路径或密文。未设置口令时，网关将新提交的 API Key 和 OAuth 令牌以明文保存到 `.security.yml`（权限 `0600`）。已设置口令时，加密失败会阻止写入。OAuth 授权、刷新、退出也按独立账号处理。

## 配置与调用

- `model_registry.schema_version` 为 1。`providers` 和 `models` 可以是空数组。网关生成 `provider_id` 和 `model_id`。同一账号内按去除首尾空白后的 `upstream_id` 去重，原有路径与大小写保留。
- 对话默认、回退、标题、压缩、视觉、轻量路由、Agent、子 Agent、图片和视频工具、转写及语音合成都使用内部模型 ID。图片理解写 `agents.defaults.auxiliary.vision`，生图写 `tools.image_generate.model_name`。生图工具开关独立控制。
- 全局温度、最大输出和上下文窗口写 `model_registry.global_params`，单模型写 `params`。省略字段表示不改，清除覆盖传 `null`，温度 0 是显式值。有效最大输出不得大于上下文窗口。
- 实际请求才推进同账号的密钥轮换。列表、状态、测试和探测不消耗业务轮询。允许重试的错误先尝试同账号其他密钥，再按显式回退链选择。已发送的录音不会自动重复投递。
- 本地转写发生在网关。首次下载需管理员确认。自动模式在发出请求前优先评估云端，本地模式不转云，云端模式不转本地。`voice.model_name` 为空表示自动匹配，有值时只评估该账号下的模型。

命令示例与空配置见[模型注册表指南](model-registry.md#a-local-endpoint-from-the-cli)。先用 `picoclaw model` 查看内部 ID，再用 `picoclaw model enable MODEL_ID` 启用和 `picoclaw model MODEL_ID` 选为默认。`picoclaw model clear` 会清空默认和回退链。
