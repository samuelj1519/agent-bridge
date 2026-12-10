# 分阶段实施计划

原则：**用真实仓库、真实管理器、真实三款用户 Agent 早跑通、早自用**；绝不为虚构剧本堆砌仪式。预计完整首版代码量控制在 **2,500–3,500 行 Go** 以内。

| 阶段 | 目标与交付物 | 真实场景验收标准 |
| :--- | :--- | :--- |
| **M0：核心骨架与 `herdr-core` 闭环** | 1. 引入官方 `go-sdk` 与纯 Go SQLite 驱动（先征得用户确认）<br>2. 实现 `internal/store`（3 张表 SQLite WAL）<br>3. 实现 `internal/manager/herdrcore`（基于实测 0.1.20 OpenRPC：`hello`/`terminal.*`/`events.subscribe`）<br>4. 实现 `internal/worker`（ANSI 清洗 + `codex`/`grok`/`agy` 启动 Profile）<br>5. 实现 `internal/mcpserver`（Streamable HTTP + `bridge_status`/`start`/`send`/`inspect`/`watch`）与 `agent-bridge daemon` | 零手写配置文件启动 `agent-bridge daemon`，自动发现本机 `herdr-core`；在 **Antigravity** 中用自然语言发起 1 个真实 `codex` 任务，通过 `bridge_watch` 毫秒级收到状态变化并读回清洗后的结果 |
| **M1：三用户端换端 + 审批/失败高 UX 闭环** | 1. 实现 `bridge_approve`（`screen_hash` 校验 + 失败降级原生 `attach_cmd`）<br>2. 补充审批框/报错栈提取规则 + 可选 `POST /hooks/event` 轻量 Hook 回调<br>3. 接通 **Antigravity**、**Codex**、**DeepSeek Harness** 三端 MCP 配置（复用 `configs/README.md` 与 `skills/agent-bridge/SKILL.md`）<br>4. 补齐同名薄 CLI 子命令（`status`/`start`/`send`/`approve`/`inspect`/`watch`） | 真实项目跑通完整闭环：**Antigravity** 发起 `codex` & `grok` 任务 → 触发真实权限审批（结构化展示并安全批准）→ 关闭原对话 → 切换到 **Codex** 与 **DeepSeek Harness** 空白对话各接续 1 次，触发 1 次可控报错并清晰展示恢复选项 |
| **M2：多管理器（`herdr` + `rex`）与空闲态实时触达** | 1. 实现 `internal/manager/herdr`（基于实测 0.9.5 Protocol 22：`agent.*` + `events.subscribe`）<br>2. 实现 `internal/manager/rex`（基于 `rex ls`/`run`/`send`/`capture`/`events --json` + OSC 7501）<br>3. 实现 `internal/hud`（`embed.FS` 单页本地 Web HUD + SSE + macOS 系统通知）<br>4. 为支持的 MCP 宿主（Codex / Antigravity）开启 Elicitation 表单增强 | 离开所有用户 Agent 聊天窗口后，工作端触发审批/失败可在 1 秒内弹出 macOS 通知，点击进入 Web HUD 一键批准或跳转原生终端；同一控制面同时观察并驱动 `herdr-core` 与 `herdr`（及已装环境下的 `rex`） |
| **M3：日常自用驱动演进** | 连续在真实日常开发/调研任务中使用 1–2 周，按实际摩擦决定是否追加：MCP Apps 嵌入式审批卡、多工作端协同工作流、远程 SSH `herdr-core`/`rex` 接入 | 严禁提前为假想需求扩张架构 |

## 每次增量交付的轻量化检查

1. `go run ./tools/check`（`gofmt`、`go vet`、`golangci-lint`、`go test -race`）全绿。
2. 至少跑通 1 条与本阶段对应的本机真实入口验证，并把结果更新到 [STATUS.md](STATUS.md)（保持单页以内）。
