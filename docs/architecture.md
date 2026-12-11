# 技术架构与实现选型

## 1. 总体架构（路线 A：单二进制本地常驻 Daemon）

```mermaid
flowchart TB
    subgraph Clients["用户端（共享同一 Daemon 现场）"]
        DSH["DeepSeek Harness<br/>(@deepseek-ai/dsh-mcp-client)"]
        CDX["Codex Desktop / CLI<br/>(原生 MCP Client)"]
        AGY["Antigravity<br/>(原生 MCP Client)"]
        HUD["本地 Web HUD + macOS 系统通知"]
    end

    subgraph Daemon["agent-bridge (单 Go 二进制: daemon + thin CLI)"]
        MCP["Streamable HTTP MCP Server<br/>(official go-sdk, 6 tools, Stateless)"]
        CORE["Task / Session / Event 核心<br/>(单 SQLite WAL, 3 张表)"]
        EXT["语义清洗与事件提取器<br/>(ANSI 清洗 + Hook 回调 + screen_hash)"]
        ADP["ManagerAdapter 统一接口"]
    end

    subgraph Managers["下游管理器（真正托管终端与工作 Agent）"]
        HC["herdr-core 0.1.20<br/>(Unix Socket JSON-RPC 2.0)"]
        HD["herdr 0.9.5<br/>(Unix Socket Protocol 22)"]
        RX["rex 1.0.1<br/>(Block CLI + OSC 7501)"]
    end

    DSH & CDX & AGY <-->|"HTTP /mcp"| MCP
    HUD <-->|"HTTP + SSE"| CORE
    MCP <--> CORE
    CORE <--> EXT <--> ADP
    ADP <--> HC & HD & RX
```

## 2. 技术选型与理由

| 决策项 | 选型 | 理由 |
| :--- | :--- | :--- |
| **开发语言** | **Go 1.27.5** | 单静态二进制、常驻内存 ~15–25 MB、goroutine/channel 天然契合多路 Socket 实时订阅、1 秒级编译、AI 编写与改错极省 Token |
| **MCP SDK** | `github.com/modelcontextprotocol/go-sdk` | 官方 + Google 联合维护 Tier 1 SDK，原生支持无状态 Streamable HTTP（`Stateless: true`，抗 Daemon 重启与长空闲断连），直接挂载标准库 `net/http` |
| **本地持久化** | 单文件 SQLite（**WAL 模式**，`modernc.org/sqlite` 纯 Go 无 CGO） | 单库单事务消除一切跨文件 2PC / 崩溃恢复泥潭，支持并发读写，零 CGO 交叉编译负担 |
| **本地 Web HUD** | Go `//go:embed index.html` 内嵌极简 HTML + SSE | 零前端构建链、零 Node 依赖，与 Daemon 同进程分发 |
| **外部依赖策略** | 极简白名单（仅引入官方 MCP SDK、纯 Go SQLite 驱动及必要标准工具，引入前经用户确认） | 保持模块图干净可审计，但不再套用零依赖死锁 |

## 3. 代码模块布局

- `cmd/agent-bridge`：单二进制入口，`signal.NotifyContext` 信号处理，分派 `daemon`、`hud` 与同名薄 CLI 子命令（CLI 通过本地回环 HTTP 调 Daemon）。
- `internal/manager`：统一 `Adapter`（8 方法）与可选 `ANSIReader`（SGR 彩色读屏）接口（[manager.go](../internal/manager/manager.go)）与三套后端实现：
  - `internal/manager/herdrcore`
  - `internal/manager/herdr`
  - `internal/manager/rex`
- `internal/worker`：声明式 `WorkerProfile`（`codex`、`grok`、`agy`）、ANSI 清洗（`CleanScreen`）与安全 SGR 保留（`SanitizeANSI`）、交互/审批/OAuth/失败屏幕提取。
- `internal/store`：单文件 `~/.agent-bridge/bridge.sqlite`（`PRAGMA journal_mode=WAL; busy_timeout=5000; user_version=1`，含 `tasks.plan_json` 前向迁移）。
- `internal/mcpserver`：6 工具注册（输入定义 `<1k` Token）、精简输出格式化、`bridge_watch` 实时唤醒、单空间事件聚合（`SpaceFeed`）、任务 DAG 校验（`PlanNode`）与可选 `POST /hooks/event` 回调接收。
- `internal/hud`：本地 Web HUD 页面、SSE 事件推送、批量增量读屏（`/api/inspect/batch`）、单空间事件流（`/api/space/feed`）、只读工作区 Git 变更与 Diff（`/api/space/git`）、任务计划原子更新（`/api/task/plan`）与 macOS 原生系统通知。
- `plugins/dsh-agent-bridge`：DeepSeek Harness 可选单空间多 Agent 工作台插件（Host ESM 零运行依赖 + TypeScript/JSX 经 dev-only `esbuild` 编译为单一 `client.js`，详见 [dsh-workbench-v2.md](dsh-workbench-v2.md)）。

## 4. 下游管理器真实协议映射（基于本机实测 Schema）

所有后端实现同一套 8 方法 `manager.Adapter` 接口：

