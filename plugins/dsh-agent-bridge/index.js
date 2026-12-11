import crypto from 'node:crypto';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

function makeUserMessage(text, source) {
  return {
    id: crypto.randomUUID(),
    role: 'user',
    content: [{ type: 'text', text: String(text) }],
    source,
  };
}

export const name = 'agent-bridge';

const DEFAULT_DAEMON_URL = 'http://127.0.0.1:4792';
const DEFAULT_TOKEN_FILE = path.join(os.homedir(), '.agent-bridge', 'token');
const COALESCE_WINDOW_MS = 3000;
const ACTIVE_COOLDOWN_MS = 15000;
const MAX_CONSECUTIVE_AUTO_WAKEUPS = 3;
const LOOPBACK_HOSTS = new Set(['127.0.0.1', 'localhost', '::1', '[::1]']);
const VALID_WATCH_MODES = new Set(['off', 'quiet', 'active']);

/**
 * Validate that daemonUrl targets a local loopback endpoint so the local Bearer token
 * is never transmitted over a non-loopback network.
 */
export function normalizeDaemonUrl(raw) {
  const value = typeof raw === 'string' && raw.trim() ? raw.trim() : DEFAULT_DAEMON_URL;
  let parsed;
  try {
    parsed = new URL(value);
  } catch {
    throw new Error(`agent-bridge: invalid daemonUrl "${value}"`);
  }
  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
    throw new Error(`agent-bridge: unsupported daemonUrl protocol "${parsed.protocol}"`);
  }
  const host = parsed.hostname.toLowerCase();
  const isLoopbackIPv4 = /^127(?:\.\d{1,3}){3}$/.test(host);
  if (!LOOPBACK_HOSTS.has(host) && !isLoopbackIPv4) {
    throw new Error(`agent-bridge: daemonUrl host "${host}" must be loopback`);
  }
  return parsed.origin;
}

export function normalizeWatchMode(raw, fallback = 'quiet') {
  const mode = typeof raw === 'string' ? raw.trim().toLowerCase() : '';
  return VALID_WATCH_MODES.has(mode) ? mode : fallback;
}

export function parseWatchArgs(rawInput) {
  const parts = String(rawInput ?? '').trim().split(/\s+/).filter(Boolean);
  if (parts.length === 0 || parts[0].toLowerCase() === 'status') {
    return { action: 'status' };
  }
  const first = parts[0].toLowerCase();
  if (VALID_WATCH_MODES.has(first)) {
    return { action: 'set', mode: first, taskId: parts[1] ?? '' };
  }
  // Allow `/watch <task_id>` shorthand to enable active barrier watch on that task.
  return { action: 'set', mode: 'active', taskId: parts[0] };
}

export function parseApproveArgs(rawInput) {
  const parts = String(rawInput ?? '').trim().split(/\s+/).filter(Boolean);
  if (parts.length === 0) {
    return { error: 'Usage: /approve <once|session|deny> [session_id]' };
  }
  const aliasMap = {
    once: 'approve_once',
    approve_once: 'approve_once',
    allow: 'approve_once',
    y: 'approve_once',
    yes: 'approve_once',
    session: 'approve_session',
    approve_session: 'approve_session',
    always: 'approve_session',
    a: 'approve_session',
    deny: 'deny',
    reject: 'deny',
    no: 'deny',
    n: 'deny',
  };
  const firstLower = parts[0].toLowerCase();
  if (aliasMap[firstLower]) {
    return { decision: aliasMap[firstLower], sessionId: parts[1] ?? '' };
  }
  // Also tolerate `/approve <session_id> <once|session|deny>`.
  if (parts.length >= 2 && aliasMap[parts[1].toLowerCase()]) {
    return { decision: aliasMap[parts[1].toLowerCase()], sessionId: parts[0] };
  }
  return { error: 'Usage: /approve <once|session|deny> [session_id]' };
}

export function matchesWorkspacePath(sessionCwd, workspaceCwd) {
  const ws = String(workspaceCwd ?? '').trim().replace(/\/+$/, '');
  const sc = String(sessionCwd ?? '').trim().replace(/\/+$/, '');
  if (!ws || !sc) return false;
  if (sc === ws) return true;
  if (sc.startsWith(ws + '/')) return true;
  // Also match git worktrees named `<ws>-*` or `<ws>.worktrees/*` sharing the same workspace prefix.
  if (sc.startsWith(ws + '.worktrees/')) return true;
  return false;
}

export function formatCompactFleet(status, watchPolicy, workspaceCwd = '') {
  const tasks = Array.isArray(status?.tasks) ? status.tasks : [];
  const allSessions = Array.isArray(status?.sessions) ? status.sessions : [];
  const sessions = workspaceCwd
    ? allSessions.filter((s) => matchesWorkspacePath(s.cwd, workspaceCwd))
    : allSessions;
  const managers = Array.isArray(status?.managers) ? status.managers : [];
  const lines = [];
  const scopeLabel = workspaceCwd ? `space=${path.basename(workspaceCwd)}` : 'space=all';
  const modeLabel = watchPolicy
    ? `watch=${watchPolicy.mode}${watchPolicy.taskId ? `(${watchPolicy.taskId})` : ''}`
    : 'watch=quiet';
  lines.push(`Agent Bridge · ${scopeLabel} · ${managers.length} manager(s) · ${tasks.length} task(s) · ${sessions.length} session(s) · ${modeLabel}`);
  if (sessions.length === 0) {
    lines.push(workspaceCwd ? 'No active worker sessions in this workspace. Run `/fleet all` to view all spaces.' : 'No active worker sessions.');
    return lines.join('\n');
  }
  const rank = { needs_approval: 0, needs_input: 1, failed: 2, working: 3, starting: 4, idle: 5, exited: 6 };
  const ordered = [...sessions].sort((a, b) => (rank[a.state] ?? 9) - (rank[b.state] ?? 9));
  for (const s of ordered.slice(0, 12)) {
    const prog = s.progress || s.alert?.summary || s.title || '';
    lines.push(`- [${s.state}] ${s.worker}@${s.manager} (${s.id})${s.task_id ? ` [${s.task_id}]` : ''}${prog ? ` — ${prog}` : ''}`);
  }
  return lines.join('\n');
}

