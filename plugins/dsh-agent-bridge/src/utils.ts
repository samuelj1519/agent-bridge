import type { SessionSummary, WorkbenchState } from './types.ts';

export const STATE_RANK: Record<string, number> = {
  needs_approval: 0,
  needs_input: 1,
  failed: 2,
  working: 3,
  starting: 4,
  idle: 5,
  exited: 6,
};

export function sleepWithAbort(ms: number, signal?: AbortSignal): Promise<void> {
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
    signal?.addEventListener('abort', onAbort, { once: true });
  });
}

export function resolveApiUrl(subpath: string): string {
  if (globalThis.__DSH_TRANSPORT__?.fetch) return `api/agent-bridge/${subpath}`;
  if (typeof location !== 'undefined' && (location.protocol === 'http:' || location.protocol === 'https:')) {
    return `/api/agent-bridge/${subpath}`;
  }
  return `api/agent-bridge/${subpath}`;
}

export function baseName(p: unknown): string {
  const clean = String(p || '').trim().replace(/\/+$/, '');
  if (!clean) return '';
  const parts = clean.split('/');
  return parts[parts.length - 1] || clean;
}

export function matchesWorkspacePath(sessionCwd: unknown, workspaceCwd: unknown): boolean {
  const ws = String(workspaceCwd || '').trim().replace(/\/+$/, '');
  const sc = String(sessionCwd || '').trim().replace(/\/+$/, '');
  if (!ws || !sc) return false;
  if (sc === ws) return true;
  if (sc.startsWith(`${ws}/`)) return true;
  if (sc.startsWith(`${ws}.worktrees/`)) return true;
  return false;
}

export function sortSessions(sessions: SessionSummary[] | undefined): SessionSummary[] {
  return [...(sessions || [])].sort((a, b) => {
    const ra = STATE_RANK[a.state] ?? 9;
    const rb = STATE_RANK[b.state] ?? 9;
    if (ra !== rb) return ra - rb;
    return (b.updated_at || 0) - (a.updated_at || 0);
  });
}

export function filterSpaceSessions(snap: WorkbenchState, workspaceCwd?: string): SessionSummary[] {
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

export function stateLabel(st: string, zh: boolean): string {
  if (!zh) return st;
  switch (st) {
    case 'needs_approval':
      return '待审批';
    case 'needs_input':
      return '待回复';
    case 'failed':
      return '报错';
    case 'working':
      return '运行中';
    case 'starting':
      return '启动中';
    case 'idle':
      return '空闲';
    case 'exited':
      return '已退出';
    default:
      return st;
  }
}

export function relTime(ms: number | undefined, zh: boolean): string {
  if (!ms) return '';
  const sec = Math.max(0, Math.floor((Date.now() - ms) / 1000));
  if (sec < 60) return zh ? `${sec}秒前` : `${sec}s`;
  const min = Math.floor(sec / 60);
  if (min < 60) return zh ? `${min}分钟前` : `${min}m`;
  return zh ? `${Math.floor(min / 60)}小时前` : `${Math.floor(min / 60)}h`;
}

export async function copyText(text: string): Promise<boolean> {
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
