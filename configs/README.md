# 用户 Agent 接入配置参考

三款首版用户 Agent 全部连接同一个本地常驻 `agent-bridge daemon` 的 Streamable HTTP MCP 端点（默认 `http://127.0.0.1:4792/mcp`），共享同一套任务与工作会话现场，随时可无缝切换。

> 首次启动 `agent-bridge daemon` 时会在 `~/.agent-bridge/token` 自动生成本地访问令牌（`0600` 权限）。将下方 `<BRIDGE_TOKEN>` 替换为该文件内容。

## 1. Antigravity（`agy` CLI / App）

> 注意：`agy mcp add` 要求选项写在 `<name>` 之前。

```sh
agy mcp add -H "Authorization: Bearer $(cat ~/.agent-bridge/token)" agent-bridge http://127.0.0.1:4792/mcp
```

## 2. Codex（CLI / Desktop）

命令行一键添加（启动 Codex 前导出环境变量 `AGENT_BRIDGE_TOKEN`）：

```sh
export AGENT_BRIDGE_TOKEN="$(cat ~/.agent-bridge/token)"
codex mcp add agent-bridge --url http://127.0.0.1:4792/mcp --bearer-token-env-var AGENT_BRIDGE_TOKEN
```

或直接在 `~/.codex/config.toml` 中配置：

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

## 5. 一键打开本地 Web HUD 与 macOS 开机常驻（可选）

- 免复制令牌直接打开 Web HUD：

```sh
agent-bridge hud
```

- 如需在 macOS 登录时自动常驻运行 Daemon，可参考 [com.agent-bridge.daemon.plist](com.agent-bridge.daemon.plist)，将其中二进制路径替换为你本机安装位置后复制到 `~/Library/LaunchAgents/` 并用 `launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/com.agent-bridge.daemon.plist` 加载。