/**
 * Pure watch state coordinator enforcing:
 * - quiet-by-default silent injection (0 extra LLM turns)
 * - per-task active barrier wakeup (all idle/exited or any failed)
 * - strict user-only lock on needs_approval (never triggers agent.followup)
 * - 3s debounce coalesce, 15s active cooldown, and 3-strike circuit breaker
 */
export class WatchCoordinator {
  constructor(options = {}) {
    this.defaultMode = normalizeWatchMode(options.defaultMode, 'quiet');
    this.coalesceMs = options.coalesceMs ?? COALESCE_WINDOW_MS;
    this.cooldownMs = options.cooldownMs ?? ACTIVE_COOLDOWN_MS;
    this.maxAutoWakeups = options.maxAutoWakeups ?? MAX_CONSECUTIVE_AUTO_WAKEUPS;
    this.now = options.now ?? (() => Date.now());
    this.fetchStatus = options.fetchStatus ?? (async () => ({ tasks: [], sessions: [] }));
    this.getLiveAgents = options.getLiveAgents ?? (() => []);
    this.policies = new Map(); // dshSessionId -> { mode, taskId, lastWakeAt, autoWakeCount }
    this.taskActiveModes = new Map(); // bridgeTaskId -> dshSessionId
    this.pendingSignals = [];
    this.flushTimer = null;
    this.flushing = false;
    this.disposed = false;
  }

  forgetSession(dshSessionId) {
    const existing = this.policies.get(dshSessionId);
    if (existing?.taskId && this.taskActiveModes.get(existing.taskId) === dshSessionId) {
      this.taskActiveModes.delete(existing.taskId);
    }
    this.policies.delete(dshSessionId);
  }

  getPolicy(dshSessionId) {
    const existing = this.policies.get(dshSessionId);
    if (existing) return { ...existing };
    return { mode: this.defaultMode, taskId: '', cwd: '', lastWakeAt: 0, autoWakeCount: 0 };
  }

  setPolicy(dshSessionId, { mode, taskId, cwd } = {}) {
    const prev = this.getPolicy(dshSessionId);
    const nextMode = mode !== undefined ? normalizeWatchMode(mode, prev.mode) : prev.mode;
    const nextTaskId = taskId !== undefined ? String(taskId).trim() : prev.taskId;
    const nextCwd = cwd !== undefined ? String(cwd).trim() : prev.cwd;
    if (prev.taskId && this.taskActiveModes.get(prev.taskId) === dshSessionId) {
      this.taskActiveModes.delete(prev.taskId);
    }
    const next = {
      mode: nextMode,
      taskId: nextTaskId,
      cwd: nextCwd,
      lastWakeAt: prev.lastWakeAt,
      autoWakeCount: 0, // explicit user action resets breaker
    };
    this.policies.set(dshSessionId, next);
    if (nextMode === 'active' && nextTaskId) {
      this.taskActiveModes.set(nextTaskId, dshSessionId);
    }
    return { ...next };
  }

  noteHumanTurn(dshSessionId) {
    const existing = this.policies.get(dshSessionId);
    if (existing) {
      existing.autoWakeCount = 0;
    }
  }

  snapshotConfig(dshSessionId) {
    const policy = dshSessionId ? this.getPolicy(dshSessionId) : { mode: this.defaultMode, taskId: '', autoWakeCount: 0 };
    const activeTasks = {};
    for (const [taskId, ownerSessionId] of this.taskActiveModes.entries()) {
      activeTasks[taskId] = ownerSessionId;
    }
    return {
      sessionId: dshSessionId ?? '',
      mode: policy.mode,
      taskId: policy.taskId,
      autoWakeCount: policy.autoWakeCount,
      maxAutoWakeups: this.maxAutoWakeups,
      activeTasks,
    };
  }

  enqueueSignal(sig) {
    if (this.disposed || !sig || !sig.session_id) return;
    // Only milestone / actionable states are worth syncing to model context.
    const milestoneStates = new Set(['needs_approval', 'needs_input', 'failed', 'idle', 'exited']);
    if (!milestoneStates.has(sig.state)) return;
    this.pendingSignals.push(sig);
    if (this.flushTimer === null) {
      this.flushTimer = setTimeout(() => {
        this.flushTimer = null;
        void this.flush();
      }, this.coalesceMs);
      if (typeof this.flushTimer.unref === 'function') {
        this.flushTimer.unref();
      }
    }
  }

