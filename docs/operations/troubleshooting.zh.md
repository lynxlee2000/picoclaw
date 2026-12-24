---
lang: zh
title: "疑难解答"
description: "PicoClaw 常见故障排查：模型选择失效、OpenRouter 免费层路由、通道连接失败、日志定位与调试步骤。"
---
# 🐛 疑难解答

> 返回 [README](../project/README.zh.md)

## 模型 ID 无效或没有可用的默认模型

运行 `picoclaw model` 查看账号、模型 ID 和可用用途。旧模型配置需在[模型注册表](../guides/model-registry.zh.md)重新建立。上游 ID 保留大小写和路径，选择默认和回退时使用网关返回的内部 ID。

确认模型已启用、账号认证有效，并且对应的用途可用。目录明确否定的能力不能通过管理员声明开启。如目录刷新后选择失效，请解除或更换该项。

## OpenCode Go 返回 400 "Model is unavailable"

**症状：** 模型条目显式设置了 `provider`，但 `model` 中又重复了 provider 名称：

```json
{"provider": "opencode-go", "model": "opencode-go/glm-5.3-flash"}
```

OpenCode Go 返回 `400 Upstream request failed: Model is unavailable`。

**原因：** OpenCode Go 的模型 ID 是扁平命名。重复 provider 名称会同时破坏
PicoClaw 的端点路由（厂商前缀用于选择协议）和上游的模型查找。

**修复方法：** 使用裸模型 ID：

```json
{"provider": "opencode-go", "model": "glm-5.3-flash"}
```

当前版本会在路由前去掉多余的 `opencode-go/` 前缀，因此带前缀的写法也能工作。
如果模型 ID 确实不存在，仍会看到这条上游错误。
