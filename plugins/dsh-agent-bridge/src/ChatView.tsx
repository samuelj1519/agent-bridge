import * as React from 'react';
import { AuthLoginCard, WorkbenchApprovalCard } from './ApprovalCard.tsx';
import { groupFeedEntries, resolveMentionTarget, type ChatBlock } from './chatRouting.ts';
import { GitDiffCard } from './GitDiffCard.tsx';
import type { SessionSummary, SpaceFeedItem, WorkbenchState, WorkbenchStore } from './types.ts';
import { relTime, stateLabel } from './utils.ts';

function StepGroupCard(props: { block: Extract<ChatBlock, { kind: 'step_group' }>; zh: boolean }) {
  const { block, zh } = props;
  const [open, setOpen] = React.useState(false);

  return (
    <div className="ab-step-card">
      <div className="ab-step-head" onClick={() => setOpen((v) => !v)}>
        <div className="ab-row ab-grow" style={{ minWidth: 0 }}>
          <span className="ab-dot working" />
          <strong>{block.worker}</strong>
          {block.manager ? <span className="ab-muted">{block.manager}</span> : null}
          <span className="ab-badge">
            {zh ? `已执行 ${block.steps.length} 步` : `${block.steps.length} step${block.steps.length === 1 ? '' : 's'}`}
          </span>
          <span className="ab-muted ab-ellipsis ab-grow">{block.latestSummary}</span>
        </div>
        <div className="ab-row" style={{ flexShrink: 0 }}>
          <span className="ab-muted">{relTime(block.lastAt, zh)}</span>
          <span className="ab-muted">{open ? '▴' : '▾'}</span>
        </div>
      </div>

      {open ? (
        <div className="ab-step-list">
          {block.steps.map((st) => (
            <div key={st.seq} className="ab-between" style={{ fontSize: '11px' }}>
              <div className="ab-row ab-grow" style={{ minWidth: 0 }}>
                {st.tool_name ? <span className="ab-badge">{st.tool_name}</span> : null}
                <span className="ab-ellipsis">{st.summary}</span>
              </div>
              <span className="ab-muted" style={{ flexShrink: 0 }}>
                {relTime(st.created_at, zh)}
              </span>
            </div>
          ))}
        </div>
      ) : null}
    </div>
  );
}

function FeedItemBubble(props: {
  item: SpaceFeedItem;
  zh: boolean;
  onJumpSession: (sessionId: string) => void;
}) {
  const { item, zh, onJumpSession } = props;

  if (item.kind === 'user_prompt') {
    return (
      <div className="ab-chat-msg user">
        <div className="ab-between" style={{ fontSize: '11px' }}>
          <span className="ab-muted">
            {zh ? `我 → ${item.worker || 'agent'}` : `Me → ${item.worker || 'agent'}`}
          </span>
          <span className="ab-muted">{relTime(item.created_at, zh)}</span>
        </div>
        <div style={{ whiteSpace: 'pre-wrap', wordBreak: 'break-word' }}>{item.summary}</div>
      </div>
    );
  }

  const stateDot =
    item.state || (item.kind === 'approval_resolved' ? 'idle' : item.kind === 'handoff' ? 'idle' : 'working');

  return (
    <div className="ab-chat-msg">
      <div className="ab-between" style={{ fontSize: '11px' }}>
        <div className="ab-row">
          <span className={`ab-dot ${stateDot}`} />
          <strong>{item.worker || 'bridge'}</strong>
          {item.manager ? <span className="ab-muted">{item.manager}</span> : null}
          {item.kind === 'handoff' ? (
            <span className="ab-badge">{zh ? '交接备注' : 'Handoff'}</span>
          ) : item.state ? (
            <span
              className={`ab-badge${
                item.state === 'needs_approval' || item.state === 'needs_input'
                  ? ' warn'
                  : item.state === 'failed'
                    ? ' err'
                    : ''
              }`}
            >
              {stateLabel(item.state, zh)}
            </span>
          ) : null}
        </div>
        <div className="ab-row">
          {item.session_id ? (
            <button
              type="button"
              className="ab-btn sm"
              onClick={() => onJumpSession(item.session_id!)}
            >
              {zh ? '看终端' : 'Terminal'}
            </button>
          ) : null}
          <span className="ab-muted">{relTime(item.created_at, zh)}</span>
        </div>
      </div>
      <div style={{ whiteSpace: 'pre-wrap', wordBreak: 'break-word' }}>{item.summary}</div>
    </div>
  );
}