  async flush() {
    if (this.disposed || this.flushing || this.pendingSignals.length === 0) return;
    this.flushing = true;
    try {
      while (!this.disposed && this.pendingSignals.length > 0) {
        const batch = this.pendingSignals.splice(0, this.pendingSignals.length);

        // Deduplicate to latest signal per worker session.
        const latestBySession = new Map();
        for (const sig of batch) {
          latestBySession.set(sig.session_id, sig);
        }
        const signals = Array.from(latestBySession.values());

        const rootAgents = this.getLiveAgents().filter(
          (a) => a && a.id && a.session?.meta?.origin !== 'subagent',
        );
        if (rootAgents.length === 0) continue;

        let cachedStatus = null;
        const loadStatus = async () => {
          if (!cachedStatus) {
            try {
              cachedStatus = await this.fetchStatus();
            } catch {
              cachedStatus = { tasks: [], sessions: [] };
            }
          }
          return cachedStatus;
        };

        for (const agent of rootAgents) {
          if (this.disposed) return;
          const policy = this.policies.get(agent.id) ?? {
            mode: this.defaultMode,
            taskId: '',
            cwd: agent.session?.meta?.cwd || '',
            lastWakeAt: 0,
            autoWakeCount: 0,
          };
          if (policy.mode === 'off') continue;

          // Strictly match taskId when bound, otherwise scope by the DSH session's workspace cwd
          // so unrelated spaces never pollute this conversation's context.
          let relevant;
          if (policy.taskId) {
            relevant = signals.filter((s) => s.task_id === policy.taskId);
          } else {
            const wsCwd = policy.cwd || agent.session?.meta?.cwd || '';
            if (wsCwd) {
              const st = await loadStatus();
              if (this.disposed) return;
              const cwdBySess = new Map((st.sessions ?? []).map((s) => [s.id, s.cwd || '']));
              relevant = signals.filter((s) => matchesWorkspacePath(cwdBySess.get(s.session_id) || '', wsCwd));
            } else {
              relevant = signals;
            }
          }
          if (relevant.length === 0) continue;

          // Active barrier wakeup check (NEVER fires for needs_approval — approvals remain strictly user-only).
          let shouldWake = false;
          let wakeReason = '';
          if (policy.mode === 'active') {
            const hasFailure = relevant.some((s) => s.state === 'failed');
            const hasCompletion = relevant.some((s) => s.state === 'idle' || s.state === 'exited');
            if (hasFailure) {
              shouldWake = true;
              wakeReason = 'worker_failed';
            } else if (hasCompletion && policy.taskId) {
              const st = await loadStatus();
              if (this.disposed) return;
              const taskSessions = (st.sessions ?? []).filter((s) => s.task_id === policy.taskId);
              const allSettled =
                taskSessions.length > 0 &&
                taskSessions.every((s) => s.state === 'idle' || s.state === 'exited' || s.state === 'failed');
              if (allSettled) {
                shouldWake = true;
                wakeReason = 'task_barrier_settled';
              }
            }
          }

          const summaryLines = relevant.map((s) => {
            const extra = s.detail || s.progress || '';
            const suffix = s.state === 'needs_approval' ? ' (awaiting human approval in Fleet UI)' : '';
            return `- ${s.session_id}${s.task_id ? ` [${s.task_id}]` : ''}: ${s.state}${extra ? ` — ${extra}` : ''}${suffix}`;
          });

          const nowMs = this.now();
          if (shouldWake) {
            const stored = this.policies.get(agent.id) ?? { ...policy };
            this.policies.set(agent.id, stored);
            if (stored.autoWakeCount >= this.maxAutoWakeups) {
              stored.mode = 'quiet';
              if (stored.taskId && this.taskActiveModes.get(stored.taskId) === agent.id) {
                this.taskActiveModes.delete(stored.taskId);
              }
              await this.#safeInject(
                agent,
                `[Agent Bridge] Auto-watch paused after ${this.maxAutoWakeups} unattended wakeups (switched to quiet).\n${summaryLines.join('\n')}`,
              );
              continue;
            }
            if (nowMs - stored.lastWakeAt < this.cooldownMs) {
              await this.#safeInject(agent, `[Agent Bridge update]\n${summaryLines.join('\n')}`);
              continue;
            }
            stored.lastWakeAt = nowMs;
            stored.autoWakeCount += 1;
            const header =
              wakeReason === 'task_barrier_settled'
                ? `[Agent Bridge] All workers in task ${policy.taskId} have settled. Summarize outcomes and recommend next steps:`
                : '[Agent Bridge] A watched worker encountered an error. Inspect and recommend next steps:';
            await this.#safeFollowup(agent, `${header}\n${summaryLines.join('\n')}`);
          } else {
            await this.#safeInject(agent, `[Agent Bridge update]\n${summaryLines.join('\n')}`);
          }
        }
      }
    } finally {
      this.flushing = false;
    }
  }

  async #safeInject(agent, text) {
    if (typeof agent.inject !== 'function') return;
    try {
      await agent.inject(makeUserMessage(text, { kind: 'agent-bridge' }));
    } catch {
      // Non-fatal: session may be closing or immutable.
    }
  }

  async #safeFollowup(agent, text) {
    if (typeof agent.followup !== 'function') return;
    try {
      await agent.followup(makeUserMessage(text, { kind: 'agent-bridge' }));
    } catch {
      // Non-fatal.
    }
  }

  dispose() {
    this.disposed = true;
    if (this.flushTimer !== null) {
      clearTimeout(this.flushTimer);
      this.flushTimer = null;
    }
    this.pendingSignals.length = 0;
  }
}

/**
 * Parse an incremental SSE stream chunk-by-chunk, yielding { id, event, data }.
 */
