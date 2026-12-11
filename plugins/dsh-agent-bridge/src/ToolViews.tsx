import * as React from 'react';
import { useWorkbench } from './store.ts';
import type { RawToolSlotProps, ResolvedToolSlotProps, ToolBlock, WorkbenchStore } from './types.ts';
import { baseName, copyText, stateLabel } from './utils.ts';

function readToolResultText(block: ToolBlock | undefined): string {
  const content = block?.result?.content || block?.content;
  if (!Array.isArray(content)) return '';
  return content
    .filter((c): c is { type: string; text: string } => Boolean(c && c.type === 'text' && typeof c.text === 'string'))
    .map((c) => c.text)
    .join('\n');
}

function tryParseJSON(text: string): Record<string, any> | null {
  try {
    return JSON.parse(text) as Record<string, any>;
  } catch {
    return null;
  }
}

function withToolDisclosure(
  Inner: React.ComponentType<ResolvedToolSlotProps>,
): React.ComponentType<RawToolSlotProps> {
  function SlotDisclosure(props: RawToolSlotProps) {
    const d = props.useDisclosure!(false);
    return <Inner {...props} disclosureOpen={Boolean(d?.open)} disclosureToggle={d?.toggle || (() => {})} />;
  }

  function LocalDisclosure(props: RawToolSlotProps) {
    const [open, setOpen] = React.useState(false);
    return <Inner {...props} disclosureOpen={open} disclosureToggle={() => setOpen((v) => !v)} />;
  }

  return function ToolDisclosureWrapper(props: RawToolSlotProps) {
    return typeof props?.useDisclosure === 'function' ? <SlotDisclosure {...props} /> : <LocalDisclosure {...props} />;
  };
}

export function makeToolView(store: WorkbenchStore, shortName: string) {
  return withToolDisclosure(function BridgeToolRow(props: ResolvedToolSlotProps) {
    const snap = useWorkbench(store);
    const zh = snap.lang === 'zh';
    const open = props.disclosureOpen;
    const toggle = props.disclosureToggle;
    const phase = props.phase;
    const block = props.block || {};
    let args: Record<string, any> = {};
    try {
      args = typeof block.args === 'function' ? block.args() || {} : block.args || {};
    } catch {
      args = {};
    }
    const rawText = phase === 'result' ? readToolResultText(block) : '';
    const parsed = rawText ? tryParseJSON(rawText) : null;
    const isErr = Boolean(block?.isError || block?.result?.isError);
    const sessionId = String(parsed?.session_id || parsed?.session?.id || args.session_id || '');
    const attachCmd = String(parsed?.attach_cmd || parsed?.session?.attach_cmd || '');
    const stateVal = String(parsed?.state || parsed?.session?.state || '');

    const buildHeadline = (): string => {
      if (phase === 'preparing' || phase === 'start') {
        switch (shortName) {
          case 'bridge_watch':
            return zh ? '工作台 · 等待工作端状态变化…' : 'Workbench · Waiting for event…';
          case 'bridge_start':
            return zh ? `启动 ${args.worker || 'worker'} · ${baseName(args.cwd)}` : `Starting ${args.worker || 'worker'}`;
          case 'bridge_approve':
            return zh ? `提交审批 → ${args.session_id || ''}` : `Approving → ${args.session_id || ''}`;
          case 'bridge_send':
            return zh ? `发送指令 → ${args.session_id || ''}` : `Sending → ${args.session_id || ''}`;
          case 'bridge_inspect':
            return zh ? `读取实时画面 · ${args.session_id || ''}` : `Inspecting ${args.session_id || ''}`;
          default:
            return zh ? '同步工作台状态…' : 'Syncing workbench…';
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
          return parsed?.applied
            ? zh
              ? `已审批 (${args.decision || ''})`
              : `Approved (${args.decision || ''})`
            : zh
              ? '审批未执行'
              : 'Approval blocked';
        case 'bridge_send':
          return zh ? `已发送指令 → ${sessionId}` : `Sent → ${sessionId}`;
        case 'bridge_inspect':
          return zh
            ? `终端画面 · ${parsed?.session?.worker || ''} (${stateLabel(stateVal, zh) || sessionId})`
            : `Screen · ${parsed?.session?.worker || ''}`;
        case 'bridge_watch':
          return parsed?.timed_out
            ? zh
              ? '等待超时 · 暂无新事件'
              : 'Watch timed out'
            : zh
              ? `捕获状态：${stateLabel(stateVal, zh)}`
              : `Event: ${stateVal}`;
        default:
          return shortName;
      }
    };

    const dotState = isErr ? 'failed' : phase !== 'result' ? 'working' : stateVal || 'idle';

    return (
      <div className="ab-tool-card">
        <div className="ab-tool-head" onClick={toggle}>
          <div className="ab-row ab-grow">
            <span className={`ab-dot ${dotState}`} />
            <span className="ab-ellipsis" style={{ fontWeight: 500 }}>
              {buildHeadline()}
            </span>
          </div>
          <div className="ab-row">
            {sessionId ? (
              <button
                type="button"
                className="ab-btn sm"
                onClick={(e) => {
                  e.stopPropagation();
                  store.openDockAndSelect(sessionId, props.cwd);
                }}
              >
                {zh ? '在工作台查看' : 'Open'}
              </button>
            ) : null}
            {attachCmd ? (
              <button
                type="button"
                className="ab-btn sm"
                onClick={async (e) => {
                  e.stopPropagation();
                  await copyText(attachCmd);
                  store.showToast(zh ? `已复制：${attachCmd}` : `Copied: ${attachCmd}`);
                }}
              >
                {zh ? '复制接管' : 'Attach'}
              </button>
            ) : null}
            <span className="ab-muted">{open ? '▴' : '▾'}</span>
          </div>
        </div>
        {open ? (
          <div style={{ marginTop: '8px' }}>
            {parsed?.screen || parsed?.alert?.excerpt || parsed?.fresh_screen ? (
              <pre className="ab-pre compact">{parsed.screen || parsed.fresh_screen || parsed.alert.excerpt}</pre>
            ) : rawText ? (
              <pre className="ab-pre compact">{rawText}</pre>
            ) : (
              <div className="ab-muted">{JSON.stringify(args)}</div>
            )}
          </div>
        ) : null}
      </div>
    );
  });
}