export function SpaceChatView(props: {
  cwd: string;
  sessions: SessionSummary[];
  selected: SessionSummary | null;
  snap: WorkbenchState;
  zh: boolean;
  busy: boolean;
  store: WorkbenchStore;
  runAction: (fn: () => Promise<unknown>) => Promise<void>;
  onJumpTerminal: (sessionId: string) => void;
}) {
  const { cwd, sessions, selected, snap, zh, busy, store, runAction, onJumpTerminal } = props;
  const [composerText, setComposerText] = React.useState('');
  const [showMentions, setShowMentions] = React.useState(false);
  const feedRef = React.useRef<HTMLDivElement | null>(null);

  React.useEffect(() => {
    if (cwd) {
      void store.refreshSpaceFeed(cwd, true).catch(() => {});
    }
  }, [cwd, store]);

  const blocks = React.useMemo(() => groupFeedEntries(snap.spaceFeed), [snap.spaceFeed]);

  React.useEffect(() => {
    const el = feedRef.current;
    if (el) el.scrollTop = el.scrollHeight;
  }, [blocks.length, snap.chatReceipts.length]);

  const urgentSessions = React.useMemo(
    () =>
      sessions.filter(
        (s) => s.state === 'needs_approval' || (s.state === 'needs_input' && s.alert?.category === 'auth_login'),
      ),
    [sessions],
  );

  // Detect leading `@prefix` for autocomplete menu.
  const mentionQuery = React.useMemo(() => {
    const m = /^@([^\s]*)$/.exec(composerText);
    return m ? m[1].toLowerCase() : null;
  }, [composerText]);

  const mentionOptions = React.useMemo(() => {
    if (mentionQuery === null) return [];
    const opts: Array<{ insert: string; label: string; sub: string; state?: string }> = [
      {
        insert: '@all ',
        label: '@all',
        sub: zh ? '发给本空间所有运行中/空闲 Agent（自动跳过待审批）' : 'Broadcast to active/idle agents (skips approvals)',
      },
    ];
    const workerCounts = new Map<string, number>();
    for (const s of sessions) {
      workerCounts.set(s.worker, (workerCounts.get(s.worker) || 0) + 1);
    }
    for (const s of sessions) {
      const duplicateWorker = (workerCounts.get(s.worker) || 0) > 1;
      const handle = duplicateWorker ? s.id : s.worker;
      opts.push({
        insert: `@${handle} `,
        label: `@${handle}`,
        sub: `${s.worker}@${s.manager} · ${stateLabel(s.state, zh)}`,
        state: s.state,
      });
    }
    return opts.filter(
      (o) => !mentionQuery || o.label.toLowerCase().includes(mentionQuery) || o.sub.toLowerCase().includes(mentionQuery),
    );
  }, [mentionQuery, sessions, zh]);

  const handleSend = async () => {
    const resolved = resolveMentionTarget(composerText, sessions, selected?.id || '', zh);
    if (resolved.mode === 'empty') return;

    if (resolved.mode === 'not_found') {
      store.showToast(
        resolved.token
          ? zh
            ? `未找到匹配 @${resolved.token} 的工作 Agent`
            : `No agent matches @${resolved.token}`
          : zh
            ? '当前空间没有可发送的工作 Agent'
            : 'No agent in this space',
        true,
      );
      return;
    }

    if (resolved.mode === 'ambiguous') {
      const ids = resolved.candidates.map((c) => `@${c.id}`).join(' / ');
      store.showToast(
        zh
          ? `存在多个 ${resolved.token}，请改用 ${ids} 或显式使用 @all`
          : `Multiple ${resolved.token} sessions — specify ${ids} or @all`,
        true,
      );
      return;
    }

    if (resolved.mode === 'single') {
      if (resolved.target.state === 'needs_approval' || resolved.target.state === 'exited') {
        store.showToast(
          zh
            ? `${resolved.target.worker} 当前为${stateLabel(resolved.target.state, zh)}，无法直接发文本`
            : `${resolved.target.worker} is ${resolved.target.state}`,
          true,
        );
        return;
      }
      await runAction(async () => {
        await store.sendInput(resolved.target.id, resolved.text);
        setComposerText('');
        setShowMentions(false);
        void store.refreshSpaceFeed(cwd, false).catch(() => {});
      });
      return;
    }

    // @all safe fanout: skips needs_approval / needs_input / failed / exited, uses per-session idempotency key.
    await runAction(async () => {
      const batchId = `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 7)}`;
      const sentNames: string[] = [];
      const failedNames: string[] = [];

      for (const target of resolved.targets) {
        try {
          await store.sendInput(target.id, resolved.text, `dsh:${batchId}:${target.id}`);
          sentNames.push(`${target.worker}(${target.id.slice(0, 6)})`);
        } catch {
          failedNames.push(`${target.worker}(${target.id.slice(0, 6)})`);
        }
      }

      const parts: string[] = [];
      if (sentNames.length > 0) {
        parts.push(zh ? `已发送给 ${sentNames.length} 个 Agent：${sentNames.join('、')}` : `Sent to ${sentNames.join(', ')}`);
      }
      if (resolved.skipped.length > 0) {
        const skipDesc = resolved.skipped.map((sk) => `${sk.session.worker}（${sk.reason}）`).join('、');
        parts.push(zh ? `已安全跳过 ${resolved.skipped.length} 个：${skipDesc}` : `Skipped: ${skipDesc}`);
      }
      if (failedNames.length > 0) {
        parts.push(zh ? `发送失败：${failedNames.join('、')}` : `Failed: ${failedNames.join(', ')}`);
      }
      const allFailed = sentNames.length === 0;
      const summary =
        parts.join('；') ||
        (zh ? '当前空间没有可发送的运行中/空闲 Agent' : 'No active or idle agents available to receive @all');
      store.addChatReceipt(summary, allFailed || failedNames.length > 0);
      if (!allFailed) {
        // Preserve composer input if every single target failed or was skipped!
        setComposerText('');
        setShowMentions(false);
      }
      void store.refreshSpaceFeed(cwd, false).catch(() => {});
    });
  };

  return (
    <div className="ab-chat-wrap">
      <div className="ab-chat-top">
        <GitDiffCard cwd={cwd} snap={snap} zh={zh} store={store} />

        {/* Inline Approval / OAuth Cards for any Space Agent needing human attention */}
        {urgentSessions.map((s) => {
          const conflict = snap.conflicts[s.id] || null;
          const effectiveAuthHash = conflict?.screenHash || s.screen_hash || '';
          if (s.state === 'needs_approval') {
            return (
              <WorkbenchApprovalCard
                key={s.id}
                session={s}
                conflict={conflict}
                busy={busy}
                zh={zh}
                onApprove={(decision, hash) => void runAction(() => store.approveSession(s.id, decision, hash))}
              />
            );
          }
          return (
            <AuthLoginCard
              key={s.id}
              session={s}
              effectiveHash={effectiveAuthHash}
              busy={busy}
              zh={zh}
              store={store}
              onCancel={() => void runAction(() => store.approveSession(s.id, 'deny', effectiveAuthHash))}
            />
          );
        })}
      </div>

      {/* Unified Space Group Chat Feed */}
      <div ref={feedRef} className="ab-chat-feed">
        {blocks.length === 0 && snap.chatReceipts.length === 0 ? (
          <div className="ab-empty">
            <div style={{ fontWeight: 600 }}>
              {zh ? '单空间群聊流已就绪' : 'Space group chat ready'}
            </div>
            <div className="ab-muted">
              {zh
                ? '本空间所有 Agent 的派单、状态变化、工具进度与审批都会按时间汇集于此；输入 @ 可定向发给指定 Agent 或 @all。'
                : 'Prompts, milestones, tool steps, and approvals across this space appear here. Type @ to target an agent or @all.'}
            </div>
          </div>
        ) : (
          <>
            {blocks.map((block) =>
              block.kind === 'step_group' ? (
                <StepGroupCard key={block.key} block={block} zh={zh} />
              ) : (
                <FeedItemBubble key={block.key} item={block.item} zh={zh} onJumpSession={onJumpTerminal} />
              ),
            )}
            {snap.chatReceipts.map((r) => (
              <div key={r.id} className={`ab-chat-msg receipt${r.isError ? ' err' : ''}`}>
                {r.text}
              </div>
            ))}
          </>
        )}
      </div>

      {/* @agent / @all Composer */}
      <div className="ab-composer">
        {showMentions && mentionOptions.length > 0 ? (
          <div className="ab-mention-menu">
            {mentionOptions.map((opt) => (
              <button
                key={opt.label}
                type="button"
                className="ab-mention-item"
                onClick={() => {
                  setComposerText(opt.insert);
                  setShowMentions(false);
                }}
              >
                <span className="ab-row">
                  {opt.state ? <span className={`ab-dot ${opt.state}`} /> : null}
                  <strong>{opt.label}</strong>
                </span>
                <span className="ab-muted">{opt.sub}</span>
              </button>
            ))}
          </div>
        ) : null}

        <div className="ab-between" style={{ fontSize: '11px' }}>
          <span className="ab-muted">
            {composerText.startsWith('@')
              ? zh
                ? '路由模式：按 @ 目标分发（@all 自动跳过待审批）'
                : 'Routing by @mention (@all skips approvals)'
              : selected
                ? zh
                  ? `发送给：${selected.worker}@${selected.manager}（输入 @ 切换或 @all）`
                  : `To: ${selected.worker}@${selected.manager} (type @ to route)`
                : zh
                  ? '输入 @all 或先新建 Agent'
                  : 'Type @all or launch an agent'}
          </span>
          <button
            type="button"
            className="ab-btn sm"
            onClick={() => {
              setComposerText((cur) => (cur.startsWith('@') ? cur : `@${cur}`));
              setShowMentions(true);
            }}
          >
            @
          </button>
        </div>

        <div className="ab-row">
          <input
            className="ab-input ab-grow"
            value={composerText}
            placeholder={
              zh
                ? '输入指令，或用 @codex / @all 定向派发（Enter 发送）…'
                : 'Type message, or @codex / @all to route (Enter)…'
            }
            onChange={(e) => {
              const v = e.target.value;
              setComposerText(v);
              setShowMentions(/^@[^\s]*$/.test(v));
            }}
            onKeyDown={(e) => {
              if (e.key === 'Escape') {
                setShowMentions(false);
              } else if (e.key === 'Enter' && !e.shiftKey && composerText.trim()) {
                e.preventDefault();
                void handleSend();
              }
            }}
          />
          <button
            type="button"
            className="ab-btn primary"
            disabled={busy || !composerText.trim()}
            onClick={() => void handleSend()}
          >
            {zh ? '发送' : 'Send'}
          </button>
        </div>
      </div>
    </div>
  );
}
