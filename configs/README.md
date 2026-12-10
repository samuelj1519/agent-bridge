# 用户 Agent 接入配置参考

三款首版用户 Agent 全部连接同一个本地常驻 `agent-bridge daemon` 的 Streamable HTTP MCP 端点（默认 `http://127.0.0.1:4792/mcp`），共享同一套任务与工作会话现场，随时可无缝切换。

> 首次启动 `agent-bridge daemon` 时会在 `~/.agent-bridge/token` 自动生成本地访问令牌（`0600` 权限）。将下方 `<BRIDGE_TOKEN>` 替换为该文件内容。

## 1. Antigravity（`agy` CLI / App）

```sh
agy mcp add agent-bridge \
  --transport http \
  --url http://127.0.0.1:4792/mcp \
  --header "Authorization: Bearer <BRIDGE_TOKEN>"
```

## 2. Codex（CLI / Desktop）

在 `~/.codex/config.toml` 中增加（或使用 `codex mcp add`）：

```toml
[mcp_servers.agent-bridge]
url = "http://127.0.0.1:4792/mcp"
bearer_token_env_var = "AGENT_BRIDGE_TOKEN"
```

## 3. DeepSeek Harness（`dsh`）

使用官方 `@deepseek-ai/dsh-mcp-client` 插件，在对应 profile 的 `cordis.yml` / `cordis.patch.yml` 中配置：

```yaml
- id: mcp-agent-bridge
  name: '@deepseek-ai/dsh-mcp-client'
  config:
    serverName: agent-bridge
    transport: http
    url: http://127.0.0.1:4792/mcp
    headers:
      Authorization: 'Bearer <BRIDGE_TOKEN>'
```

## 4. 配套通用引导 Skill（可选）

可将 [skills/agent-bridge/SKILL.md](../skills/agent-bridge/SKILL.md) 链接或安装到任意用户 Agent 的 skills 目录，引导模型以最省 Token 的方式使用 6 个 MCP 工具。