| `manager.Adapter` 方法 | `herdr-core 0.1.20` (JSON-RPC 2.0) | `herdr 0.9.5` (Protocol 22) | `rex 1.0.1` (Block CLI + OSC 7501) |
| :--- | :--- | :--- | :--- |
| `Discover` | 默认 socket 探活 + `hello` | 默认 socket + `ping` (protocol 22) | `rex --autostart=false whoami --json`（自动探测 `PATH` 与 `/Applications/Rex.app`） |
| `ListSessions` | `terminal.list(all: true)` | `agent.list` | `rex ls --json` + `rex block ls -s <session> --json` + `block call process/program_status` |
| `SpawnSession` | `terminal.run(argv, cwd, env, labels, name)` | `workspace.create` + `agent.start` | `rex run --json --focus=false -s <session> -c <cwd> --label <title> -- <cmd>` |
| `SendInput` | `terminal.send(terminal, text)` | `agent.prompt` | `rex send -b <block> -- <text>` + `rex send-key -b <block> -- enter` |
| `SendKeys` | `terminal.keys(terminal, keys)` | `agent.send_keys` | `rex send-key -b <block> -- <keys...>` |
| `Interrupt` | `terminal.interrupt` / `terminal.kill` | `agent.send_keys(["ctrl+c"])` | `rex send-key -b <block> -- ctrl+c` / `rex block close -- <block>` |
| `ReadScreen` | `terminal.read(terminal, lines)` | `agent.read(strip_ansi: true)` | `rex capture -b <block> --trim` |
| `Subscribe` | `events.subscribe` | `events.subscribe`（启动与重连均全量对账） | 服务端 `rex events --json` + 按会话 `rex events -s <session> --json` |

> **关键设计**：Bridge 直接复用下游管理器原生进程与终端管理能力，绝不再通过包装命令在管理器内部自建 `node-worker` 进程；跨后端统一使用 25 行规范化 `screen_hash` 与单会话串行锁防止审批误点。

## 5. 单文件 SQLite WAL 数据模型（3 张表）

```sql
CREATE TABLE IF NOT EXISTS tasks (
  id              TEXT PRIMARY KEY,
  title           TEXT NOT NULL,
  goal            TEXT NOT NULL,
  workspace_dir   TEXT NOT NULL,
  status          TEXT NOT NULL DEFAULT 'active', -- active | paused | done
  handoff_summary TEXT NOT NULL DEFAULT '',
  last_user_agent TEXT NOT NULL DEFAULT '',
  plan_json       TEXT NOT NULL DEFAULT '',
  created_at      INTEGER NOT NULL,
  updated_at      INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS sessions (
  id               TEXT PRIMARY KEY,
  task_id          TEXT REFERENCES tasks(id),
  manager_kind     TEXT NOT NULL, -- herdr-core | herdr | rex
  manager_endpoint TEXT NOT NULL,
  native_id        TEXT NOT NULL,
  worker_kind      TEXT NOT NULL, -- codex | grok | agy | generic
  title            TEXT NOT NULL DEFAULT '',
  cwd              TEXT NOT NULL DEFAULT '',
  state            TEXT NOT NULL DEFAULT 'starting',
  screen_hash      TEXT NOT NULL DEFAULT '',
  attach_cmd       TEXT NOT NULL DEFAULT '',
  updated_at       INTEGER NOT NULL,
  UNIQUE(manager_kind, manager_endpoint, native_id)
);

CREATE TABLE IF NOT EXISTS events (
  seq             INTEGER PRIMARY KEY AUTOINCREMENT,
  session_id      TEXT REFERENCES sessions(id),
  task_id         TEXT REFERENCES tasks(id),
  kind            TEXT NOT NULL,
  payload_json    TEXT NOT NULL,
  idempotency_key TEXT UNIQUE,
  created_at      INTEGER NOT NULL
);
```

- Schema 演进采用普通前向 SQL 迁移（`PRAGMA user_version` + `ALTER TABLE` / `CREATE TABLE IF NOT EXISTS`），严禁原文 SQL 哈希锁死或多格式兼容矩阵。

## 6. 最小必要安全护栏（只保留 3 条，其余全部砍掉）

1. **本地回环鉴权**：Daemon 强制仅允许绑定回环地址（`127.0.0.1` / `localhost` / `[::1]`），要求本地随机生成的 Bearer Token（存于 `~/.agent-bridge/token`，`0600`），并校验 `Host`/`Origin` 与 CSRF 防 DNS Rebinding。
2. **审批屏幕指纹防误点（`screen_hash`）**：`bridge_approve` 注入按键前在单会话锁内重新读取并比对 25 行规范 `HashScreen(text)`；画面变化或无法高置信度匹配菜单即拒绝写入并返回最新屏幕与原生 `attach_cmd`。
3. **简单幂等防连点**：`events.idempotency_key` 唯一索引防止客户端重试造成同一条指令重复发送。

## 7. 明确的非目标（防止复杂度反弹）

- ❌ 单机单用户下的多主体细粒度 ACL、双系统账户隔离、`registry_root` 文件锁树、8 KiB 二进制 `control.gate`。
- ❌ 跨多存储 2PC、11 种 `recover_*` 崩溃恢复动作、4 KB 正文硬限制。
- ❌ 在 Bridge 内部自建 `node-worker` 或为每个工作端重写私有协议状态机。
- ❌ 0→1 探索期编写 TLA+ 形式化模型、强锁旧测试断言或强求 100% 语句/变异覆盖率。
