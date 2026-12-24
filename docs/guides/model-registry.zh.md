# 供应商账号与模型配置

[English](model-registry.md) · [Gateway 接口](../reference/gateway-api.md#account-and-model-management)

**本版需要重新配置模型。** 请配套更新 Gateway、PicoBot、Web 管理端和 CLI。旧 `model_list`、模型密钥绑定、目录缓存和名称选择不会导入、转换或双写。已有聊天记录和无关通道配置保留。

## 第一次使用

1. 没有模型也能启动网关并进行配对。桌面端可启动本地网关，手机连接已有的网关。
2. 在 PicoBot「设置 → 模型供应商」或 Web「模型管理」中创建账号。显示名称可重复。地址应当从网关所在设备可达。可以先保存不含模型和凭据的账号。
3. 配置 API 密钥、OAuth 或明确支持的免认证方式。密钥按账号保存，输入框留空保留旧值。替换时提交整组，清除需要明确操作。改地址或协议需重新授权。
4. 获取目录，或按大小写输入完整上游 ID 手动添加。新增模型默认禁用。重复刷新保留启用状态、参数和选择，上游漏报的模型会标注并保留。
5. 若上游和网关都没有某一用途的证据，管理员可以根据供应商文档填写依据。上游明确否定或网关缺少适配时，该用途不可选。完整输入模态只有 text 的模型不能用于图片理解。
6. 启用合格的对话模型后，点击「设为默认」。也可稍后在「模型配置」中选择。发送对话并重启后核对默认选择。
7. 要删除最后一个模型，先清空默认和其对话回退链，再按影响清单解除其他独立引用。取消删除不会写入配置。

## 安全存储

新安装可在网关主机执行 `picoclaw onboard --enc` 初始化加密。已有其他配置在使用的密钥文件不要覆盖。通过网关凭据设施或 `PICOCLAW_KEY_PASSPHRASE` 提供相同口令。若不使用默认密钥文件，设置 `PICOCLAW_SSH_KEY_PATH`。不要把口令发给客户端。

受保护绑定在 `.security.yml` 的 `provider_secrets` 下以账号 ID 区分。网关管理员还可配置相对配置目录的 `file://` 引用。远程输入框不接受文件路径或密文。缺少安全存储条件时允许创建空账号，拒绝写入新凭据。OAuth 授权、刷新、退出也按独立账号处理。

## 配置与调用

- `model_registry.schema_version` 为 1。`providers` 和 `models` 可以是空数组。网关生成 `provider_id` 和 `model_id`。同一账号内按去除首尾空白后的 `upstream_id` 去重，原有路径与大小写保留。
- 对话默认、回退、标题、压缩、视觉、轻量路由、Agent、子 Agent、图片和视频工具、转写及语音合成都使用内部模型 ID。图片理解写 `agents.defaults.auxiliary.vision`，生图写 `tools.image_generate.model_name`。生图工具开关独立控制。
- 全局温度、最大输出和上下文窗口写 `model_registry.global_params`，单模型写 `params`。省略字段表示不改，清除覆盖传 `null`，温度 0 是显式值。有效最大输出不得大于上下文窗口。
- 实际请求才推进同账号的密钥轮换。列表、状态、测试和探测不消耗业务轮询。允许重试的错误先尝试同账号其他密钥，再按显式回退链选择。已发送的录音不会自动重复投递。
- 本地转写发生在网关。首次下载需管理员确认。自动模式在发出请求前优先评估云端，本地模式不转云，云端模式不转本地。`voice.model_name` 为空表示自动匹配，有值时只评估该账号下的模型。

命令示例与空配置见[模型注册表指南](model-registry.md#a-local-endpoint-from-the-cli)。先用 `picoclaw model` 查看内部 ID，再用 `picoclaw model enable MODEL_ID` 启用和 `picoclaw model MODEL_ID` 选为默认。`picoclaw model clear` 会清空默认和回退链。
