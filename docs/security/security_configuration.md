---
description: "PicoClaw supports separating sensitive data (API keys, tokens, secrets, passwords) from the main configuration by storing them in a .security.yml file."
---
# Security Configuration

## Overview

PicoClaw supports separating sensitive data (API keys, tokens, secrets, passwords) from the main configuration by storing them in a `.security.yml` file. This improves security by:

1. **Separation of concerns**: Configuration settings and secrets are in separate files
2. **Easier sharing**: The main config can be shared without exposing sensitive data
3. **Better version control**: `.security.yml` should be added to `.gitignore`
4. **Flexible deployment**: Different environments can use different security files

## File Structure

```
~/.picoclaw/
├── config.json          # Main configuration (review before sharing)
└── .security.yml         # Security data (never share)
```

## How it works

The Gateway stores model credentials by registered provider account ID. Channel and web tool credentials have their own sections. Keep the security file private and use the [credential guide](credential_encryption.md) for encrypted storage.

## Security Configuration Structure

### Complete Example: .security.yml

```yaml
# Replace PROVIDER_ID with the ID returned by the Gateway.
provider_secrets:
  PROVIDER_ID:
    api_keys:
      - "file://model-key"

# Channel Tokens
channels:
  telegram:
    token: "your-telegram-bot-token"
  feishu:
    app_secret: "your-feishu-app-secret"
    encrypt_key: "your-feishu-encrypt-key"
    verification_token: "your-feishu-verification-token"
  discord:
    token: "your-discord-bot-token"
  weixin:
    token: "your-weixin-token"
  qq:
    app_secret: "your-qq-app-secret"
  dingtalk:
    client_secret: "your-dingtalk-client-secret"
  slack:
    bot_token: "your-slack-bot-token"
    app_token: "your-slack-app-token"
  matrix:
    access_token: "your-matrix-access-token"
  line:
    channel_secret: "your-line-channel-secret"
    channel_access_token: "your-line-channel-access-token"
  onebot:
    access_token: "your-onebot-access-token"
  wecom:
    token: "your-wecom-token"
    encoding_aes_key: "your-wecom-encoding-aes-key"
  wecom_app:
    corp_secret: "your-wecom-app-corp-secret"
    token: "your-wecom-app-token"
    encoding_aes_key: "your-wecom-app-encoding-aes-key"
  wecom_aibot:
    secret: "your-wecom-aibot-secret"
    token: "your-wecom-aibot-token"
    encoding_aes_key: "your-wecom-aibot-encoding-aes-key"
  pico:
    token: "your-pico-token"
  irc:
    password: "your-irc-password"
    nickserv_password: "your-irc-nickserv-password"
    sasl_password: "your-irc-sasl-password"

# Channel Settings (nested format for channels that use settings block)
channel_list:
  mqtt:
    settings:
      username: "your-mqtt-username"
      password: "your-mqtt-password"

# Web Tool API Keys
web:
  brave:
    api_keys:
      - "BSAyour-brave-api-key-1"
      - "BSAyour-brave-api-key-2"  # Optional: Multiple keys for failover
  tavily:
    api_keys:
      - "tvly-your-tavily-api-key"  # Single key in array format
  perplexity:
    api_keys:
      - "pplx-your-perplexity-api-key"  # Single key in array format
  glm_search:
    api_key: "your-glm-search-api-key"  # GLMSearch uses single key format (not array)
  baidu_search:
    api_key: "your-baidu-search-api-key"

# Skills Registry Tokens
skills:
  github:
    token: "your-github-token"
  clawhub:
    auth_token: "your-clawhub-auth-token"
```

## Field mapping rules

### Models

Use `picoclaw model` to identify an account. The Gateway stores API keys as a group of literal keys, encrypted values or protected `file://` references under `provider_secrets.PROVIDER_ID.api_keys`. A file reference is resolved from the configuration directory. Remote clients can submit new key material but cannot ask the Gateway to open an arbitrary file. An OAuth grant has a separate account binding.