export async function* parseSSEStream(readable, signal) {
  const reader = readable.getReader();
  const decoder = new TextDecoder();
  let buffer = '';
  let curId = '';
  let curEvent = 'message';
  let curData = [];

  try {
    while (true) {
      if (signal?.aborted) break;
      const { value, done } = await reader.read();
      if (done) break;
      buffer += decoder.decode(value, { stream: true });
      let idx;
      while ((idx = buffer.indexOf('\n')) !== -1) {
        let line = buffer.slice(0, idx);
        buffer = buffer.slice(idx + 1);
        if (line.endsWith('\r')) line = line.slice(0, -1);
        if (line === '') {
          if (curData.length > 0) {
            yield { id: curId, event: curEvent, data: curData.join('\n') };
          }
          curId = '';
          curEvent = 'message';
          curData = [];
          continue;
        }
        if (line.startsWith(':')) continue;
        const colon = line.indexOf(':');
        const field = colon === -1 ? line : line.slice(0, colon);
        let val = colon === -1 ? '' : line.slice(colon + 1);
        if (val.startsWith(' ')) val = val.slice(1);
        if (field === 'id') curId = val;
        else if (field === 'event') curEvent = val;
        else if (field === 'data') curData.push(val);
      }
    }
  } finally {
    try {
      reader.releaseLock();
    } catch {
      // Ignore already released readers.
    }
  }
}

function createBridgeClient(daemonUrl, tokenFile) {
  const readToken = () => {
    try {
      return fs.readFileSync(tokenFile, 'utf8').trim();
    } catch {
      return '';
    }
  };

  const request = async (method, route, body, signal) => {
    const token = readToken();
    if (!token) {
      const err = new Error(`Agent Bridge token not found at ${tokenFile}. Start the daemon first: agent-bridge daemon`);
      err.code = 'bridge/offline';
      throw err;
    }
    const headers = { Authorization: `Bearer ${token}` };
    const init = { method, headers, signal };
    if (body !== undefined) {
      headers['Content-Type'] = 'application/json';
      init.body = JSON.stringify(body);
    }
    let resp;
    try {
      resp = await fetch(`${daemonUrl}${route}`, init);
    } catch (cause) {
      const err = new Error(`Cannot reach agent-bridge daemon at ${daemonUrl}: ${cause?.message ?? cause}`);
      err.code = 'bridge/offline';
      throw err;
    }
    const text = await resp.text();
    let parsed = {};
    if (text) {
      try {
        parsed = JSON.parse(text);
      } catch {
        parsed = { raw: text };
      }
    }
    if (!resp.ok) {
      const err = new Error(parsed?.error || `agent-bridge HTTP ${resp.status}`);
      err.code = resp.status === 401 ? 'bridge/unauthorized' : 'bridge/error';
      err.status = resp.status;
      err.data = parsed?.data;
      throw err;
    }
    return parsed;
  };

  const openEventsStream = async (lastEventId, signal) => {
    const token = readToken();
    if (!token) {
      const err = new Error(`Agent Bridge token not found at ${tokenFile}`);
      err.code = 'bridge/offline';
      throw err;
    }
    const headers = {
      Authorization: `Bearer ${token}`,
      Accept: 'text/event-stream',
    };
    if (lastEventId) {
      headers['Last-Event-ID'] = String(lastEventId);
    }
    return fetch(`${daemonUrl}/api/events`, { method: 'GET', headers, signal });
  };

  return { daemonUrl, tokenFile, readToken, request, openEventsStream };
}

function sleepWithAbort(ms, signal) {
  return new Promise((resolve) => {
    if (signal?.aborted) {
      resolve();
      return;
    }
    const onAbort = () => {
      clearTimeout(timer);
      resolve();
    };
    const timer = setTimeout(() => {
      signal?.removeEventListener('abort', onAbort);
      resolve();
    }, ms);
    if (typeof timer.unref === 'function') timer.unref();
    signal?.addEventListener('abort', onAbort, { once: true });
  });
}

export function isOwnerPeer(peer) {
  return peer?.principal?.kind === 'owner' || peer?.principal === 'owner';
}

function toRpcFailure(err) {
  return {
    ok: false,
    error: {
      code: err?.code || 'agent-bridge/error',
      message: err?.message || String(err),
      details: err?.data && typeof err.data === 'object' ? { data: err.data } : {},
    },
  };
}

