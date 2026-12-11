import type { SessionSummary, SpaceFeedItem } from './types.ts';

export interface SkippedTarget {
  session: SessionSummary;
  reason: string;
}

export type MentionResolution =
  | { mode: 'empty' }
  | { mode: 'single'; target: SessionSummary; text: string }
  | { mode: 'all'; targets: SessionSummary[]; skipped: SkippedTarget[]; text: string }
  | { mode: 'ambiguous'; token: string; candidates: SessionSummary[] }
  | { mode: 'not_found'; token: string };

export function isSendableState(state: string): boolean {
  return state === 'working' || state === 'idle' || state === 'starting';
}

export function skipReason(state: string, zh: boolean): string {
  switch (state) {
    case 'needs_approval':
      return zh ? '等待审批中' : 'awaiting approval';
    case 'needs_input':
      return zh ? '等待输入中' : 'awaiting input';
    case 'failed':
      return zh ? '报错状态' : 'failed';
    case 'exited':
      return zh ? '已退出' : 'exited';
    default:
      return state;
  }
}

export function resolveMentionTarget(
  rawInput: string,
  sessions: SessionSummary[],
  fallbackSessionId: string,
  zh = true,
): MentionResolution {
  const trimmed = String(rawInput || '').trim();
  if (!trimmed) return { mode: 'empty' };

  const match = /^@([^\s]+)\s+([\s\S]+)$/.exec(trimmed);
  if (!match) {
    const fallback = sessions.find((s) => s.id === fallbackSessionId) || sessions[0];
    if (!fallback) return { mode: 'not_found', token: '' };
    return { mode: 'single', target: fallback, text: trimmed };
  }

  const token = match[1].trim();
  const tokenLower = token.toLowerCase();
  const body = match[2].trim();
  if (!body) return { mode: 'empty' };

  if (tokenLower === 'all') {
    const targets: SessionSummary[] = [];
    const skipped: SkippedTarget[] = [];
    for (const s of sessions) {
      if (isSendableState(s.state)) {
        targets.push(s);
      } else {
        skipped.push({ session: s, reason: skipReason(s.state, zh) });
      }
    }
    return { mode: 'all', targets, skipped, text: body };
  }

  // 1. Exact ID or unique ID prefix match.
  const exactId = sessions.find((s) => s.id.toLowerCase() === tokenLower);
  if (exactId) return { mode: 'single', target: exactId, text: body };

  const idPrefixMatches = sessions.filter((s) => s.id.toLowerCase().startsWith(tokenLower));
  if (idPrefixMatches.length === 1) return { mode: 'single', target: idPrefixMatches[0], text: body };
  if (idPrefixMatches.length > 1) return { mode: 'ambiguous', token, candidates: idPrefixMatches };

  // 2. Exact title match.
  const titleMatches = sessions.filter((s) => s.title && s.title.trim().toLowerCase() === tokenLower);
  if (titleMatches.length === 1) return { mode: 'single', target: titleMatches[0], text: body };
  if (titleMatches.length > 1) return { mode: 'ambiguous', token, candidates: titleMatches };

  // 3. Worker kind match (require disambiguation when >1 sessions share the same worker kind).
  const workerMatches = sessions.filter((s) => s.worker.toLowerCase() === tokenLower);
  if (workerMatches.length === 1) return { mode: 'single', target: workerMatches[0], text: body };
  if (workerMatches.length > 1) return { mode: 'ambiguous', token, candidates: workerMatches };

  return { mode: 'not_found', token };
}

export type ChatBlock =
  | {
      kind: 'step_group';
      key: string;
      sessionId: string;
      worker: string;
      manager: string;
      steps: SpaceFeedItem[];
      latestSummary: string;
      lastAt: number;
    }
  | {
      kind: 'item';
      key: string;
      item: SpaceFeedItem;
    };

function isCollapsibleStep(item: SpaceFeedItem): boolean {
  if (item.kind === 'hook_tool') return true;
  if (item.kind === 'hook_state' && (item.state === 'working' || item.state === 'starting')) return true;
  if (item.kind === 'state_changed' && (item.state === 'working' || item.state === 'starting')) return true;
  return false;
}

export function groupFeedEntries(items: SpaceFeedItem[]): ChatBlock[] {
  const blocks: ChatBlock[] = [];
  for (const item of items) {
    if (isCollapsibleStep(item)) {
      const prev = blocks[blocks.length - 1];
      if (prev && prev.kind === 'step_group' && prev.sessionId === (item.session_id || '')) {
        prev.steps.push(item);
        prev.latestSummary = item.summary || prev.latestSummary;
        prev.lastAt = item.created_at || prev.lastAt;
        continue;
      }
      blocks.push({
        kind: 'step_group',
        key: `grp-${item.seq}`,
        sessionId: item.session_id || '',
        worker: item.worker || 'agent',
        manager: item.manager || '',
        steps: [item],
        latestSummary: item.summary || item.tool_name || item.state || 'working',
        lastAt: item.created_at,
      });
      continue;
    }
    blocks.push({ kind: 'item', key: `ev-${item.seq}`, item });
  }
  return blocks;
}