Use the [registry commands](../reference/cli.md#model) or the settings UI to add, replace or clear credentials. Give `.security.yml` and key files owner-only access. Recreate old provider accounts after upgrading. Names, positions and addresses cannot recover their bindings.

### Channels

Each channel maps its fields directly:

**In .security.yml:**
```yaml
channels:
  telegram:
    token: "value"
  feishu:
    app_secret: "value"
    encrypt_key: "value"
    verification_token: "value"
  discord:
    token: "value"
```

**Mapping:**
- `channels.telegram.token` → `config.channels.telegram.token`
- `channels.feishu.app_secret` → `config.channels.feishu.app_secret`
- etc.

Channels that use a `settings` block (e.g. MQTT) use the `channel_list` key instead:

```yaml
channel_list:
  mqtt:
    settings:
      username: "value"
      password: "value"
```

- `channel_list.mqtt.settings.username` → `config.channel_list.mqtt.settings.username`
- `channel_list.mqtt.settings.password` → `config.channel_list.mqtt.settings.password`

### Web Tools

**Brave, Tavily, Perplexity, Kagi, Keenable:**
```yaml
web:
  brave:
    api_keys:
      - "key-1"
      - "key-2"
  kagi:
    api_keys:
      - "your-kagi-api-key"
```
- Use `api_keys` (plural) array format

**GLMSearch:**
```yaml
web:
  glm_search:
    api_key: "single-key-here"
```
- Use `api_key` (singular) single string format

**BaiduSearch:**
```yaml
web:
  baidu_search:
    api_key: "your-key"
```
- Use `api_key` (singular) single string format

### Skills

**In .security.yml:**
```yaml
skills:
  github:
    token: "value"
  clawhub:
    auth_token: "value"
```

## API Key Formats

### Web Tools (Brave/Tavily/Perplexity/Kagi/Keenable) - Single key

```yaml
web:
  brave:
    api_keys:
      - "BSA-your-key"
  kagi:
    api_keys:
      - "your-kagi-api-key"
```

### Web Tools (Brave/Tavily/Perplexity/Kagi/Keenable) - Multiple keys

```yaml
web:
  brave:
    api_keys:
      - "BSA-key-1"
      - "BSA-key-2"
  kagi:
    api_keys:
      - "kagi-key-1"
      - "kagi-key-2"
```

### Web Tool (GLMSearch/BaiduSearch) - Single key only

```yaml
web:
  glm_search:
    api_key: "your-glm-key"  # Single string (NOT array)
  baidu_search:
    api_key: "your-baidu-key"  # Single string (NOT array)
```

## Environment variables

The following variables apply to their respective subsystems.

**For channels:**
```bash
export PICOCLAW_CHANNELS_TELEGRAM_TOKEN="token-from-env"
export PICOCLAW_CHANNELS_FEISHU_APP_SECRET="secret-from-env"
```

**For web tools:**
```bash
export PICOCLAW_TOOLS_WEB_BRAVE_API_KEY="key-from-env"
export PICOCLAW_TOOLS_WEB_BAIDU_API_KEY="baidu-key-from-env"
```

Environment variables have the highest priority and will override both `config.json` and `.security.yml` values.

The pattern is: `PICOCLAW_<SECTION>_<KEY>_<FIELD>` with underscores separating path segments and converted to uppercase.

## Security Best Practices

1. **Never commit `.security.yml`** to version control
2. **Add to .gitignore**: Ensure `.security.yml` is in your `.gitignore` file
3. **Set file permissions**: `chmod 600 ~/.picoclaw/.security.yml`
4. **Use different keys** for different environments (dev, staging, production)
5. **Rotate keys regularly** and update `.security.yml`
6. **Backup securely**: Encrypt backups containing `.security.yml`. Note that config migrations automatically create date-stamped backups (e.g., `config.json.20260330.bak` and `.security.yml.20260330.bak`)
7. **Review access**: Ensure only authorized users have read access to the file

## Troubleshooting

- If a key cannot be saved, check the Gateway process's access to the passphrase and its key file.
- If a model is unavailable, check account authentication, the enable switch and capability evidence. Verify the account ID before changing a key group.
- If an update conflicts with another writer, read the current version and review the changes before submitting again.

[Model registry](../guides/model-registry.md) · [Gateway API](../reference/gateway-api.md#account-and-model-management)