export function apply(ctx, config = {}) {
  const daemonUrl = normalizeDaemonUrl(config?.daemonUrl);
  const tokenFile =
    typeof config?.tokenFile === 'string' && config.tokenFile.trim()
      ? config.tokenFile.trim()
      : DEFAULT_TOKEN_FILE;
  const defaultWatchMode = normalizeWatchMode(config?.defaultWatchMode, 'quiet');
  const bridge = createBridgeClient(daemonUrl, tokenFile);

  const watch = new WatchCoordinator({
    defaultMode: defaultWatchMode,
    fetchStatus: () => bridge.request('GET', '/api/status?progress=1'),
    getLiveAgents: () => {
      try {
        const agents = typeof ctx.get === 'function' ? ctx.get('agents') : ctx.agents;
        const list = agents?.list?.();
        return Array.isArray(list) ? list : [];
      } catch {
        return [];
      }
    },
  });

  // Track screen hashes actually displayed to the human so /approve never blindly approves an unseen screen.
  const observedHashes = new Map(); // workerSessionId -> screen_hash
  // Track workers explicitly started from a specific DSH session so they stay pinned to that window's space.
  const ownedSessionsByDsh = new Map(); // dshSessionId -> Set<workerSessionId>
  const ownedTasksByDsh = new Map(); // dshSessionId -> Set<taskId>

  const recordOwnedByDsh = (dshSessionId, workerSessionId, taskId) => {
    if (!dshSessionId) return;
    if (workerSessionId) {
      if (!ownedSessionsByDsh.has(dshSessionId)) ownedSessionsByDsh.set(dshSessionId, new Set());
      ownedSessionsByDsh.get(dshSessionId).add(workerSessionId);
    }
    if (taskId) {
      if (!ownedTasksByDsh.has(dshSessionId)) ownedTasksByDsh.set(dshSessionId, new Set());
      ownedTasksByDsh.get(dshSessionId).add(taskId);
    }
  };

  const recordObservedFromStatus = (status) => {
    for (const s of status?.sessions ?? []) {
      if (s?.id && s?.screen_hash) {
        observedHashes.set(s.id, s.screen_hash);
      }
    }
  };

  ctx.effect(() => () => watch.dispose(), 'agent-bridge: watch coordinator');

  // Reset per-session auto-wakeup circuit breaker whenever a human sends input, and evict disposed sessions.
  ctx.effect(() => {
    if (typeof ctx.on !== 'function') return () => {};
    const offInbox = ctx.on('agent/inbox/spliced', (event) => {
      if (event?.message?.source?.kind === 'user' && event?.agent?.id) {
        watch.noteHumanTurn(event.agent.id);
      }
    });
    const offDisposed = ctx.on('agent/disposed', (event) => {
      const id = event?.agent?.id || event?.id;
      if (id) {
        watch.forgetSession(id);
        ownedSessionsByDsh.delete(id);
        ownedTasksByDsh.delete(id);
      }
    });
    return () => {
      try { offInbox?.(); } catch { /* noop */ }
      try { offDisposed?.(); } catch { /* noop */ }
    };
  }, 'agent-bridge: human turn observer');

  // Background SSE subscriber driving quiet/active WatchCoordinator with Last-Event-ID recovery.
  ctx.effect(() => {
    const ac = new AbortController();
    let lastSeq = '';
    let retryDelayMs = 1500;

    const runLoop = async () => {
      while (!ac.signal.aborted) {
        try {
          const resp = await bridge.openEventsStream(lastSeq, ac.signal);
          if (!resp.ok || !resp.body) {
            throw new Error(`SSE HTTP ${resp.status}`);
          }
          retryDelayMs = 1500;
          for await (const frame of parseSSEStream(resp.body, ac.signal)) {
            if (frame.id) lastSeq = frame.id;
            if (frame.event === 'update' && frame.data) {
              try {
                const sig = JSON.parse(frame.data);
                if (sig?.seq) lastSeq = String(sig.seq);
                watch.enqueueSignal(sig);
              } catch {
                // Ignore malformed SSE frame.
              }
            }
          }
        } catch {
          // Daemon may be offline or restarting; back off quietly.
        }
        if (ac.signal.aborted) break;
        await sleepWithAbort(retryDelayMs, ac.signal);
        retryDelayMs = Math.min(retryDelayMs * 2, 15000);
      }
    };

    void runLoop();
    return () => ac.abort();
  }, 'agent-bridge: background SSE watch');

  // Carrier-neutral exact Fetch routes (/api/agent-bridge/rpc & /api/agent-bridge/events)
  // for Web + Electron Desktop Client UI. Using exact Fetch routes preserves typertGateway's
  // sole /api RPC interceptor (so DSH native endpoints like /api/session/create stay intact)
  // while inheriting DSH's owner-Peer-only gate (403 for non-owner principals).
  ctx.inject(['connection'], (connCtx) => {
    connCtx.effect(() => {
      const activeStreams = new Set();

      const handleBridgeRpc = async (endpoint, body, signal) => {
        switch (endpoint) {
          case 'agentBridge/status': {
            const params = new URLSearchParams();
            if (body.taskId) params.set('task_id', String(body.taskId));
            if (body.onlyAlerts) params.set('only_alerts', '1');
            if (body.includeDone) params.set('include_done', '1');
            if (body.progress !== false) params.set('progress', '1');
            const qs = params.toString();
            const dshSid = body.dshSessionId ? String(body.dshSessionId) : '';
            if (dshSid && body.workspaceCwd) {
              const cur = watch.getPolicy(dshSid);
              if (cur.cwd !== String(body.workspaceCwd)) {
                watch.setPolicy(dshSid, { cwd: String(body.workspaceCwd) });
              }
            }
            const status = await bridge.request('GET', `/api/status${qs ? `?${qs}` : ''}`, undefined, signal);
            recordObservedFromStatus(status);
            return {
              ok: true,
              value: {
                ...status,
                watch: watch.snapshotConfig(dshSid),
                space: {
                  ownedSessionIds: dshSid ? Array.from(ownedSessionsByDsh.get(dshSid) ?? []) : [],
                  ownedTaskIds: dshSid ? Array.from(ownedTasksByDsh.get(dshSid) ?? []) : [],
                },
              },
            };
          }
          case 'agentBridge/start': {
            const out = await bridge.request(
              'POST',
              '/api/start',
              {
                worker: body.worker,
                cwd: body.cwd,
                prompt: body.prompt,
                task_id: body.task_id || body.taskId || '',
                title: body.title || '',
                manager: body.manager || '',
                user_agent: 'dsh',
              },
              signal,
            );
            if (body.dshSessionId) {
              recordOwnedByDsh(String(body.dshSessionId), out?.session_id, out?.task_id);
            }
            return { ok: true, value: out };
          }
          case 'agentBridge/inspect': {
            const out = await bridge.request(
              'POST',
              '/api/inspect',
              {
                session_id: body.session_id || body.sessionId,
                lines: body.lines || 40,
                ansi: Boolean(body.ansi),
                handoff_note: body.handoff_note || body.handoffNote || '',
                task_status: body.task_status || body.taskStatus || '',
                user_agent: 'dsh',
                stop: Boolean(body.stop),
                force_kill: Boolean(body.force_kill || body.forceKill),
              },
              signal,
            );
            if (out?.session?.id && out?.screen_hash) {
              observedHashes.set(out.session.id, out.screen_hash);
            }
            return { ok: true, value: out };
          }
          case 'agentBridge/inspectBatch': {
            const sessionIds = Array.isArray(body.session_ids || body.sessionIds)
              ? (body.session_ids || body.sessionIds).map((id) => String(id))
              : [];
            const knownHashes = body.known_hashes || body.knownHashes || {};
            const out = await bridge.request(
              'POST',
              '/api/inspect/batch',
              {
                session_ids: sessionIds,
                lines: body.lines || 45,
                ansi: body.ansi !== false,
                known_hashes: knownHashes,
              },
              signal,
            );
            for (const item of out?.items ?? []) {
              if (item?.session_id && item?.screen_hash) {
                observedHashes.set(item.session_id, item.screen_hash);
              }
            }
            return { ok: true, value: out };
          }
          case 'agentBridge/send': {
            const out = await bridge.request(
              'POST',
              '/api/send',
              {
                session_id: body.session_id || body.sessionId,
                text: body.text,
                idempotency_key: body.idempotency_key || body.idempotencyKey || '',
              },
              signal,
            );
            return { ok: true, value: out };
          }
          case 'agentBridge/approve': {
            const out = await bridge.request(
              'POST',
              '/api/approve',
              {
                session_id: body.session_id || body.sessionId,
                decision: body.decision,
                expected_screen_hash: body.expected_screen_hash || body.expectedScreenHash,
                custom_keys: body.custom_keys || body.customKeys,
              },
              signal,
            );
            return { ok: true, value: out };
          }
          case 'agentBridge/taskStatus': {
            const out = await bridge.request(
              'POST',
              '/api/task/status',
              {
                task_id: body.task_id || body.taskId,
                status: body.status,
              },
              signal,
            );
            return { ok: true, value: out };
          }
          case 'agentBridge/taskPlan': {
            const payload = {
              task_id: body.task_id || body.taskId,
            };
            if (body.node_id || body.nodeId) {
              payload.node_id = body.node_id || body.nodeId;
              payload.status = body.status;
            } else if (Array.isArray(body.plan_nodes || body.planNodes)) {
              payload.plan_nodes = body.plan_nodes || body.planNodes;
            }
            const out = await bridge.request('POST', '/api/task/plan', payload, signal);
            return { ok: true, value: out };
          }
          case 'agentBridge/spaceFeed': {
            const dshSid = String(body.dshSessionId || '');
            const cwd = String(body.cwd || '').trim();
            if (!cwd) {
              return { ok: true, value: { items: [], max_seq: Number(body.since || 0) } };
            }
            const params = new URLSearchParams();
            params.set('cwd', cwd);
            if (body.since) params.set('since', String(body.since));
            if (body.limit) params.set('limit', String(body.limit));
            const ownedTasks = dshSid ? Array.from(ownedTasksByDsh.get(dshSid) ?? []) : [];
            const ownedSess = dshSid ? Array.from(ownedSessionsByDsh.get(dshSid) ?? []) : [];
            if (ownedTasks.length > 0) params.set('task_ids', ownedTasks.join(','));
            if (ownedSess.length > 0) params.set('session_ids', ownedSess.join(','));
            const out = await bridge.request('GET', `/api/space/feed?${params.toString()}`, undefined, signal);
            return { ok: true, value: out };
          }
          case 'agentBridge/spaceGit': {
            const dshSid = String(body.dshSessionId || '');
            const reqCwd = String(body.cwd || '').trim();
            if (!reqCwd) {
              return { ok: true, value: { is_git: false } };
            }
            // Enforce DSH session workspace scoping so spaceGit cannot probe arbitrary host directories.
            const agentsSvc = typeof ctx.get === 'function' ? ctx.get('agents') : ctx.agents;
            const liveAgent = dshSid ? agentsSvc?.get?.(dshSid) : null;
            const boundCwd = String(liveAgent?.session?.meta?.cwd || (dshSid ? watch.getPolicy(dshSid).cwd : '') || '').trim();
            if (boundCwd && !matchesWorkspacePath(reqCwd, boundCwd)) {
              return {
                ok: false,
                error: {
                  code: 'agent-bridge/forbidden-workspace',
                  message: 'requested cwd is outside the active DSH workspace',
                  details: {},
                },
              };
            }
            const params = new URLSearchParams();
            params.set('cwd', reqCwd);
            if (body.file) params.set('file', String(body.file));
            const out = await bridge.request('GET', `/api/space/git?${params.toString()}`, undefined, signal);
            return { ok: true, value: out };
          }
          case 'agentBridge/watchConfig': {
            const dshSessionId = String(body.dshSessionId || '');
            if (body.mode !== undefined || body.taskId !== undefined || body.cwd !== undefined) {
              if (!dshSessionId) {
                return {
                  ok: false,
                  error: { code: 'agent-bridge/invalid', message: 'dshSessionId is required', details: {} },
                };
              }
              watch.setPolicy(dshSessionId, { mode: body.mode, taskId: body.taskId, cwd: body.cwd });
            }
            return { ok: true, value: watch.snapshotConfig(dshSessionId) };
          }
          case 'agentBridge/feedToAgent': {
            const dshSessionId = String(body.dshSessionId || '');
            const workerSessionId = String(body.sessionId || body.session_id || '');
            if (!workerSessionId) {
              return {
                ok: false,
                error: { code: 'agent-bridge/invalid', message: 'sessionId is required', details: {} },
              };
            }
            const detail = await bridge.request(
              'POST',
              '/api/inspect',
              { session_id: workerSessionId, lines: 40 },
              signal,
            );
            const s = detail.session ?? {};
            const promptText = [
              `[工作 Agent 现场汇报 — ${s.worker || 'worker'}@${s.manager || ''} (${workerSessionId})]`,
              `状态: ${s.state || 'unknown'} | 目录: ${s.cwd || '-'}${s.task_id ? ` | 任务: ${s.task_id}` : ''}`,
              detail.alert?.summary ? `告警: ${detail.alert.summary}` : '',
              '',
              '清洗后的最新终端输出：',
              '```text',
              detail.screen || '(empty)',
              '```',
              '',
              body.instruction || '请帮我分析当前状态、定位问题，并给出或执行下一步操作。',
            ].filter(Boolean).join('\n');

            const agentsSvc = typeof ctx.get === 'function' ? ctx.get('agents') : ctx.agents;
            const agent = dshSessionId ? agentsSvc?.get?.(dshSessionId) : null;
            if (!agent || typeof agent.followup !== 'function') {
              return {
                ok: true,
                value: {
                  sent: false,
                  mode: 'clipboard_fallback',
                  sessionId: workerSessionId,
                  promptText,
                },
              };
            }
            watch.noteHumanTurn(dshSessionId);
            await agent.followup(makeUserMessage(promptText, { kind: 'user' }));
            return { ok: true, value: { sent: true, mode: 'followup', sessionId: workerSessionId } };
          }
          default:
            return {
              ok: false,
              error: { code: 'agent-bridge/not-found', message: `unknown method ${endpoint}`, details: {} },
            };
        }
      };

      const disposeRpc = connCtx.connection.fetch.register({
        path: '/api/agent-bridge/rpc',
        methods: ['POST'],
        requestBody: 'buffered',
        fetch: async (request) => {
          let envelope = {};
          try {
            envelope = await request.json();
          } catch {
            return new Response(
              JSON.stringify({ ok: false, error: { code: 'agent-bridge/invalid', message: 'invalid JSON body', details: {} } }),
              { status: 400, headers: { 'content-type': 'application/json' } },
            );
          }
          const endpoint = typeof envelope?.method === 'string' ? envelope.method : '';
          const body = envelope?.payload && typeof envelope.payload === 'object' ? envelope.payload : {};
          let result;
          try {
            result = await handleBridgeRpc(endpoint, body, request.signal);
          } catch (err) {
            result = toRpcFailure(err);
          }
          return new Response(JSON.stringify(result), {
            status: 200,
            headers: { 'content-type': 'application/json' },
          });
        },
      });

      // HostConnectionFetch exact routes are gated by DSH's shared API handler to owner Peers only (403 for others).
      const disposeEvents = connCtx.connection.fetch.register({
        path: '/api/agent-bridge/events',
        methods: ['GET'],
        requestBody: 'buffered',
        fetch: async (request) => {
          const url = new URL(request.url, 'http://localhost');
          const lastId = request.headers.get('last-event-id') || url.searchParams.get('since') || '';
          const ac = new AbortController();
          activeStreams.add(ac);
          const cleanup = () => activeStreams.delete(ac);
          if (request.signal) {
            if (request.signal.aborted) {
              ac.abort();
              cleanup();
            } else {
              request.signal.addEventListener('abort', () => {
                ac.abort();
                cleanup();
              }, { once: true });
            }
          }
          try {
            const upstream = await bridge.openEventsStream(lastId, ac.signal);
            if (!upstream.ok || !upstream.body) {
              if (upstream.body) {
                try { await upstream.body.cancel(); } catch { /* noop */ }
              }
              cleanup();
              return new Response(JSON.stringify({ error: `daemon SSE HTTP ${upstream.status}` }), {
                status: upstream.status || 502,
                headers: { 'content-type': 'application/json' },
              });
            }
            return new Response(upstream.body, {
              status: 200,
              headers: {
                'content-type': 'text/event-stream',
                'cache-control': 'no-cache',
                connection: 'keep-alive',
              },
            });
          } catch (err) {
            cleanup();
            return new Response(JSON.stringify({ error: err?.message || 'daemon offline' }), {
              status: 503,
              headers: { 'content-type': 'application/json' },
            });
          }
        },
      });

      return () => {
        for (const ac of activeStreams) {
          try { ac.abort(); } catch { /* noop */ }
        }
        activeStreams.clear();
        void Promise.resolve(disposeRpc());
        void Promise.resolve(disposeEvents());
      };
    }, 'agent-bridge: connection proxy');
  });

  // Zero-token human slash commands (/fleet, /approve, /watch, /handoff).
  ctx.inject(['commands'], (cmdCtx) => {
    cmdCtx.effect(() => {
      const disposers = [
        cmdCtx.commands.register({
          name: 'fleet',
          description: 'Show Agent Bridge live workspace overview without spending LLM tokens (pass "all" for all spaces)',
          input: { hint: '[all]' },
          handler: async ({ agent, rawInput, signal }) => {
            try {
              const showAll = String(rawInput ?? '').trim().toLowerCase() === 'all';
              const status = await bridge.request('GET', '/api/status?progress=1', undefined, signal);
              recordObservedFromStatus(status);
              const policy = agent?.id ? watch.getPolicy(agent.id) : null;
              const wsCwd = showAll ? '' : (policy?.cwd || agent?.session?.meta?.cwd || '');
              return { kind: 'success', text: formatCompactFleet(status, policy, wsCwd) };
            } catch (err) {
              return { kind: 'error', text: err?.message || String(err) };
            }
          },
        }),
        cmdCtx.commands.register({
          name: 'approve',
          description: 'Approve or deny a pending worker approval prompt safely (screen_hash guarded)',
          input: { hint: '<once|session|deny> [session_id]' },
          handler: async ({ rawInput, signal }) => {
            const parsed = parseApproveArgs(rawInput);
            if (parsed.error) return { kind: 'error', text: parsed.error };
            try {
              const status = await bridge.request('GET', '/api/status?only_alerts=1', undefined, signal);
              const pending = (status.sessions ?? []).filter((s) => s.state === 'needs_approval');
              let target = null;
              if (parsed.sessionId) {
                target = pending.find((s) => s.id === parsed.sessionId) ?? null;
                if (!target) {
                  return {
                    kind: 'error',
                    text: `Session ${parsed.sessionId} is not currently waiting for approval.`,
                  };
                }
              } else if (pending.length === 1) {
                target = pending[0];
              } else if (pending.length === 0) {
                return { kind: 'error', text: 'No sessions are currently waiting for approval.' };
              } else {
                const list = pending.map((s) => `- ${s.id} (${s.worker}@${s.manager}): ${s.alert?.summary || s.title}`).join('\n');
                return { kind: 'error', text: `Multiple approvals pending — specify session_id:\n${list}` };
              }

              // TOCTOU protection: require a screen_hash previously observed by the human
              // (via /fleet, Fleet Dock, or a prior /approve preview) instead of blindly
              // minting and approving an unseen screen.
              const previouslyObserved = observedHashes.get(target.id);
              if (!previouslyObserved) {
                if (target.screen_hash) observedHashes.set(target.id, target.screen_hash);
                const excerpt = target.alert?.excerpt || target.alert?.summary || '(inspect in Fleet Dock)';
                return {
                  kind: 'error',
                  text: `Review pending prompt for ${target.id} (${target.worker}@${target.manager}) before confirming:\n\n${excerpt}\n\nRe-run /approve ${rawInput.trim()} to confirm.`,
                };
              }

              const res = await bridge.request(
                'POST',
                '/api/approve',
                {
                  session_id: target.id,
                  decision: parsed.decision,
                  expected_screen_hash: previouslyObserved,
                },
                signal,
              );
              observedHashes.delete(target.id);
              return {
                kind: 'success',
                text: `Approved ${target.id} (${parsed.decision}, keys: ${(res.keys_sent ?? []).join(', ') || 'sent'}).`,
              };
            } catch (err) {
              // If the screen changed, update observed hash to the fresh screen so the user
              // can inspect it and explicitly re-confirm.
              if (err?.data?.session_id && err?.data?.screen_hash) {
                observedHashes.set(err.data.session_id, err.data.screen_hash);
              }
              return { kind: 'error', text: err?.message || String(err) };
            }
          },
        }),
        cmdCtx.commands.register({
          name: 'watch',
          description: 'Configure Agent Bridge background sync (quiet | active [task_id] | off)',
          input: { hint: '[quiet|active|off] [task_id]' },
          handler: async ({ agent, rawInput }) => {
            if (!agent?.id) return { kind: 'error', text: 'No active session.' };
            const parsed = parseWatchArgs(rawInput);
            if (parsed.action === 'status') {
              const p = watch.getPolicy(agent.id);
              return {
                kind: 'success',
                text: `Agent Bridge watch: mode=${p.mode}${p.taskId ? `, task=${p.taskId}` : ''} (auto-wakeups: ${p.autoWakeCount}/${watch.maxAutoWakeups})`,
              };
            }
            const next = watch.setPolicy(agent.id, { mode: parsed.mode, taskId: parsed.taskId });
            return {
              kind: 'success',
              text: `Agent Bridge watch set to ${next.mode}${next.taskId ? ` for task ${next.taskId}` : ''}. (Approvals always remain user-only.)`,
            };
          },
        }),
        cmdCtx.commands.register({
          name: 'handoff',
          description: 'Save a handoff note to the active Agent Bridge task for seamless switching to Codex/Antigravity',
          input: { hint: '[task_id] <handoff note>' },
          handler: async ({ agent, rawInput, signal }) => {
            const raw = String(rawInput ?? '').trim();
            if (!raw) return { kind: 'error', text: 'Usage: /handoff [task_id] <concise progress summary>' };
            try {
              const status = await bridge.request('GET', '/api/status', undefined, signal);
              const boundTaskId = agent?.id ? watch.getPolicy(agent.id).taskId : '';
              const taskSessions = (status.sessions ?? []).filter((s) => s.task_id);
              if (taskSessions.length === 0) {
                return { kind: 'error', text: 'No active task-bound worker session found to attach handoff note.' };
              }
              let targetTaskId = boundTaskId;
              let note = raw;
              const firstTok = raw.split(/\s+/, 1)[0];
              if (taskSessions.some((s) => s.task_id === firstTok)) {
                targetTaskId = firstTok;
                note = raw.slice(firstTok.length).trim();
                if (!note) return { kind: 'error', text: 'Usage: /handoff <task_id> <concise progress summary>' };
              }
              const uniqueTasks = [...new Set(taskSessions.map((s) => s.task_id))];
              if (!targetTaskId) {
                if (uniqueTasks.length === 1) {
                  targetTaskId = uniqueTasks[0];
                } else {
                  return {
                    kind: 'error',
                    text: `Multiple active tasks — specify task_id (${uniqueTasks.join(', ')}): /handoff <task_id> <note>`,
                  };
                }
              }
              const session = taskSessions.find((s) => s.task_id === targetTaskId);
              if (!session) {
                return { kind: 'error', text: `No active session found for task ${targetTaskId}.` };
              }
              await bridge.request(
                'POST',
                '/api/inspect',
                { session_id: session.id, handoff_note: note, user_agent: 'dsh', lines: 10 },
                signal,
              );
              return { kind: 'success', text: `Saved handoff note to task ${session.task_id} (via ${session.id}).` };
            } catch (err) {
              return { kind: 'error', text: err?.message || String(err) };
            }
          },
        }),
      ];
      return () => {
        for (const d of disposers) {
          try { d(); } catch { /* noop */ }
        }
      };
    }, 'agent-bridge: slash commands');
  });
}
