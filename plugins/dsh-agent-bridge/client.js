window.__ModuleLoader__.load({
  id: '@local/dsh-agent-bridge',
  factory(require) {
    const React = require('react');
    const { useState, useEffect, useRef, useMemo } = React;
    const h = React.createElement;

    const PLUGIN_ID = '@local/dsh-agent-bridge';
    const TAB_KIND = 'agent-bridge-fleet';
    const STYLE_ID = 'ab-dsh-workbench-styles';

    const STATE_RANK = {
      needs_approval: 0,
      needs_input: 1,
      failed: 2,
      working: 3,
      starting: 4,
      idle: 5,
      exited: 6,
    };

    const CSS_TEXT = `
      .ab-pill {
        display: inline-flex; align-items: center; gap: 6px;
        height: 28px; padding: 0 11px; border-radius: 999px;
        border: 1px solid var(--dsw-alias-border-subtle, rgba(128,128,128,0.28));
        background: var(--dsw-alias-bg-surface, transparent);
        color: var(--dsw-alias-text-primary, inherit);
        font-size: 12px; font-weight: 500; cursor: pointer;
        white-space: nowrap; transition: background 120ms ease, border-color 120ms ease;
      }
      .ab-pill:hover { background: var(--dsw-alias-bg-hover, rgba(128,128,128,0.12)); }
      .ab-pill.ab-alert {
        border-color: var(--dsw-alias-warning-border, #f59e0b);
        background: var(--dsw-alias-warning-bg, rgba(245,158,11,0.12));
      }
      .ab-dot {
        width: 7px; height: 7px; border-radius: 50%; flex-shrink: 0;
        background: var(--dsw-alias-text-tertiary, #94a3b8);
      }
      .ab-dot.working, .ab-dot.starting { background: #3b82f6; }
      .ab-dot.needs_approval, .ab-dot.needs_input { background: #f59e0b; }
      .ab-dot.failed { background: #ef4444; }
      .ab-dot.idle { background: #10b981; }
      .ab-dot.exited { background: #94a3b8; }

      .ab-urgent-bar {
        display: flex; flex-direction: column; gap: 8px;
        padding: 10px 12px; margin-bottom: 8px; border-radius: 10px;
        border: 1px solid var(--dsw-alias-warning-border, rgba(245,158,11,0.55));
        background: var(--dsw-alias-bg-elevated, var(--dsw-alias-bg-surface, rgba(245,158,11,0.06)));
        color: var(--dsw-alias-text-primary, inherit);
        font-size: 13px;
      }
      .ab-urgent-bar.ab-failed {
        border-color: var(--dsw-alias-danger-border, rgba(239,68,68,0.55));
      }

      .ab-row { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; }
      .ab-between { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
      .ab-grow { flex: 1 1 auto; min-width: 0; }
      .ab-ellipsis { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
      .ab-muted { color: var(--dsw-alias-text-secondary, #64748b); font-size: 12px; }

      .ab-btn {
        display: inline-flex; align-items: center; justify-content: center; gap: 4px;
        height: 28px; padding: 0 10px; border-radius: 7px; font-size: 12px; font-weight: 500;
        border: 1px solid var(--dsw-alias-border-subtle, rgba(128,128,128,0.28));
        background: var(--dsw-alias-bg-surface, transparent);
        color: var(--dsw-alias-text-primary, inherit);
        cursor: pointer; white-space: nowrap; transition: background 100ms ease;
      }
      .ab-btn.sm { height: 24px; padding: 0 8px; font-size: 11px; }
      .ab-btn:hover:not(:disabled) { background: var(--dsw-alias-bg-hover, rgba(128,128,128,0.1)); }
      .ab-btn:disabled { opacity: 0.45; cursor: not-allowed; }
      .ab-btn.primary {
        background: var(--dsw-alias-accent-bg, #2563eb);
        border-color: var(--dsw-alias-accent-bg, #2563eb);
        color: #ffffff;
      }
      .ab-btn.primary:hover:not(:disabled) { opacity: 0.92; background: var(--dsw-alias-accent-bg, #2563eb); }
      .ab-btn.warn { border-color: rgba(245,158,11,0.6); color: #b45309; }
      .ab-btn.danger { border-color: rgba(239,68,68,0.55); color: #dc2626; }
      .ab-btn.active {
        background: var(--dsw-alias-bg-selected, rgba(37,99,235,0.12));
        border-color: var(--dsw-alias-accent-border, rgba(37,99,235,0.45));
      }

      .ab-input, .ab-select, .ab-textarea {
        width: 100%; box-sizing: border-box;
        padding: 7px 10px; border-radius: 7px; font-size: 12px;
        border: 1px solid var(--dsw-alias-border-subtle, rgba(128,128,128,0.3));
        background: var(--dsw-alias-bg-input, var(--dsw-alias-bg-surface, transparent));
        color: var(--dsw-alias-text-primary, inherit);
        font-family: inherit;
      }

      .ab-wb {
        position: relative; display: flex; flex-direction: column; height: 100%; min-height: 0;
        color: var(--dsw-alias-text-primary, inherit);
        font-size: var(--dsh-content-font-size, 13px);
      }
      .ab-wb-header {
        display: flex; align-items: center; justify-content: space-between; gap: 8px;
        padding: 8px 12px; flex-shrink: 0;
        border-bottom: 1px solid var(--dsw-alias-border-subtle, rgba(128,128,128,0.18));
      }
      .ab-space-title {
        display: inline-flex; align-items: center; gap: 6px;
        font-size: 13px; font-weight: 600; min-width: 0;
      }

      .ab-tabbar {
        display: flex; align-items: center; gap: 4px;
        padding: 6px 10px 0; overflow-x: auto; flex-shrink: 0;
        border-bottom: 1px solid var(--dsw-alias-border-subtle, rgba(128,128,128,0.18));
      }
      .ab-tab {
        display: inline-flex; align-items: center; gap: 6px;
        padding: 7px 11px; border: none; border-bottom: 2px solid transparent;
        background: transparent; color: var(--dsw-alias-text-secondary, #64748b);
        font-size: 12px; font-weight: 500; cursor: pointer; white-space: nowrap;
        border-radius: 6px 6px 0 0; transition: color 100ms ease, background 100ms ease;
      }
      .ab-tab:hover { background: var(--dsw-alias-bg-hover, rgba(128,128,128,0.08)); color: var(--dsw-alias-text-primary, inherit); }
      .ab-tab.active {
        color: var(--dsw-alias-text-primary, inherit); font-weight: 600;
        border-bottom-color: var(--dsw-alias-accent-bg, #2563eb);
        background: var(--dsw-alias-bg-subtle, rgba(37,99,235,0.06));
      }
      .ab-tab-sub { font-size: 10px; opacity: 0.7; }

      .ab-wb-main {
        flex: 1 1 auto; min-height: 0; display: flex; flex-direction: column;
        padding: 10px 12px; gap: 10px; overflow: hidden;
      }
      .ab-approval-card {
        display: flex; flex-direction: column; gap: 8px; padding: 10px 12px;
        border-radius: 9px; flex-shrink: 0;
        border: 1px solid var(--dsw-alias-warning-border, rgba(245,158,11,0.55));
        background: var(--dsw-alias-warning-bg, rgba(245,158,11,0.08));
      }
      .ab-screen-wrap {
        flex: 1 1 auto; min-height: 140px; display: flex; flex-direction: column;
        border: 1px solid var(--dsw-alias-border-subtle, rgba(128,128,128,0.2));
        border-radius: 9px; overflow: hidden;
        background: var(--dsw-alias-bg-code, rgba(15,23,42,0.04));
      }
      .ab-screen-bar {
        display: flex; align-items: center; justify-content: space-between; gap: 8px;
        padding: 6px 10px; flex-shrink: 0;
        border-bottom: 1px solid var(--dsw-alias-border-subtle, rgba(128,128,128,0.16));
        background: var(--dsw-alias-bg-subtle, rgba(128,128,128,0.04));
      }
      .ab-pre {
        margin: 0; padding: 10px 12px; flex: 1 1 auto; overflow: auto;
        font-family: var(--dsh-font-family-code, ui-monospace, SFMono-Regular, Menlo, monospace);
        font-size: var(--dsh-code-font-size, 12px);
        line-height: 1.5; white-space: pre-wrap; word-break: break-word;
        color: var(--dsw-alias-text-primary, inherit);
      }
      .ab-pre.compact { max-height: 150px; border-radius: 6px; padding: 8px 10px; background: var(--dsw-alias-bg-code, rgba(15,23,42,0.05)); }

      .ab-wb-actions {
        display: flex; align-items: center; justify-content: space-between; gap: 8px;
        flex-wrap: wrap; flex-shrink: 0;
      }
      .ab-wb-footer {
        display: flex; align-items: center; gap: 8px; padding: 8px 12px; flex-shrink: 0;
        border-top: 1px solid var(--dsw-alias-border-subtle, rgba(128,128,128,0.18));
      }

      .ab-popover {
        position: absolute; top: 44px; right: 12px; z-index: 40; width: 276px;
        padding: 12px; border-radius: 10px; display: flex; flex-direction: column; gap: 10px;
        border: 1px solid var(--dsw-alias-border-subtle, rgba(128,128,128,0.28));
        background: var(--dsw-alias-bg-elevated, var(--dsw-alias-bg-surface, #ffffff));
        box-shadow: 0 10px 28px rgba(0,0,0,0.16);
      }
      .ab-pop-section { display: flex; flex-direction: column; gap: 6px; }
      .ab-pop-label { font-size: 11px; font-weight: 600; color: var(--dsw-alias-text-secondary, #64748b); }
      .ab-divider { height: 1px; background: var(--dsw-alias-border-subtle, rgba(128,128,128,0.18)); }

      .ab-empty {
        flex: 1 1 auto; display: flex; flex-direction: column; align-items: center; justify-content: center;
        gap: 10px; padding: 28px 20px; text-align: center;
      }
      .ab-start-panel {
        padding: 12px; display: flex; flex-direction: column; gap: 8px; flex-shrink: 0;
        border-bottom: 1px solid var(--dsw-alias-border-subtle, rgba(128,128,128,0.2));
        background: var(--dsw-alias-bg-subtle, rgba(128,128,128,0.04));
      }
      .ab-toast {
        position: absolute; bottom: 58px; left: 50%; transform: translateX(-50%);
        z-index: 50; max-width: 90%; padding: 7px 12px; border-radius: 8px;
        font-size: 12px; font-weight: 500;
        background: rgba(15, 23, 42, 0.92); color: #f8fafc;
        box-shadow: 0 6px 18px rgba(0,0,0,0.2);
      }
      .ab-toast.err { background: rgba(185, 28, 28, 0.94); color: #ffffff; }
      .ab-badge {
        display: inline-flex; align-items: center; padding: 1px 6px; border-radius: 999px;
        font-size: 11px; font-weight: 500;
        border: 1px solid var(--dsw-alias-border-subtle, rgba(128,128,128,0.28));
      }
      .ab-badge.warn { border-color: rgba(245,158,11,0.65); color: #d97706; }
      .ab-badge.err { border-color: rgba(239,68,68,0.65); color: #dc2626; }
      .ab-timeline { display: flex; flex-direction: column; gap: 6px; padding: 10px 12px; overflow: auto; flex: 1 1 auto; }
      .ab-timeline-item {
        display: flex; align-items: baseline; gap: 8px; font-size: 12px;
        padding: 5px 8px; border-radius: 6px;
        background: var(--dsw-alias-bg-subtle, rgba(128,128,128,0.06));
      }
      .ab-tool-card {
        border: 1px solid var(--dsw-alias-border-subtle, rgba(128,128,128,0.22));
        border-radius: 8px; padding: 7px 10px; margin: 4px 0; font-size: 12px;
        background: var(--dsw-alias-bg-surface, transparent);
      }
      .ab-tool-head {
        display: flex; align-items: center; justify-content: space-between; gap: 8px;
        cursor: pointer; user-select: none;
      }
    `;

    function sleepWithAbort(ms, signal) {
      return new Promise((resolve) => {
        if (signal?.aborted) { resolve(); return; }
        const onAbort = () => { clearTimeout(timer); resolve(); };
        const timer = setTimeout(() => {
          signal?.removeEventListener('abort', onAbort);
          resolve();
        }, ms);
        signal?.addEventListener('abort', onAbort, { once: true });
      });
    }

    function resolveApiUrl(subpath) {
      if (globalThis.__DSH_TRANSPORT__?.fetch) return `api/agent-bridge/${subpath}`;
      if (typeof location !== 'undefined' && (location.protocol === 'http:' || location.protocol === 'https:')) {
        return `/api/agent-bridge/${subpath}`;
      }
      return `api/agent-bridge/${subpath}`;
    }

    function baseName(p) {
      const clean = String(p || '').trim().replace(/\/+$/, '');
      if (!clean) return '';
      const parts = clean.split('/');
      return parts[parts.length - 1] || clean;
    }

    function matchesWorkspacePath(sessionCwd, workspaceCwd) {
      const ws = String(workspaceCwd || '').trim().replace(/\/+$/, '');
      const sc = String(sessionCwd || '').trim().replace(/\/+$/, '');
      if (!ws || !sc) return false;
      if (sc === ws) return true;
      if (sc.startsWith(ws + '/')) return true;
      if (sc.startsWith(ws + '.worktrees/')) return true;
      return false;
    }

    function sortSessions(sessions) {
      return [...(sessions || [])].sort((a, b) => {
        const ra = STATE_RANK[a.state] ?? 9;
        const rb = STATE_RANK[b.state] ?? 9;
        if (ra !== rb) return ra - rb;
        return (b.updated_at || 0) - (a.updated_at || 0);
      });
    }

    function filterSpaceSessions(snap, workspaceCwd) {
      const all = sortSessions(snap.sessions || []);
      if (snap.showAllSpaces || !workspaceCwd) {
        return all;
      }
      const ownedSess = new Set(snap.space?.ownedSessionIds || []);
      const ownedTasks = new Set(snap.space?.ownedTaskIds || []);
      return all.filter((s) => {
        if (ownedSess.has(s.id)) return true;
        if (s.task_id && ownedTasks.has(s.task_id)) return true;
        return matchesWorkspacePath(s.cwd, workspaceCwd);
      });
    }

    function stateLabel(st, zh) {
      if (!zh) return st;
      switch (st) {
        case 'needs_approval': return '待审批';
        case 'needs_input': return '待回复';
        case 'failed': return '报错';
        case 'working': return '运行中';
        case 'starting': return '启动中';
        case 'idle': return '空闲';
        case 'exited': return '已退出';
        default: return st;
      }
    }

    function relTime(ms, zh) {
      if (!ms) return '';
      const sec = Math.max(0, Math.floor((Date.now() - ms) / 1000));
      if (sec < 60) return zh ? `${sec}秒前` : `${sec}s`;
      const min = Math.floor(sec / 60);
      if (min < 60) return zh ? `${min}分钟前` : `${min}m`;
      return zh ? `${Math.floor(min / 60)}小时前` : `${Math.floor(min / 60)}h`;
    }

    async function copyText(text) {
      if (!text) return false;
      try {
        if (navigator.clipboard && navigator.clipboard.writeText) {
          await navigator.clipboard.writeText(text);
          return true;
        }
      } catch {
        // Fallback below.
      }
      try {
        const ta = document.createElement('textarea');
        ta.value = text;
        ta.style.position = 'fixed';
        ta.style.opacity = '0';
        document.body.appendChild(ta);
        ta.select();
        const ok = document.execCommand('copy');
        document.body.removeChild(ta);
        return ok;
      } catch {
        return false;
      }
    }

    function createWorkbenchStore(ctx) {
      let state = {
        connected: false,
        offlineError: '',
        managers: [],
        tasks: [],
        sessions: [],
        watch: { mode: 'quiet', taskId: '', activeTasks: {}, autoWakeCount: 0, maxAutoWakeups: 3 },
        space: { ownedSessionIds: [], ownedTaskIds: [] },
        selectedBySpace: {}, // spaceKey -> sessionId
        showAllSpaces: false,
        lang: 'zh', // Default to intuitive Chinese; switchable to 'en' in gear menu
        dockVisible: false,
        dismissedFailed: {},
        drafts: {},
        conflicts: {},
        inspectCache: {},
        toast: null, // { text, isError, id }
      };

      const listeners = new Set();
      let refreshSeq = 0;
      let debounceTimer = null;
      let toastTimer = null;
      let activeDshSessionId = '';
      let activeWorkspaceCwd = '';
      let dockMountCount = 0;

      const emit = () => {
        for (const fn of listeners) {
          try { fn(); } catch { /* noop */ }
        }
      };

      const setState = (patch) => {
        state = { ...state, ...patch };
        emit();
      };

      const showToast = (text, isError = false) => {
        if (toastTimer) clearTimeout(toastTimer);
        const id = Date.now() + Math.random();
        setState({ toast: { text, isError, id } });
        toastTimer = setTimeout(() => {
          toastTimer = null;
          setState({ toast: null });
        }, isError ? 4200 : 2600);
      };

      const rpc = async (endpoint, payload = {}) => {
        const doFetch = globalThis.__DSH_TRANSPORT__?.fetch ?? globalThis.fetch.bind(globalThis);
        const resp = await doFetch(resolveApiUrl('rpc'), {
          method: 'POST',
          headers: { 'content-type': 'application/json' },
          body: JSON.stringify({ method: endpoint, payload }),
        });
        if (!resp.ok) throw new Error(`HTTP ${resp.status} (${endpoint})`);
        const res = await resp.json();
        if (!res || !res.ok) {
          const err = new Error(res?.error?.message || `RPC ${endpoint} failed`);
          err.code = res?.error?.code || 'rpc/error';
          err.details = res?.error?.details;
          throw err;
        }
        return res.value;
      };

      const currentSpaceKey = (cwd) => (state.showAllSpaces ? '__ALL__' : (cwd || activeWorkspaceCwd || '__ALL__'));

      const getSelectedSessionId = (spaceSessions, cwd) => {
        const key = currentSpaceKey(cwd);
        const saved = state.selectedBySpace[key];
        if (saved && spaceSessions.some((s) => s.id === saved)) return saved;
        return spaceSessions[0]?.id || '';
      };

      const inspectSession = async (sessionId, lines = 40, extra = {}) => {
        if (!sessionId) return null;
        const out = await rpc('agentBridge/inspect', { sessionId, lines, ...extra });
        setState({
          inspectCache: { ...state.inspectCache, [sessionId]: out },
        });
        return out;
      };

      const refresh = async () => {
        const seq = ++refreshSeq;
        try {
          const data = await rpc('agentBridge/status', {
            dshSessionId: activeDshSessionId,
            workspaceCwd: activeWorkspaceCwd,
            progress: true,
          });
          if (seq !== refreshSeq) return data;
          const prevById = new Map(state.sessions.map((s) => [s.id, s]));
          const sessions = sortSessions(data.sessions || []);
          setState({
            connected: true,
            offlineError: '',
            managers: data.managers || [],
            tasks: data.tasks || [],
            sessions,
            watch: data.watch || state.watch,
            space: data.space || state.space,
          });
          if (dockMountCount > 0) {
            const spaceList = filterSpaceSessions(state, activeWorkspaceCwd);
            const selId = getSelectedSessionId(spaceList, activeWorkspaceCwd);
            if (selId) {
              const prev = prevById.get(selId);
              const next = sessions.find((s) => s.id === selId);
              if (
                next &&
                (!state.inspectCache[selId] ||
                  !prev ||
                  prev.state !== next.state ||
                  prev.updated_at !== next.updated_at)
              ) {
                void inspectSession(selId, 40).catch(() => {});
              }
            }
          }
          return data;
        } catch (err) {
          if (seq !== refreshSeq) return null;
          setState({ connected: false, offlineError: err?.message || String(err) });
          return null;
        }
      };

      const scheduleRefresh = () => {
        if (debounceTimer) return;
        debounceTimer = setTimeout(() => {
          debounceTimer = null;
          void refresh();
        }, 150);
      };

      const selectSession = (sessionId, cwd) => {
        const key = currentSpaceKey(cwd);
        setState({ selectedBySpace: { ...state.selectedBySpace, [key]: sessionId } });
        if (sessionId) void inspectSession(sessionId, 40).catch(() => {});
      };

      const approveSession = async (sessionId, decision, expectedScreenHash) => {
        const zh = state.lang === 'zh';
        try {
          const res = await rpc('agentBridge/approve', {
            sessionId,
            decision,
            expectedScreenHash,
          });
          const nextConflicts = { ...state.conflicts };
          delete nextConflicts[sessionId];
          // Optimistically transition this session out of needs_approval immediately so
          // the approval box disappears without waiting for the backend poll round-trip.
          const optimisticSessions = state.sessions.map((s) =>
            s.id === sessionId ? { ...s, state: 'working', alert: undefined, screen_hash: '' } : s,
          );
          setState({ conflicts: nextConflicts, sessions: optimisticSessions });
          const decisionText =
            decision === 'approve_once' ? (zh ? '已允许一次' : 'Approved once')
              : decision === 'approve_session' ? (zh ? '已本会话允许' : 'Allowed for session')
                : (zh ? '已拒绝' : 'Denied');
          showToast(decisionText);
          await refresh();
          void inspectSession(sessionId, 40).catch(() => {});
          return { ok: true, res };
        } catch (err) {
          const fresh = err?.details?.data;
          if (fresh && (fresh.fresh_screen || fresh.screen_hash)) {
            setState({
              conflicts: {
                ...state.conflicts,
                [sessionId]: {
                  screenHash: fresh.screen_hash || '',
                  freshScreen: fresh.fresh_screen || '',
                  attachCmd: fresh.attach_cmd || '',
                  message: err.message,
                },
              },
            });
            showToast(zh ? '终端画面已变化，请确认最新画面后再点' : 'Screen changed — review fresh screen', true);
          } else {
            showToast(err?.message || String(err), true);
          }
          return { ok: false, error: err?.message || String(err) };
        }
      };

      const sendInput = async (sessionId, text) => {
        const zh = state.lang === 'zh';
        const clean = String(text || '').trim();
        if (!clean) return;
        try {
          await rpc('agentBridge/send', { sessionId, text: clean });
          const nextDrafts = { ...state.drafts };
          delete nextDrafts[sessionId];
          setState({ drafts: nextDrafts });
          showToast(zh ? '已发送指令' : 'Instruction sent');
          await refresh();
          void inspectSession(sessionId, 40).catch(() => {});
        } catch (err) {
          showToast(err?.message || String(err), true);
          throw err;
        }
      };

      const startWorker = async (input) => {
        const zh = state.lang === 'zh';
        const out = await rpc('agentBridge/start', {
          ...input,
          dshSessionId: activeDshSessionId,
        });
        showToast(zh ? `已启动 ${input.worker}` : `Started ${input.worker}`);
        await refresh();
        if (out?.session_id) {
          selectSession(out.session_id, activeWorkspaceCwd);
        }
        return out;
      };

      const stopSession = async (sessionId) => {
        const zh = state.lang === 'zh';
        await rpc('agentBridge/inspect', { sessionId, stop: true, lines: 40 });
        showToast(zh ? '已发送中断信号' : 'Interrupt sent');
        await refresh();
        void inspectSession(sessionId, 40).catch(() => {});
      };

      const saveHandoff = async (sessionId, handoffNote) => {
        const zh = state.lang === 'zh';
        await rpc('agentBridge/inspect', { sessionId, handoffNote, lines: 25 });
        showToast(zh ? '已保存跨端交接备注' : 'Handoff note saved');
        await refresh();
      };

      const setWatch = async (patch) => {
        const zh = state.lang === 'zh';
        if (!activeDshSessionId) {
          showToast(zh ? '当前窗口尚未绑定会话，无法修改同步模式' : 'No active DSH session', true);
          return;
        }
        const nextWatch = await rpc('agentBridge/watchConfig', {
          dshSessionId: activeDshSessionId,
          cwd: activeWorkspaceCwd,
          ...patch,
        });
        setState({ watch: nextWatch });
        const modeText =
          nextWatch.mode === 'active' ? (zh ? '已切换：全部完成/报错自动汇报' : 'Watch: Active')
            : nextWatch.mode === 'off' ? (zh ? '已关闭后台同步' : 'Watch: Off')
              : (zh ? '已切换：静默同步（不额外消耗回合）' : 'Watch: Quiet');
        showToast(modeText);
      };

      const feedToAgent = async (sessionId, instruction) => {
        const zh = state.lang === 'zh';
        const res = await rpc('agentBridge/feedToAgent', {
          dshSessionId: activeDshSessionId,
          sessionId,
          instruction,
        });
        if (res?.sent) {
          showToast(zh ? '已发给左侧 DeepSeek 分析' : 'Sent to DeepSeek conversation');
        } else if (res?.promptText) {
          const ok = await copyText(res.promptText);
          showToast(
            ok
              ? (zh ? '当前为新建空白页，已复制诊断现场到剪贴板，粘贴发送即可' : 'Copied worker context — paste into composer to start')
              : (zh ? '请先在左侧发送一条消息激活对话' : 'Send a message first to activate session'),
          );
        }
      };

      const openDockAndSelect = (sessionId, cwd) => {
        if (sessionId) selectSession(sessionId, cwd);
        try {
          ctx.sidebarRight?.openTab?.(TAB_KIND);
        } catch { /* noop */ }
      };

      const startStreaming = () => {
        const ac = new AbortController();
        let lastEventId = '';
        let retryMs = 1500;
        const doFetch = globalThis.__DSH_TRANSPORT__?.fetch ?? globalThis.fetch.bind(globalThis);
        const eventsUrl = resolveApiUrl('events');

        const consume = async () => {
          while (!ac.signal.aborted) {
            let reader = null;
            try {
              const headers = { Accept: 'text/event-stream' };
              if (lastEventId) headers['Last-Event-ID'] = lastEventId;
              const resp = await doFetch(eventsUrl, { method: 'GET', headers, signal: ac.signal });
              if (!resp.ok || !resp.body) throw new Error(`HTTP ${resp.status}`);
              retryMs = 1500;
              void refresh();
              reader = resp.body.getReader();
              const decoder = new TextDecoder();
              let buf = '';
              while (!ac.signal.aborted) {
                const { value, done } = await reader.read();
                if (done) break;
                buf += decoder.decode(value, { stream: true });
                let nl;
                while ((nl = buf.indexOf('\n')) !== -1) {
                  let line = buf.slice(0, nl);
                  buf = buf.slice(nl + 1);
                  if (line.endsWith('\r')) line = line.slice(0, -1);
                  if (line.startsWith('id:')) lastEventId = line.slice(3).trim();
                  else if (line.startsWith('data:')) scheduleRefresh();
                }
              }
            } catch (err) {
              if (!ac.signal.aborted) {
                setState({ connected: false, offlineError: err?.message || 'Daemon event stream disconnected' });
              }
            } finally {
              if (reader) {
                try { await reader.cancel(); } catch { /* noop */ }
                try { reader.releaseLock(); } catch { /* noop */ }
              }
            }
            if (ac.signal.aborted) break;
            await sleepWithAbort(retryMs, ac.signal);
            retryMs = Math.min(retryMs * 2, 15000);
          }
        };

        void refresh();
        void consume();

        // Refresh live terminal screen every 2.5s ONLY while workbench tab is mounted and a worker in this space is active.
        const pollTimer = setInterval(() => {
          if (dockMountCount <= 0 || !state.connected) return;
          const spaceList = filterSpaceSessions(state, activeWorkspaceCwd);
          const selId = getSelectedSessionId(spaceList, activeWorkspaceCwd);
          const sel = spaceList.find((s) => s.id === selId);
          if (sel && (sel.state === 'working' || sel.state === 'starting' || sel.state === 'needs_approval')) {
            void inspectSession(sel.id, 40).catch(() => {});
          }
          if (spaceList.some((s) => s.state === 'working' || s.state === 'starting')) {
            void refresh();
          }
        }, 2500);

        return () => {
          ac.abort();
          clearInterval(pollTimer);
          if (debounceTimer) clearTimeout(debounceTimer);
          if (toastTimer) clearTimeout(toastTimer);
        };
      };

      return {
        getSnapshot: () => state,
        subscribe: (fn) => {
          listeners.add(fn);
          return () => listeners.delete(fn);
        },
        setActiveSpaceContext: (sessionId, cwd) => {
          let changed = false;
          if (sessionId && sessionId !== activeDshSessionId) {
            activeDshSessionId = sessionId;
            changed = true;
          }
          if (cwd !== undefined && cwd !== activeWorkspaceCwd) {
            activeWorkspaceCwd = cwd;
            changed = true;
          }
          if (changed) void refresh();
        },
        trackDockMount: (mounted) => {
          dockMountCount = Math.max(0, dockMountCount + (mounted ? 1 : -1));
          setState({ dockVisible: dockMountCount > 0 });
        },
        setShowAllSpaces: (v) => setState({ showAllSpaces: Boolean(v) }),
        setLang: (lang) => setState({ lang: lang === 'en' ? 'en' : 'zh' }),
        setDraft: (sessionId, text) => setState({ drafts: { ...state.drafts, [sessionId]: text } }),
        dismissFailed: (sessionId) => setState({ dismissedFailed: { ...state.dismissedFailed, [sessionId]: true } }),
        getSelectedSessionId,
        selectSession,
        showToast,
        refresh,
        inspectSession,
        approveSession,
        sendInput,
        startWorker,
        stopSession,
        saveHandoff,
        setWatch,
        feedToAgent,
        openDockAndSelect,
        startStreaming,
      };
    }

    function useWorkbench(store) {
      const [snap, setSnap] = useState(() => store.getSnapshot());
      useEffect(() => {
        setSnap(store.getSnapshot());
        return store.subscribe(() => setSnap(store.getSnapshot()));
      }, [store]);
      return snap;
    }

    // Hook-safe adapter reading DSH's exact sessionId + workspace cwd from props.useSessions
    // (verified in @deepseek-ai/dsh-client-ui-sidebar-files/src/client/FilesBody.tsx).
    function withSpaceContext(Inner) {
      function WithSessionsHook(props) {
        const sid = props.sessionId || '';
        const cwd = props.useSessions((s) => s?.byId?.[sid]?.cwd || '');
        return h(Inner, { ...props, resolvedSessionId: sid, resolvedCwd: props.cwd || cwd || '' });
      }
      return function SpaceContextWrapper(props) {
        if (typeof props?.useSessions === 'function') {
          return h(WithSessionsHook, props);
        }
        return h(Inner, { ...props, resolvedSessionId: props?.sessionId || '', resolvedCwd: props?.cwd || '' });
      };
    }

    // ---- L1: Space-Scoped Status Pill (in Header & Blank New Session Hero) ----
    function makeSpacePill(store) {
      return withSpaceContext(function SpaceStatusPill(props) {
        const snap = useWorkbench(store);
        const zh = snap.lang === 'zh';
        const sid = props.resolvedSessionId;
        const cwd = props.resolvedCwd;

        useEffect(() => {
          store.setActiveSpaceContext(sid, cwd);
        }, [sid, cwd]);

        const spaceSessions = useMemo(() => filterSpaceSessions(snap, cwd), [snap, cwd]);
        const alerts = spaceSessions.filter(
          (s) => s.state === 'needs_approval' || s.state === 'needs_input' || s.state === 'failed',
        );
        const working = spaceSessions.filter((s) => s.state === 'working' || s.state === 'starting');

        let dotClass = 'ab-dot';
        let label = zh ? '工作台' : 'Workbench';
        if (!snap.connected) {
          label = zh ? '工作台 · 离线' : 'Workbench · Off';
        } else if (alerts.length > 0) {
          dotClass = alerts.some((a) => a.state === 'failed') ? 'ab-dot failed' : 'ab-dot needs_approval';
          label = zh ? `工作台 · ${alerts.length} 待处理` : `Workbench · ${alerts.length} alert`;
        } else if (working.length > 0) {
          dotClass = 'ab-dot working';
          label = zh ? `工作台 · ${working.length} 运行中` : `Workbench · ${working.length}`;
        } else if (spaceSessions.length > 0) {
          dotClass = 'ab-dot idle';
          label = zh ? `工作台 · ${spaceSessions.length}` : `Workbench · ${spaceSessions.length}`;
        }

        return h(
          'button',
          {
            type: 'button',
            className: `ab-pill${alerts.length > 0 ? ' ab-alert' : ''}`,
            title: zh ? '打开当前项目的工作 Agent 工作台' : 'Open workspace agent workbench',
            onClick: () => store.openDockAndSelect(alerts[0]?.id || spaceSessions[0]?.id || '', cwd),
          },
          h('span', { className: dotClass }),
          h('span', null, label),
        );
      });
    }

    // ---- L2: Space-Scoped Urgent Alert Bar (auto-hides when L3 Workbench is already viewing it) ----
    function makeUrgentAlertBar(store) {
      return withSpaceContext(function SpaceUrgentBar(props) {
        const snap = useWorkbench(store);
        const zh = snap.lang === 'zh';
        const sid = props.resolvedSessionId;
        const cwd = props.resolvedCwd;
        const [idx, setIdx] = useState(0);
        const [busy, setBusy] = useState(false);
        const [shownUrgent, setShownUrgent] = useState(null); // { sessionId, hash, excerpt }

        useEffect(() => {
          store.setActiveSpaceContext(sid, cwd);
        }, [sid, cwd]);

        const spaceSessions = useMemo(() => filterSpaceSessions(snap, cwd), [snap, cwd]);
        const alerts = useMemo(
          () =>
            spaceSessions.filter(
              (s) =>
                s.state === 'needs_approval' ||
                s.state === 'needs_input' ||
                (s.state === 'failed' && !snap.dismissedFailed[s.id]),
            ),
          [spaceSessions, snap.dismissedFailed],
        );

        const cur = alerts.length > 0 ? alerts[idx % alerts.length] : null;
        const curConflict = cur ? snap.conflicts[cur.id] : null;
        const curLatestHash = cur ? (curConflict?.screenHash || cur.screen_hash || '') : '';
        const curLatestExcerpt = cur ? (curConflict?.freshScreen || cur.alert?.excerpt || '') : '';

        useEffect(() => {
          if (!cur || cur.state !== 'needs_approval') {
            if (shownUrgent !== null) setShownUrgent(null);
            return;
          }
          if (!shownUrgent || shownUrgent.sessionId !== cur.id) {
            if (curLatestHash) setShownUrgent({ sessionId: cur.id, hash: curLatestHash, excerpt: curLatestExcerpt });
          } else if (curConflict?.screenHash && curConflict.screenHash !== shownUrgent.hash) {
            setShownUrgent({ sessionId: cur.id, hash: curConflict.screenHash, excerpt: curConflict.freshScreen || curLatestExcerpt });
          }
        }, [cur?.id, cur?.state, curLatestHash, curConflict?.screenHash]);

        if (!snap.connected || !cur) return null;

        const safeIdx = idx % alerts.length;
        const selectedInDock = store.getSelectedSessionId(spaceSessions, cwd);
        // Never duplicate the exact same approval card when the right Workbench is open on this worker.
        if (snap.dockVisible && selectedInDock === cur.id) return null;

        const urgentChanged = Boolean(
          cur.state === 'needs_approval' &&
          shownUrgent &&
          shownUrgent.sessionId === cur.id &&
          curLatestHash &&
          shownUrgent.hash !== curLatestHash,
        );
        const effectiveHash = shownUrgent?.hash || curLatestHash;
        const excerpt = shownUrgent?.excerpt || curLatestExcerpt;
        const draft = snap.drafts[cur.id] || '';

        const doApprove = async (decision) => {
          setBusy(true);
          await store.approveSession(cur.id, decision, effectiveHash);
          setBusy(false);
        };

        return h(
          'div',
          { className: `ab-urgent-bar${cur.state === 'failed' ? ' ab-failed' : ''}` },
          h(
            'div',
            { className: 'ab-between' },
            h(
              'div',
              { className: 'ab-row ab-grow' },
              h('span', { className: `ab-dot ${cur.state}` }),
              h('strong', null, `${cur.worker} (${cur.manager})`),
              h('span', { className: 'ab-muted' }, stateLabel(cur.state, zh)),
              cur.title ? h('span', { className: 'ab-ellipsis ab-grow ab-muted' }, cur.title) : null,
            ),
            h(
              'div',
              { className: 'ab-row' },
              alerts.length > 1
                ? h(
                    'span',
                    { className: 'ab-row' },
                    h('span', { className: 'ab-muted' }, `${safeIdx + 1}/${alerts.length}`),
                    h('button', { type: 'button', className: 'ab-btn sm', onClick: () => setIdx((safeIdx - 1 + alerts.length) % alerts.length) }, '‹'),
                    h('button', { type: 'button', className: 'ab-btn sm', onClick: () => setIdx((safeIdx + 1) % alerts.length) }, '›'),
                  )
                : null,
              h('button', { type: 'button', className: 'ab-btn sm', onClick: () => store.openDockAndSelect(cur.id, cwd) }, zh ? '在右侧查看' : 'Open'),
            ),
          ),

          excerpt ? h('pre', { className: 'ab-pre compact' }, excerpt) : null,

          cur.state === 'needs_approval'
            ? urgentChanged
              ? h(
                  'div',
                  { className: 'ab-row' },
                  h('span', { className: 'ab-muted' }, zh ? '检测到新的授权请求，旧按钮已锁定：' : 'New prompt detected — old buttons locked:'),
                  h(
                    'button',
                    {
                      type: 'button',
                      className: 'ab-btn primary',
                      onClick: () => setShownUrgent({ sessionId: cur.id, hash: curLatestHash, excerpt: curLatestExcerpt }),
                    },
                    zh ? '查看新授权' : 'Load new prompt',
                  ),
                )
              : h(
                  'div',
                  { className: 'ab-row' },
                  h('button', { type: 'button', className: 'ab-btn primary', disabled: busy || !effectiveHash, onClick: () => void doApprove('approve_once') }, zh ? '允许一次' : 'Approve once'),
                  h('button', { type: 'button', className: 'ab-btn warn', disabled: busy || !effectiveHash, onClick: () => void doApprove('approve_session') }, zh ? '本会话允许' : 'Allow session'),
                  h('button', { type: 'button', className: 'ab-btn danger', disabled: busy || !effectiveHash, onClick: () => void doApprove('deny') }, zh ? '拒绝' : 'Deny'),
                  cur.attach_cmd
                    ? h(
                        'button',
                        {
                          type: 'button',
                          className: 'ab-btn',
                          onClick: async () => {
                            await copyText(cur.attach_cmd);
                            store.showToast(zh ? `已复制：${cur.attach_cmd}` : `Copied: ${cur.attach_cmd}`);
                          },
                        },
                        zh ? '复制接管命令' : 'Copy attach',
                      )
                    : null,
                )
            : null,

          cur.state === 'needs_input'
            ? cur.alert?.category === 'auth_login' && cur.alert?.suggestions?.[0]
              ? h(
                  'div',
                  { className: 'ab-row' },
                  h(
                    'a',
                    {
                      href: cur.alert.suggestions[0],
                      target: '_blank',
                      rel: 'noopener noreferrer',
                      className: 'ab-btn primary',
                      style: { textDecoration: 'none' },
                    },
                    zh ? '在浏览器打开登录链接' : 'Open login URL',
                  ),
                  h(
                    'button',
                    {
                      type: 'button',
                      className: 'ab-btn',
                      onClick: async () => {
                        await copyText(cur.alert.suggestions[0]);
                        store.showToast(zh ? '已复制完整登录链接' : 'Copied login URL');
                      },
                    },
                    zh ? '复制链接' : 'Copy URL',
                  ),
                  h('button', { type: 'button', className: 'ab-btn danger', disabled: busy || !effectiveHash, onClick: () => void doApprove('deny') }, zh ? '取消 (Esc)' : 'Cancel (Esc)'),
                )
              : h(
                  'div',
                  { className: 'ab-row' },
                  h('input', {
                    className: 'ab-input ab-grow',
                    value: draft,
                    placeholder: zh ? '输入回复并按 Enter 发送给该工作 Agent…' : 'Type reply and press Enter…',
                    onChange: (e) => store.setDraft(cur.id, e.target.value),
                    onKeyDown: (e) => {
                      if (e.key === 'Enter' && !e.shiftKey && draft.trim()) {
                        e.preventDefault();
                        setBusy(true);
                        void store.sendInput(cur.id, draft).finally(() => setBusy(false));
                      }
                    },
                  }),
                  h(
                    'button',
                    {
                      type: 'button',
                      className: 'ab-btn primary',
                      disabled: busy || !draft.trim(),
                      onClick: () => {
                        setBusy(true);
                        void store.sendInput(cur.id, draft).finally(() => setBusy(false));
                      },
                    },
                    zh ? '发送' : 'Send',
                  ),
                )
            : null,

          cur.state === 'failed'
            ? h(
                'div',
                { className: 'ab-row' },
                h(
                  'button',
                  {
                    type: 'button',
                    className: 'ab-btn primary',
                    disabled: busy,
                    onClick: () => {
                      setBusy(true);
                      void store.feedToAgent(cur.id).finally(() => setBusy(false));
                    },
                  },
                  zh ? '交给左侧 DeepSeek 排查' : 'Ask DeepSeek',
                ),
                h('button', { type: 'button', className: 'ab-btn', onClick: () => store.dismissFailed(cur.id) }, zh ? '忽略' : 'Dismiss'),
              )
            : null,
        );
      });
    }

    // ---- L3: Right Sidebar Tab Chip Title ----
    function makeTabTitle(store) {
      return withSpaceContext(function WorkbenchTabTitle(props) {
        const snap = useWorkbench(store);
        const zh = snap.lang === 'zh';
        const spaceSessions = useMemo(
          () => filterSpaceSessions(snap, props.resolvedCwd),
          [snap, props.resolvedCwd],
        );
        const alertCount = spaceSessions.filter(
          (s) => s.state === 'needs_approval' || s.state === 'needs_input' || s.state === 'failed',
        ).length;
        return h(
          'span',
          { style: { display: 'inline-flex', alignItems: 'center', gap: '5px' } },
          h('span', null, zh ? '工作台' : 'Workbench'),
          alertCount > 0 ? h('span', { className: 'ab-badge warn' }, String(alertCount)) : null,
        );
      });
    }

    // ---- L3: Single-Space Workbench Body (Horizontal Agent Tabs + Full Live Screen) ----
    function makeWorkbenchBody(store) {
      return withSpaceContext(function SingleSpaceWorkbench(props) {
        const snap = useWorkbench(store);
        const zh = snap.lang === 'zh';
        const sid = props.resolvedSessionId;
        const cwd = props.resolvedCwd;
        const spaceName = baseName(cwd) || (zh ? '当前空间' : 'Current space');

        const [showStart, setShowStart] = useState(false);
        const [showGear, setShowGear] = useState(false);
        const [viewMode, setViewMode] = useState('terminal'); // terminal | timeline
        const [screenLines, setScreenLines] = useState(40);
        const [confirmStopId, setConfirmStopId] = useState('');
        const [handoffDraft, setHandoffDraft] = useState('');
        const [busy, setBusy] = useState(false);
        // Freeze the approval prompt hash the user actually read so background 2.5s polls
        // NEVER silently hot-swap expected_screen_hash under the user's cursor (TOCTOU guard).
        const [shownApproval, setShownApproval] = useState(null); // { sessionId, hash, excerpt }

        const [startWorkerKind, setStartWorkerKind] = useState('codex');
        const [startPrompt, setStartPrompt] = useState('');
        const [startManager, setStartManager] = useState('');
        const [startCwdOverride, setStartCwdOverride] = useState('');
        const [showStartMore, setShowStartMore] = useState(false);

        const screenPreRef = useRef(null);

        useEffect(() => {
          store.setActiveSpaceContext(sid, cwd);
        }, [sid, cwd]);

        useEffect(() => {
          store.trackDockMount(true);
          void store.refresh();
          return () => store.trackDockMount(false);
        }, []);

        const spaceSessions = useMemo(() => filterSpaceSessions(snap, cwd), [snap, cwd]);
        const selectedId = store.getSelectedSessionId(spaceSessions, cwd);
        const selected = spaceSessions.find((s) => s.id === selectedId) || null;
        const inspected = selected ? snap.inspectCache[selected.id] : null;
        const conflict = selected ? snap.conflicts[selected.id] : null;
        const steerDraft = selected ? snap.drafts[selected.id] || '' : '';

        // Fetch fresh screen whenever selected session changes.
        useEffect(() => {
          if (selected?.id) {
            void store.inspectSession(selected.id, screenLines).catch(() => {});
          }
        }, [selected?.id, screenLines]);

        // Keep terminal output scrolled to latest line on update.
        useEffect(() => {
          if (viewMode === 'terminal' && screenPreRef.current) {
            screenPreRef.current.scrollTop = screenPreRef.current.scrollHeight;
          }
        }, [inspected?.screen, viewMode]);

        // Latch the approval prompt when a session enters needs_approval; clear when it leaves.
        useEffect(() => {
          if (!selected || selected.state !== 'needs_approval') {
            if (shownApproval !== null) setShownApproval(null);
            return;
          }
          const latestHash = conflict?.screenHash || selected.screen_hash || '';
          const latestExcerpt = conflict?.freshScreen || selected.alert?.excerpt || '';
          if (!shownApproval || shownApproval.sessionId !== selected.id) {
            if (latestHash) {
              setShownApproval({ sessionId: selected.id, hash: latestHash, excerpt: latestExcerpt });
            }
          } else if (conflict?.screenHash && conflict.screenHash !== shownApproval.hash) {
            // Explicit ErrScreenChanged response updates the latched card so user sees the fresh prompt.
            setShownApproval({ sessionId: selected.id, hash: conflict.screenHash, excerpt: conflict.freshScreen || latestExcerpt });
          }
        }, [selected?.id, selected?.state, selected?.screen_hash, conflict?.screenHash]);

        const runAction = async (fn) => {
          setBusy(true);
          try {
            await fn();
          } catch (err) {
            store.showToast(err?.message || String(err), true);
          } finally {
            setBusy(false);
          }
        };

        const handleStart = async (e) => {
          e.preventDefault();
          const targetCwd = (startCwdOverride || cwd).trim();
          if (!targetCwd || !startPrompt.trim()) {
            store.showToast(zh ? '请填写任务指令和工作目录' : 'Prompt and cwd are required', true);
            return;
          }
          await runAction(async () => {
            await store.startWorker({
              worker: startWorkerKind,
              cwd: targetCwd,
              prompt: startPrompt.trim(),
              manager: startManager,
            });
            setStartPrompt('');
            setShowStart(false);
          });
        };

        const latestApprovalHash = conflict?.screenHash || selected?.screen_hash || '';
        const latestApprovalExcerpt = conflict?.freshScreen || selected?.alert?.excerpt || '';
        const approvalChanged = Boolean(
          shownApproval &&
          selected &&
          shownApproval.sessionId === selected.id &&
          latestApprovalHash &&
          shownApproval.hash !== latestApprovalHash,
        );
        const approvalExcerpt = shownApproval?.excerpt || latestApprovalExcerpt;
        const effectiveHash = shownApproval?.hash || latestApprovalHash;

        return h(
          'div',
          { className: 'ab-wb', onClick: () => { if (showGear) setShowGear(false); } },

          // Clean 1-line Header
          h(
            'div',
            { className: 'ab-wb-header' },
            h(
              'div',
              { className: 'ab-space-title ab-grow' },
              h('span', { className: `ab-dot ${snap.connected ? 'idle' : 'failed'}` }),
              h(
                'span',
                { className: 'ab-ellipsis', title: cwd || '' },
                snap.showAllSpaces
                  ? (zh ? '本机全部空间' : 'All spaces')
                  : (zh ? `空间：${spaceName}` : `Space: ${spaceName}`),
              ),
              snap.showAllSpaces
                ? h(
                    'button',
                    {
                      type: 'button',
                      className: 'ab-btn sm',
                      onClick: () => store.setShowAllSpaces(false),
                    },
                    zh ? '切回当前空间' : 'Back to space',
                  )
                : null,
            ),
            h(
              'div',
              { className: 'ab-row' },
              h(
                'button',
                {
                  type: 'button',
                  className: `ab-btn sm${showStart ? ' active' : ' primary'}`,
                  onClick: (e) => { e.stopPropagation(); setShowStart((v) => !v); setShowGear(false); },
                },
                zh ? '+ 新建 Agent' : '+ New Agent',
              ),
              h(
                'button',
                {
                  type: 'button',
                  className: `ab-btn sm${showGear ? ' active' : ''}`,
                  title: zh ? '工作台设置与低频操作' : 'Workbench settings',
                  onClick: (e) => { e.stopPropagation(); setShowGear((v) => !v); },
                },
                '⚙',
              ),
            ),
          ),

          // Gear Popover (tucks away Watch policy, Handoff note, Escape hatch, Language)
          showGear
            ? h(
                'div',
                { className: 'ab-popover', onClick: (e) => e.stopPropagation() },
                h(
                  'div',
                  { className: 'ab-pop-section' },
                  h('div', { className: 'ab-pop-label' }, zh ? '后台与左侧对话同步方式' : 'Background sync with conversation'),
                  h(
                    'div',
                    { className: 'ab-row' },
                    h('button', { type: 'button', className: `ab-btn sm${snap.watch?.mode === 'quiet' ? ' active' : ''}`, onClick: () => void runAction(() => store.setWatch({ mode: 'quiet', taskId: '' })) }, zh ? '静默同步' : 'Quiet'),
                    h('button', { type: 'button', className: `ab-btn sm${snap.watch?.mode === 'active' ? ' active' : ''}`, onClick: () => void runAction(() => store.setWatch({ mode: 'active', taskId: selected?.task_id || '' })) }, zh ? '完成自动汇报' : 'Auto-report'),
                    h('button', { type: 'button', className: `ab-btn sm${snap.watch?.mode === 'off' ? ' active' : ''}`, onClick: () => void runAction(() => store.setWatch({ mode: 'off', taskId: '' })) }, zh ? '关闭' : 'Off'),
                  ),
                  h('div', { className: 'ab-muted', style: { fontSize: '11px' } }, zh ? '静默同步不额外触发回合、不烧 Token；审批永远仅限本人点击。' : 'Quiet injects summaries with 0 extra turns; approvals are always user-only.'),
                ),
                h('div', { className: 'ab-divider' }),
                h(
                  'div',
                  { className: 'ab-pop-section' },
                  h('div', { className: 'ab-pop-label' }, zh ? '跨端交接备注（切换 Codex / Antigravity 用）' : 'Cross-agent handoff note'),
                  h(
                    'div',
                    { className: 'ab-row' },
                    h('input', {
                      className: 'ab-input ab-grow',
                      value: handoffDraft,
                      placeholder: zh ? '写下当前进度…' : 'Progress summary…',
                      onChange: (e) => setHandoffDraft(e.target.value),
                    }),
                    h(
                      'button',
                      {
                        type: 'button',
                        className: 'ab-btn sm primary',
                        disabled: busy || !selected || !handoffDraft.trim(),
                        onClick: () =>
                          void runAction(async () => {
                            await store.saveHandoff(selected.id, handoffDraft.trim());
                            setHandoffDraft('');
                            setShowGear(false);
                          }),
                      },
                      zh ? '保存' : 'Save',
                    ),
                  ),
                ),
                h('div', { className: 'ab-divider' }),
                h(
                  'div',
                  { className: 'ab-between' },
                  h('span', { style: { fontSize: '12px' } }, zh ? '临时查看本机全部空间' : 'Show all spaces'),
                  h(
                    'button',
                    {
                      type: 'button',
                      className: `ab-btn sm${snap.showAllSpaces ? ' active' : ''}`,
                      onClick: () => { store.setShowAllSpaces(!snap.showAllSpaces); setShowGear(false); },
                    },
                    snap.showAllSpaces ? (zh ? '已开启' : 'On') : (zh ? '关闭' : 'Off'),
                  ),
                ),
                h(
                  'div',
                  { className: 'ab-between' },
                  h('span', { style: { fontSize: '12px' } }, zh ? '界面语言 / Language' : 'Language'),
                  h(
                    'button',
                    {
                      type: 'button',
                      className: 'ab-btn sm',
                      onClick: () => store.setLang(zh ? 'en' : 'zh'),
                    },
                    zh ? '切换 English' : '切换中文',
                  ),
                ),
              )
            : null,

          // Inline "+ New Agent" Launch Drawer
          showStart && snap.connected
            ? h(
                'form',
                { className: 'ab-start-panel', onSubmit: handleStart },
                h(
                  'div',
                  { className: 'ab-row' },
                  h(
                    'select',
                    { className: 'ab-select', style: { width: '110px' }, value: startWorkerKind, onChange: (e) => setStartWorkerKind(e.target.value) },
                    h('option', { value: 'codex' }, 'Codex'),
                    h('option', { value: 'grok' }, 'Grok'),
                    h('option', { value: 'agy' }, 'Agy'),
                  ),
                  h('span', { className: 'ab-muted ab-ellipsis ab-grow', title: startCwdOverride || cwd }, startCwdOverride || cwd || (zh ? '请填写目录' : 'Set directory')),
                  h('button', { type: 'button', className: 'ab-btn sm', onClick: () => setShowStartMore((v) => !v) }, showStartMore ? (zh ? '收起' : 'Less') : (zh ? '后端/目录' : 'More')),
                ),
                showStartMore
                  ? h(
                      'div',
                      { className: 'ab-row' },
                      h(
                        'select',
                        { className: 'ab-select', style: { width: '120px' }, value: startManager, onChange: (e) => setStartManager(e.target.value) },
                        h('option', { value: '' }, zh ? '自动后端' : 'Auto'),
                        h('option', { value: 'herdr-core' }, 'herdr-core'),
                        h('option', { value: 'herdr' }, 'herdr'),
                        h('option', { value: 'rex' }, 'rex'),
                      ),
                      h('input', {
                        className: 'ab-input ab-grow',
                        value: startCwdOverride || cwd,
                        placeholder: zh ? '工作目录绝对路径' : 'Absolute cwd',
                        onChange: (e) => setStartCwdOverride(e.target.value),
                      }),
                    )
                  : null,
                h('textarea', {
                  className: 'ab-textarea',
                  rows: 2,
                  value: startPrompt,
                  placeholder: zh ? `在 ${spaceName} 中派发给 ${startWorkerKind} 的任务指令…` : `Instruction for ${startWorkerKind} in ${spaceName}…`,
                  onChange: (e) => setStartPrompt(e.target.value),
                }),
                h(
                  'div',
                  { className: 'ab-between' },
                  h('span', { className: 'ab-muted', style: { fontSize: '11px' } }, zh ? '启动后自动归入当前工作空间' : 'Automatically attached to this space'),
                  h(
                    'div',
                    { className: 'ab-row' },
                    h('button', { type: 'button', className: 'ab-btn sm', onClick: () => setShowStart(false) }, zh ? '取消' : 'Cancel'),
                    h('button', { type: 'submit', className: 'ab-btn sm primary', disabled: busy || !startPrompt.trim() }, zh ? '启动' : 'Launch'),
                  ),
                ),
              )
            : null,

          // Daemon Offline State
          !snap.connected
            ? h(
                'div',
                { className: 'ab-empty' },
                h('strong', null, zh ? '本机 agent-bridge daemon 未连接' : 'Local agent-bridge daemon offline'),
                h('div', { className: 'ab-muted' }, zh ? '请先在本机运行 agent-bridge daemon' : 'Start agent-bridge daemon locally'),
                h(
                  'div',
                  { className: 'ab-row' },
                  h('button', { type: 'button', className: 'ab-btn primary', onClick: () => void store.refresh() }, zh ? '重试连接' : 'Retry'),
                  h('button', { type: 'button', className: 'ab-btn', onClick: async () => { await copyText('agent-bridge daemon'); store.showToast(zh ? '已复制启动命令' : 'Copied'); } }, zh ? '复制命令' : 'Copy'),
                ),
              )
            : null,

          // Horizontal Agent Tab Bar (Herdr-style clean Space tabs)
          snap.connected && spaceSessions.length > 0
            ? h(
                'div',
                { className: 'ab-tabbar' },
                ...spaceSessions.map((s) => {
                  const isSel = selected && selected.id === s.id;
                  const shortTitle =
                    s.title && s.title !== s.worker && !s.title.startsWith(s.worker + ' (')
                      ? s.title.slice(0, 18)
                      : '';
                  return h(
                    'button',
                    {
                      key: s.id,
                      type: 'button',
                      className: `ab-tab${isSel ? ' active' : ''}`,
                      title: `${s.worker}@${s.manager} · ${stateLabel(s.state, zh)}\n${s.cwd || ''}`,
                      onClick: () => store.selectSession(s.id, cwd),
                    },
                    h('span', { className: `ab-dot ${s.state}` }),
                    h('span', null, s.worker),
                    shortTitle ? h('span', { className: 'ab-tab-sub' }, `· ${shortTitle}`) : null,
                    h('span', { className: 'ab-tab-sub' }, s.manager),
                  );
                }),
              )
            : null,

          // Empty Space State (clean & focused — zero noise from other projects)
          snap.connected && spaceSessions.length === 0
            ? h(
                'div',
                { className: 'ab-empty' },
                h('div', { style: { fontWeight: 600 } }, zh ? `「${spaceName}」当前没有运行中的工作 Agent` : `No active workers in ${spaceName}`),
                h('div', { className: 'ab-muted' }, zh ? '你可以直接在左侧让 DeepSeek 派活，或点下方按钮立即拉起一个工作 Agent。' : 'Ask DeepSeek on the left to dispatch work, or launch one directly below.'),
                h(
                  'button',
                  { type: 'button', className: 'ab-btn primary', onClick: () => setShowStart(true) },
                  zh ? '+ 在当前空间新建 Agent' : '+ Launch Agent here',
                ),
              )
            : null,

          // Main 80% Live Content Area for Selected Worker
          snap.connected && selected
            ? h(
                React.Fragment,
                null,
                h(
                  'div',
                  { className: 'ab-wb-main' },
                  // Approval Box (latched to the exact screen_hash the user read; never silently hot-swapped)
                  selected.state === 'needs_approval'
                    ? h(
                        'div',
                        { className: 'ab-approval-card' },
                        h(
                          'div',
                          { className: 'ab-between' },
                          h(
                            'strong',
                            { style: { fontSize: '12px' } },
                            approvalChanged
                              ? (zh ? '⚠ 终端已出现新的授权请求，旧卡片已锁定' : '⚠ New approval prompt detected — old card locked')
                              : conflict
                                ? (zh ? '⚠ 终端画面已变化，请确认最新内容' : '⚠ Screen changed — confirm latest prompt')
                                : (zh ? '⚠ 需要你的授权确认' : '⚠ Approval required'),
                          ),
                          h('span', { className: 'ab-muted' }, `${selected.worker}@${selected.manager}`),
                        ),
                        approvalExcerpt ? h('pre', { className: 'ab-pre compact' }, approvalExcerpt) : null,
                        approvalChanged
                          ? h(
                              'div',
                              { className: 'ab-row' },
                              h(
                                'button',
                                {
                                  type: 'button',
                                  className: 'ab-btn primary',
                                  onClick: () => setShownApproval({ sessionId: selected.id, hash: latestApprovalHash, excerpt: latestApprovalExcerpt }),
                                },
                                zh ? '查看并切换到新授权' : 'Load new prompt',
                              ),
                            )
                          : h(
                              'div',
                              { className: 'ab-row' },
                              h('button', { type: 'button', className: 'ab-btn primary', disabled: busy || !effectiveHash, onClick: () => void runAction(() => store.approveSession(selected.id, 'approve_once', effectiveHash)) }, zh ? '✓ 允许一次' : 'Approve once'),
                              h('button', { type: 'button', className: 'ab-btn warn', disabled: busy || !effectiveHash, onClick: () => void runAction(() => store.approveSession(selected.id, 'approve_session', effectiveHash)) }, zh ? '本会话允许' : 'Allow session'),
                              h('button', { type: 'button', className: 'ab-btn danger', disabled: busy || !effectiveHash, onClick: () => void runAction(() => store.approveSession(selected.id, 'deny', effectiveHash)) }, zh ? '✗ 拒绝' : 'Deny'),
                            ),
                      )
                    : null,

                  // Auth Login Action Box (when worker needs OAuth/browser login)
                  selected.state === 'needs_input' && selected.alert?.category === 'auth_login' && selected.alert?.suggestions?.[0]
                    ? h(
                        'div',
                        { className: 'ab-approval-card' },
                        h(
                          'div',
                          { className: 'ab-between' },
                          h('strong', { style: { fontSize: '12px' } }, zh ? '🔐 需要浏览器登录认证' : '🔐 Browser login required'),
                          h('span', { className: 'ab-muted' }, `${selected.worker}@${selected.manager}`),
                        ),
                        h(
                          'div',
                          { className: 'ab-row' },
                          h(
                            'a',
                            {
                              href: selected.alert.suggestions[0],
                              target: '_blank',
                              rel: 'noopener noreferrer',
                              className: 'ab-btn primary',
                              style: { textDecoration: 'none' },
                            },
                            zh ? '在浏览器打开登录链接' : 'Open login URL',
                          ),
                          h(
                            'button',
                            {
                              type: 'button',
                              className: 'ab-btn',
                              onClick: async () => {
                                await copyText(selected.alert.suggestions[0]);
                                store.showToast(zh ? '已复制完整登录链接' : 'Copied login URL');
                              },
                            },
                            zh ? '复制完整链接' : 'Copy URL',
                          ),
                          h('button', { type: 'button', className: 'ab-btn danger', disabled: busy || !effectiveHash, onClick: () => void runAction(() => store.approveSession(selected.id, 'deny', effectiveHash)) }, zh ? '取消 (Esc)' : 'Cancel (Esc)'),
                        ),
                      )
                    : null,

                  // Main Live Screen / Timeline Panel (occupies remaining height!)
                  h(
                    'div',
                    { className: 'ab-screen-wrap' },
                    h(
                      'div',
                      { className: 'ab-screen-bar' },
                      h(
                        'div',
                        { className: 'ab-row ab-grow' },
                        h('span', { className: `ab-badge${selected.state === 'needs_approval' || selected.state === 'needs_input' ? ' warn' : selected.state === 'failed' ? ' err' : ''}` }, stateLabel(selected.state, zh)),
                        h('span', { className: 'ab-muted ab-ellipsis ab-grow', title: selected.progress || selected.cwd }, selected.progress || selected.cwd || selected.id),
                      ),
                      h(
                        'div',
                        { className: 'ab-row' },
                        h('button', { type: 'button', className: `ab-btn sm${viewMode === 'terminal' ? ' active' : ''}`, onClick: () => setViewMode('terminal') }, zh ? '实时画面' : 'Screen'),
                        h('button', { type: 'button', className: `ab-btn sm${viewMode === 'timeline' ? ' active' : ''}`, onClick: () => setViewMode('timeline') }, zh ? '记录' : 'Log'),
                        viewMode === 'terminal'
                          ? h(
                              'button',
                              {
                                type: 'button',
                                className: 'ab-btn sm',
                                title: zh ? '切换显示行数' : 'Toggle line count',
                                onClick: () => setScreenLines((n) => (n === 40 ? 120 : 40)),
                              },
                              `${screenLines}${zh ? '行' : 'L'}`,
                            )
                          : null,
                        h(
                          'button',
                          {
                            type: 'button',
                            className: 'ab-btn sm',
                            title: zh ? '立即刷新画面' : 'Refresh screen',
                            onClick: () => void runAction(() => store.inspectSession(selected.id, screenLines)),
                          },
                          '↻',
                        ),
                      ),
                    ),
                    viewMode === 'terminal'
                      ? h(
                          'pre',
                          { ref: screenPreRef, className: 'ab-pre' },
                          inspected?.screen
                            ? inspected.screen
                            : inspected
                              ? (zh ? '（当前终端暂无文本输出）' : '(terminal screen is empty)')
                              : (zh ? '正在读取实时终端画面…' : 'Loading live screen…'),
                        )
                      : h(
                          'div',
                          { className: 'ab-timeline' },
                          ...(inspected?.timeline || []).map((ev) =>
                            h(
                              'div',
                              { key: ev.seq, className: 'ab-timeline-item' },
                              h('span', { className: 'ab-muted', style: { flexShrink: 0 } }, relTime(ev.created_at, zh)),
                              h('span', { className: 'ab-grow' }, ev.summary),
                            ),
                          ),
                          (inspected?.timeline || []).length === 0
                            ? h('div', { className: 'ab-muted' }, zh ? '该窗格为外部原生终端自动纳管，暂无 Bridge 派单记录。' : 'Externally discovered terminal — no bridge milestones yet.')
                            : null,
                        ),
                  ),

                  // 3 High-Frequency Actions
                  h(
                    'div',
                    { className: 'ab-wb-actions' },
                    h(
                      'div',
                      { className: 'ab-row' },
                      h(
                        'button',
                        {
                          type: 'button',
                          className: 'ab-btn',
                          disabled: busy,
                          title: zh ? '将清洗后的当前输出发送给左侧 DeepSeek 诊断分析' : 'Send cleaned screen to DeepSeek conversation',
                          onClick: () => void runAction(() => store.feedToAgent(selected.id)),
                        },
                        zh ? '交给左侧 DeepSeek 分析' : 'Ask DeepSeek',
                      ),
                      selected.attach_cmd
                        ? h(
                            'button',
                            {
                              type: 'button',
                              className: 'ab-btn',
                              title: selected.attach_cmd,
                              onClick: async () => {
                                await copyText(selected.attach_cmd);
                                store.showToast(zh ? `已复制：${selected.attach_cmd}` : `Copied: ${selected.attach_cmd}`);
                              },
                            },
                            zh ? '复制接管命令' : 'Copy attach',
                          )
                        : null,
                    ),
                    confirmStopId === selected.id
                      ? h(
                          'div',
                          { className: 'ab-row' },
                          h(
                            'button',
                            {
                              type: 'button',
                              className: 'ab-btn danger',
                              disabled: busy,
                              onClick: () =>
                                void runAction(async () => {
                                  setConfirmStopId('');
                                  await store.stopSession(selected.id);
                                }),
                            },
                            zh ? '确认停止' : 'Confirm stop',
                          ),
                          h('button', { type: 'button', className: 'ab-btn', onClick: () => setConfirmStopId('') }, zh ? '取消' : 'Cancel'),
                        )
                      : h('button', { type: 'button', className: 'ab-btn danger', disabled: busy, onClick: () => setConfirmStopId(selected.id) }, zh ? '停止' : 'Stop'),
                  ),
                ),

                // Direct Steering Input Footer
                h(
                  'div',
                  { className: 'ab-wb-footer' },
                  h('input', {
                    className: 'ab-input ab-grow',
                    disabled: selected.state === 'needs_approval' || selected.state === 'exited',
                    value: steerDraft,
                    placeholder:
                      selected.state === 'needs_approval'
                        ? (zh ? '请先完成上方授权确认，再发送文字指令' : 'Resolve approval above before sending text')
                        : (zh ? `直接向 ${selected.worker} 发送指令或纠偏（Enter 发送）…` : `Message ${selected.worker} directly (Enter)…`),
                    onChange: (e) => store.setDraft(selected.id, e.target.value),
                    onKeyDown: (e) => {
                      if (e.key === 'Enter' && !e.shiftKey && steerDraft.trim()) {
                        e.preventDefault();
                        void runAction(() => store.sendInput(selected.id, steerDraft));
                      }
                    },
                  }),
                  h(
                    'button',
                    {
                      type: 'button',
                      className: 'ab-btn primary',
                      disabled: busy || selected.state === 'needs_approval' || selected.state === 'exited' || !steerDraft.trim(),
                      onClick: () => void runAction(() => store.sendInput(selected.id, steerDraft)),
                    },
                    zh ? '发送' : 'Send',
                  ),
                ),
              )
            : null,

          // Crisp Toast Notification
          snap.toast
            ? h('div', { className: `ab-toast${snap.toast.isError ? ' err' : ''}` }, snap.toast.text)
            : null,
        );
      });
    }

    // ---- Custom Chat Tool Cards (tool.call.toolview) ----
    function readToolResultText(block) {
      const content = block?.result?.content || block?.content;
      if (!Array.isArray(content)) return '';
      return content
        .filter((c) => c && c.type === 'text' && typeof c.text === 'string')
        .map((c) => c.text)
        .join('\n');
    }

    function tryParseJSON(text) {
      try { return JSON.parse(text); } catch { return null; }
    }

    function withToolDisclosure(Inner) {
      function SlotDisclosure(props) {
        const d = props.useDisclosure(false);
        return h(Inner, { ...props, disclosureOpen: Boolean(d?.open), disclosureToggle: d?.toggle || (() => {}) });
      }
      function LocalDisclosure(props) {
        const [open, setOpen] = useState(false);
        return h(Inner, { ...props, disclosureOpen: open, disclosureToggle: () => setOpen((v) => !v) });
      }
      return function ToolDisclosureWrapper(props) {
        return typeof props?.useDisclosure === 'function' ? h(SlotDisclosure, props) : h(LocalDisclosure, props);
      };
    }

    function makeToolView(store, shortName) {
      return withToolDisclosure(function BridgeToolRow(props) {
        const snap = useWorkbench(store);
        const zh = snap.lang === 'zh';
        const open = props.disclosureOpen;
        const toggle = props.disclosureToggle;
        const phase = props.phase;
        const block = props.block || {};
        let args = {};
        try { args = typeof block.args === 'function' ? block.args() || {} : block.args || {}; } catch { args = {}; }
        const rawText = phase === 'result' ? readToolResultText(block) : '';
        const parsed = rawText ? tryParseJSON(rawText) : null;
        const isErr = Boolean(block?.isError || block?.result?.isError);
        const sessionId = parsed?.session_id || parsed?.session?.id || args.session_id || '';
        const attachCmd = parsed?.attach_cmd || parsed?.session?.attach_cmd || '';
        const stateVal = parsed?.state || parsed?.session?.state || '';

        const buildHeadline = () => {
          if (phase === 'preparing' || phase === 'start') {
            switch (shortName) {
              case 'bridge_watch': return zh ? '工作台 · 等待工作端状态变化…' : 'Workbench · Waiting for event…';
              case 'bridge_start': return zh ? `启动 ${args.worker || 'worker'} · ${baseName(args.cwd)}` : `Starting ${args.worker || 'worker'}`;
              case 'bridge_approve': return zh ? `提交审批 → ${args.session_id || ''}` : `Approving → ${args.session_id || ''}`;
              case 'bridge_send': return zh ? `发送指令 → ${args.session_id || ''}` : `Sending → ${args.session_id || ''}`;
              case 'bridge_inspect': return zh ? `读取实时画面 · ${args.session_id || ''}` : `Inspecting ${args.session_id || ''}`;
              default: return zh ? '同步工作台状态…' : 'Syncing workbench…';
            }
          }
          if (isErr) return `Agent Bridge · ${shortName} (${zh ? '失败' : 'failed'})`;
          switch (shortName) {
            case 'bridge_status': {
              const sCount = Array.isArray(parsed?.sessions) ? parsed.sessions.length : 0;
              return zh ? `工作台状态 · ${sCount} 个会话` : `Workbench · ${sCount} session(s)`;
            }
            case 'bridge_start':
              return zh ? `已启动 ${parsed?.worker || args.worker}@${parsed?.manager || ''}` : `Started ${parsed?.worker || args.worker}`;
            case 'bridge_approve':
              return parsed?.applied ? (zh ? `已审批 (${args.decision || ''})` : `Approved (${args.decision || ''})`) : (zh ? '审批未执行' : 'Approval blocked');
            case 'bridge_send':
              return zh ? `已发送指令 → ${sessionId}` : `Sent → ${sessionId}`;
            case 'bridge_inspect':
              return zh ? `终端画面 · ${parsed?.session?.worker || ''} (${stateLabel(stateVal, zh) || sessionId})` : `Screen · ${parsed?.session?.worker || ''}`;
            case 'bridge_watch':
              return parsed?.timed_out ? (zh ? '等待超时 · 暂无新事件' : 'Watch timed out') : (zh ? `捕获状态：${stateLabel(stateVal, zh)}` : `Event: ${stateVal}`);
            default:
              return shortName;
          }
        };

        const dotState = isErr ? 'failed' : phase !== 'result' ? 'working' : stateVal || 'idle';

        return h(
          'div',
          { className: 'ab-tool-card' },
          h(
            'div',
            { className: 'ab-tool-head', onClick: toggle },
            h(
              'div',
              { className: 'ab-row ab-grow' },
              h('span', { className: `ab-dot ${dotState}` }),
              h('span', { className: 'ab-ellipsis', style: { fontWeight: 500 } }, buildHeadline()),
            ),
            h(
              'div',
              { className: 'ab-row' },
              sessionId
                ? h(
                    'button',
                    {
                      type: 'button',
                      className: 'ab-btn sm',
                      onClick: (e) => { e.stopPropagation(); store.openDockAndSelect(sessionId, props.cwd); },
                    },
                    zh ? '在工作台查看' : 'Open',
                  )
                : null,
              attachCmd
                ? h(
                    'button',
                    {
                      type: 'button',
                      className: 'ab-btn sm',
                      onClick: async (e) => {
                        e.stopPropagation();
                        await copyText(attachCmd);
                        store.showToast(zh ? `已复制：${attachCmd}` : `Copied: ${attachCmd}`);
                      },
                    },
                    zh ? '复制接管' : 'Attach',
                  )
                : null,
              h('span', { className: 'ab-muted' }, open ? '▴' : '▾'),
            ),
          ),
          open
            ? h(
                'div',
                { style: { marginTop: '8px' } },
                parsed?.screen || parsed?.alert?.excerpt || parsed?.fresh_screen
                  ? h('pre', { className: 'ab-pre compact' }, parsed.screen || parsed.fresh_screen || parsed.alert.excerpt)
                  : rawText
                    ? h('pre', { className: 'ab-pre compact' }, rawText)
                    : h('div', { className: 'ab-muted' }, JSON.stringify(args)),
              )
            : null,
        );
      });
    }

    return {
      inject: ['slots', 'connection', 'sidebarRightTabs', 'sidebarRight'],
      apply(ctx) {
        ctx.effect(() => {
          let el = document.getElementById(STYLE_ID);
          let created = false;
          if (!el) {
            el = document.createElement('style');
            el.id = STYLE_ID;
            el.textContent = CSS_TEXT;
            document.head.appendChild(el);
            created = true;
          }
          return () => {
            if (created && el.parentNode) el.parentNode.removeChild(el);
          };
        }, 'agent-bridge: workbench styles');

        const store = createWorkbenchStore(ctx);
        ctx.effect(() => store.startStreaming(), 'agent-bridge: SSE stream');

        if (typeof ctx.on === 'function') {
          ctx.effect(() => ctx.on('connection/reset', () => { void store.refresh(); }), 'agent-bridge: connection reset');
        }

        ctx.effect(
          () =>
            ctx.sidebarRightTabs.register({
              id: PLUGIN_ID,
              kind: TAB_KIND,
              priority: 'extension',
              title: () => (store.getSnapshot().lang === 'zh' ? '工作台' : 'Workbench'),
              guide: [
                {
                  id: 'agent-bridge-workbench',
                  order: 40,
                  title: () => (store.getSnapshot().lang === 'zh' ? 'Agent Bridge 工作台' : 'Agent Bridge Workbench'),
                  description: () =>
                    store.getSnapshot().lang === 'zh'
                      ? '单工作空间专注管理本项目的并行工作 Agent（Codex / Grok / Agy）'
                      : 'Single-space workbench for parallel worker agents in this workspace',
                },
              ],
            }),
          'agent-bridge: right sidebar tab definition',
        );

        const WorkbenchBody = makeWorkbenchBody(store);
        const TabTitle = makeTabTitle(store);
        const SpacePill = makeSpacePill(store);
        const UrgentBar = makeUrgentAlertBar(store);

        ctx.slots.inject('sidebar.right.pane.tab', () =>
          ctx.slots.register({ name: 'sidebar.right.pane.tab', key: PLUGIN_ID }, WorkbenchBody),
        );
        ctx.slots.inject('sidebar.right.pane.tab.title', () =>
          ctx.slots.register({ name: 'sidebar.right.pane.tab.title', key: PLUGIN_ID }, TabTitle),
        );
        ctx.slots.inject('conversation.session.header.utilities', () =>
          ctx.slots.register({ name: 'conversation.session.header.utilities', id: 'agent-bridge-pill', order: 25 }, SpacePill),
        );
        ctx.slots.inject('conversation.hero.options', () =>
          ctx.slots.register({ name: 'conversation.hero.options', id: 'agent-bridge-hero-pill', order: 25 }, SpacePill),
        );
        ctx.slots.inject('conversation.input.dock', () =>
          ctx.slots.register({ name: 'conversation.input.dock', id: 'agent-bridge-urgent', order: 10 }, UrgentBar),
        );

        const toolNames = [
          'bridge_status',
          'bridge_start',
          'bridge_send',
          'bridge_approve',
          'bridge_inspect',
          'bridge_watch',
        ];
        ctx.slots.inject('tool.call.toolview', () => {
          const disposers = toolNames.map((shortName) =>
            ctx.slots.register(
              { name: 'tool.call.toolview', key: `mcp__agent-bridge__${shortName}` },
              makeToolView(store, shortName),
            ),
          );
          return () => {
            for (const d of disposers) d();
          };
        });
      },
    };
  },
});
