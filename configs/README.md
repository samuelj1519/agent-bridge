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

### 方式 A（推荐）：一键安装原生交互插件 Bundle

本仓库内置 [plugins/dsh-agent-bridge](../plugins/dsh-agent-bridge/) 插件包，安装后自动完成：
- 连接本地 Streamable HTTP MCP（自动读取 `~/.agent-bridge/token`，无需手工抄令牌，`toolCallTimeoutMs: 130000`）；
- 顶栏实时状态胶囊（L1）+ 输入框正上方急件审批/回复条（L2）+ 右侧 Fleet Dock 主从工作台（L3）+ 定制工具卡片 + 零 Token 斜杠命令（`/fleet` `/approve` `/watch` `/handoff`）+ 默认静默进度同步（`quiet`）与按 Task 可切换的自动汇合（`active`）。

在 DeepSeek Harness 中通过 **Plugins → Add plugin** 选择本仓库下的 `plugins/dsh-agent-bridge` 目录，或使用 CLI：

```sh
dsh plugin --profile web add /path/to/agent-bridge/plugins/dsh-agent-bridge
```

### 方式 B：仅接入官方 MCP 客户端（纯工具模式）

如果只需要纯 MCP 工具，可在对应 profile 的 `cordis.yml` / `cordis.patch.yml` 中配置官方 `@deepseek-ai/dsh-mcp-client`（注意 `dsh 0.2.2-rc.5` 要求 `transport: streamable-http`，且 `toolCallTimeoutMs` 建议设为 `130000` 以覆盖 `bridge_watch` 最大 120s 等待）：

```yaml
- id: mcp-agent-bridge
  name: '@deepseek-ai/dsh-mcp-client'
  config:
    serverName: agent-bridge
    transport: streamable-http
    url: http://127.0.0.1:4792/mcp
    toolCallTimeoutMs: 130000
    headers:
      Authorization: !!js >-
        `Bearer ${process.getBuiltinModule('node:fs').readFileSync(process.getBuiltinModule('node:path').join(process.getBuiltinModule('node:os').homedir(), '.agent-bridge', 'token'), 'utf8').trim()}`
```

## 4. 配套通用引导 Skill（可选）

可将 [skills/agent-bridge/SKILL.md](../skills/agent-bridge/SKILL.md) 链接或安装到任意用户 Agent 的 skills 目录，引导模型以最省 Token 的方式使用 6 个 MCP 工具。

## 5. 一键打开本地 Web HUD 与 macOS 开机常驻（可选）

- 免复制令牌直接打开 Web HUD：

```sh
agent-bridge hud
```

- 如需在 macOS 登录时自动常驻运行 Daemon，可参考 [com.agent-bridge.daemon.plist](com.agent-bridge.daemon.plist)，将其中二进制路径替换为你本机安装位置后复制到 `~/Library/LaunchAgents/` 并用 `launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/com.agent-bridge.daemon.plist` 加载。
