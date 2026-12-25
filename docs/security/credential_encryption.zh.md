---
lang: zh
description: "网关如何按供应商账号保存模型凭据。"
---
# 凭据加密

网关按 `provider_id` 读取 `.security.yml` 中的 `provider_secrets`。公开的 `config.json` 只包含账号、认证方式与模型元数据。

未设置口令时，网关将新提交的 API Key 和 OAuth 令牌以明文保存到 `.security.yml`（权限 `0600`）。已设置口令时，加密失败会阻止写入。

## 可选的加密配置

1. 在全新环境中用 `picoclaw onboard --enc` 配置本机密钥文件和口令。已有环境须保留正在使用的密钥文件。
2. 让运行网关的进程通过凭据提供程序或 `PICOCLAW_KEY_PASSPHRASE` 获取口令。密钥文件不在默认位置时配置 `PICOCLAW_SSH_KEY_PATH`。
3. 在设置页创建供应商账号并提交密钥或授权。
4. 需要由网关主机管理密钥文件时，按[账号绑定说明](security_configuration.md#models)填写受保护的本地引用。远端接口不接收文件路径。

旧模型配置与密钥不会导入。升级后请[重新配置账号](../guides/model-registry.zh.md)。

## 加密设计

### 密钥派生

加密使用 **HKDF-SHA256**，并以 SSH 私钥作为第二因子。

```
sshHash = SHA256(ssh_private_key_file_bytes)
ikm     = HMAC-SHA256(key=sshHash, message=passphrase)
aes_key = HKDF-SHA256(ikm, salt, info="picoclaw-credential-v1", 32 bytes)
```

### 加密

```
AES-256-GCM(key=aes_key, nonce=random[12], plaintext=api_key)
```

### 传输格式

```
enc://<base64( salt[16] + nonce[12] + ciphertext )>
```

| 字段 | 大小 | 描述 |
|------|------|------|
| `salt` | 16 字节 | 每次加密随机生成；输入 HKDF |
| `nonce` | 12 字节 | 每次加密随机生成；AES-GCM IV |
| `ciphertext` | 可变 | AES-256-GCM 密文 + 16 字节认证标签 |

GCM 认证标签会自动附加到密文之后。任何篡改都会导致解密失败并报错，而不是返回损坏的明文。

### 性能

| 操作 | 耗时 (ARM Cortex-A) |
|------|---------------------|
| 密钥派生 (HKDF) | < 1 ms |
| AES-256-GCM 解密 | < 1 ms |
| **启动总开销** | **每个密钥 < 2 ms** |

---

## 使用 SSH 密钥的双因子安全

当提供 SSH 私钥时，破解加密需要**同时具备**：

1. **密码短语** (`PICOCLAW_KEY_PASSPHRASE`)
2. **SSH 私钥文件**

这意味着仅泄露配置文件不足以恢复 API 密钥，即使密码短语较弱也是如此。SSH 密钥贡献 256 位熵（Ed25519），与密码短语强度无关。

### 威胁模型

| 攻击者拥有 | 能否解密？ |
|------------|-----------|
| 仅配置文件 | 否 — 需要密码短语 + SSH 密钥 |
| 仅 SSH 密钥 | 否 — 需要密码短语 |
| 仅密码短语 | 否 — 需要 SSH 密钥 |
| 配置文件 + SSH 密钥 + 密码短语 | 是 — 完全泄露 |

---

## 环境变量

| 变量 | 是否必需 | 描述 |
|------|----------|------|
| `PICOCLAW_KEY_PASSPHRASE` | 是（用于 `enc://`） | 用于密钥派生的密码短语 |
| `PICOCLAW_SSH_KEY_PATH` | 否 | SSH 私钥路径。如未设置，自动从 `~/.ssh/picoclaw_ed25519.key` 检测 |

### SSH 密钥自动检测

如果未设置 `PICOCLAW_SSH_KEY_PATH`，PicoClaw 会查找专用密钥：

```
~/.ssh/picoclaw_ed25519.key
```

此专用文件避免与用户现有的 SSH 密钥冲突。
运行 `picoclaw onboard` 可自动生成该密钥。

`os.UserHomeDir()` 用于跨平台主目录解析（在 Windows 上读取 `USERPROFILE`，在 Unix/macOS 上读取 `HOME`）。

> **注意：** SSH 密钥文件是凭据加密的必要条件。如果未找到密钥且未设置 `PICOCLAW_SSH_KEY_PATH`，加密/解密将失败。运行 `picoclaw onboard` 可自动生成密钥。
