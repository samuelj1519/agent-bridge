---
name: agent-bridge
description: Manage local worker agents (Agy, Codex, Grok) running inside herdr-core, herdr, or rex via the agent-bridge MCP server. Use when starting, monitoring, approving, steering, or resuming background agent work across different User Agents.
---

# agent-bridge usage

Use the `agent-bridge` MCP tools to orchestrate local worker agents without dumping raw terminal logs into chat.

## Workflow

1. **Resuming or switching User Agents**: Always call `bridge_status` first to get active tasks, worker sessions, pending approvals, failures, and the latest handoff summary.
2. **Starting work**: Call `bridge_start(worker, cwd, prompt, task_id?)` with a clear goal and workspace path.
3. **Waiting for progress**: Prefer `bridge_watch(task_id or session_id)` over repeated polling; it wakes immediately on `needs_approval`, `needs_input`, `failed`, `idle`, or `exited`.
4. **Approvals (safety first)**:
   - Never send plain text with `bridge_send` while a session is in `needs_approval`.
   - Present the approval summary, prompt excerpt, options, and native `attach_cmd` clearly to the user.
   - Only call `bridge_approve` after user confirmation, passing the exact `expected_screen_hash`. If the screen changed, show the refreshed screen instead of guessing.
5. **Failures**: Present the categorized cause, cleaned error tail, and concrete recovery options (retry, send correction, inspect more lines, or attach natively).
6. **Before ending, handing off, or finishing**: Update `handoff_note` (and set `task_status: "done"` when the task is complete) via `bridge_inspect` so another User Agent can pick up or keep the task list clean.
