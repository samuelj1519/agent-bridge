# Agent Bridge Fleet Hub

Connects DeepSeek Harness to your local `agent-bridge daemon` (`http://127.0.0.1:4792`) so you can plan, dispatch, monitor, and approve parallel worker agents (`codex`, `grok`, `agy`) running inside `herdr-core`, `herdr`, or `rex`.

## Included capabilities

- **Zero-copy MCP setup**: Bundles `@deepseek-ai/dsh-mcp-client` (`streamable-http`, `toolCallTimeoutMs: 130000`) and reads `~/.agent-bridge/token` on the Host side.
- **L1 Header Status Pill**: Compact live indicator in the session header showing running workers and urgent alerts.
- **L2 Composer Urgent Alert Bar**: Surfaces `needs_approval`, `needs_input`, and `failed` cards right above the input box with `screen_hash` collision protection and inline replies.
- **L3 Fleet Dock (Right Sidebar)**: Attention-first parallel worker queue paired with a focused worker inspector (live progress, milestone timeline, direct steering input, cleaned terminal drawer, quick-start worker form, and one-click diagnosis handoff to the current conversation).
- **Custom Tool Cards**: Compact transcript views for `bridge_status`, `bridge_start`, `bridge_send`, `bridge_approve`, `bridge_inspect`, and `bridge_watch`.
- **Zero-Token Slash Commands**: `/fleet`, `/approve`, `/watch`, and `/handoff`.
- **Quiet-by-Default Background Sync**: Coalesced milestone summaries silently inject into the active session inbox (`quiet` mode, zero extra turns), with opt-in per-task barrier wakeup (`active` mode) guarded by cooldown and circuit breaker. Approvals always remain user-only.

## Prerequisites

Start the local daemon before using the plugin:

```sh
agent-bridge daemon
```
