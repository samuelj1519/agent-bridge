import * as React from 'react';
import { effectiveNodeStatus, hasEmergentDependencies, layoutMiniDag } from './dag.ts';
import type { SessionSummary, TaskSummary, WorkbenchState, WorkbenchStore } from './types.ts';
import { matchesWorkspacePath } from './utils.ts';

function statusDotClass(status: string): string {
  switch (status) {
    case 'running':
      return 'working';
    case 'needs_approval':
      return 'needs_approval';
    case 'done':
      return 'idle';
    case 'failed':
      return 'failed';
    case 'skipped':
    default:
      return 'exited';
  }
}

function statusShortLabel(status: string, zh: boolean): string {
  if (!zh) return status;
  switch (status) {
    case 'running':
      return '进行中';
    case 'needs_approval':
      return '待审批';
    case 'done':
      return '已完成';
    case 'failed':
      return '失败';
    case 'skipped':
      return '已跳过';
    default:
      return '待开始';
  }
}

export function MiniDagStrip(props: {
  cwd: string;
  sessions: SessionSummary[];
  selected: SessionSummary | null;
  snap: WorkbenchState;
  zh: boolean;
  store: WorkbenchStore;
  onSelectSession: (sessionId: string) => void;
}) {
  const { cwd, sessions, selected, snap, zh, store, onSelectSession } = props;
  const [collapsed, setCollapsed] = React.useState(false);
  const [activeTaskId, setActiveTaskId] = React.useState('');
  const [menuNodeId, setMenuNodeId] = React.useState('');

  const dagTasks = React.useMemo<TaskSummary[]>(() => {
    const ownedTasks = new Set(snap.space?.ownedTaskIds || []);
    return (snap.tasks || []).filter((t) => {
      if (!hasEmergentDependencies(t.plan_nodes)) return false;
      if (snap.showAllSpaces || !cwd) return true;
      return ownedTasks.has(t.id) || matchesWorkspacePath(t.workspace_dir, cwd);
    });
  }, [snap.tasks, snap.space, snap.showAllSpaces, cwd]);

  const currentTask = React.useMemo(() => {
    if (dagTasks.length === 0) return null;
    if (activeTaskId) {
      const explicit = dagTasks.find((t) => t.id === activeTaskId);
      if (explicit) return explicit;
    }
    if (selected?.task_id) {
      const bySel = dagTasks.find((t) => t.id === selected.task_id);
      if (bySel) return bySel;
    }
    return dagTasks[0];
  }, [dagTasks, activeTaskId, selected?.task_id]);

  // Process-agnostic core rule: strictly 0px hidden when no task has dependency edges!
  if (!currentTask || !currentTask.plan_nodes) {
    return null;
  }

  const sessionsById = new Map<string, SessionSummary>();
  for (const s of sessions) {
    sessionsById.set(s.id, s);
  }
  const layout = layoutMiniDag(currentTask.plan_nodes);

  const applyNodeStatus = async (nodeId: string, nextStatus: string) => {
    setMenuNodeId('');
    try {
      await store.patchTaskPlanNode(currentTask.id, nodeId, nextStatus);
    } catch (err) {
      store.showToast(err instanceof Error ? err.message : String(err), true);
    }
  };

  return (
    <div className="ab-dag-strip" onClick={() => { if (menuNodeId) setMenuNodeId(''); }}>
      <div className="ab-dag-bar">
        <div className="ab-row ab-grow" style={{ minWidth: 0 }}>
          <span className="ab-dag-title">{zh ? '协作进度' : 'Flow'}</span>
          {dagTasks.length > 1 ? (
            <select
              className="ab-select"
              style={{ width: 'auto', height: '22px', padding: '0 6px', fontSize: '11px' }}
              value={currentTask.id}
              onChange={(e) => setActiveTaskId(e.target.value)}
            >
              {dagTasks.map((t) => (
                <option key={t.id} value={t.id}>
                  {t.title}
                </option>
              ))}
            </select>
          ) : (
            <span className="ab-muted ab-ellipsis" style={{ fontSize: '11px' }}>
              {currentTask.title}
            </span>
          )}
        </div>
        <button
          type="button"
          className="ab-btn sm"
          onClick={() => setCollapsed((v) => !v)}
        >
          {collapsed ? (zh ? '展开' : 'Show') : zh ? '折叠' : 'Hide'}
        </button>
      </div>

      {!collapsed ? (
        <div className="ab-dag-scroll">
          <div className="ab-dag-canvas" style={{ width: `${layout.width}px`, height: `${layout.height}px` }}>
            <svg
              className="ab-dag-svg"
              width={layout.width}
              height={layout.height}
              viewBox={`0 0 ${layout.width} ${layout.height}`}
              aria-hidden="true"
            >
              {layout.edges.map((e) => (
                <path key={e.key} d={e.d} className="ab-dag-edge" />
              ))}
            </svg>

            {layout.nodes.map((ln) => {
              const eff = effectiveNodeStatus(ln.node, sessionsById);
              const isSelected = Boolean(ln.node.session_id && selected?.id === ln.node.session_id);
              return (
                <div
                  key={ln.node.id}
                  className={`ab-dag-node ${eff}${isSelected ? ' selected' : ''}`}
                  style={{
                    left: `${ln.x}px`,
                    top: `${ln.y}px`,
                    width: `${ln.w}px`,
                    height: `${ln.h}px`,
                  }}
                  title={`${ln.node.label} · ${statusShortLabel(eff, zh)}${ln.node.session_id ? ` (${ln.node.session_id})` : ''}`}
                  onClick={(e) => {
                    e.stopPropagation();
                    if (ln.node.session_id) {
                      onSelectSession(ln.node.session_id);
                    } else {
                      setMenuNodeId((cur) => (cur === ln.node.id ? '' : ln.node.id));
                    }
                  }}
                  onContextMenu={(e) => {
                    e.preventDefault();
                    e.stopPropagation();
                    setMenuNodeId((cur) => (cur === ln.node.id ? '' : ln.node.id));
                  }}
                >
                  <span className={`ab-dot ${statusDotClass(eff)}`} />
                  <span className="ab-ellipsis ab-grow">{ln.node.label}</span>
                  <button
                    type="button"
                    className="ab-dag-more"
                    aria-label={zh ? '调整节点状态' : 'Node status'}
                    onClick={(e) => {
                      e.stopPropagation();
                      setMenuNodeId((cur) => (cur === ln.node.id ? '' : ln.node.id));
                    }}
                  >
                    ⋯
                  </button>
                </div>
              );
            })}
          </div>

          {menuNodeId ? (
            <div className="ab-dag-actions" onClick={(e) => e.stopPropagation()}>
              <span className="ab-muted" style={{ fontSize: '11px' }}>
                {currentTask.plan_nodes.find((n) => n.id === menuNodeId)?.label}:
              </span>
              <button type="button" className="ab-btn sm" onClick={() => void applyNodeStatus(menuNodeId, 'done')}>
                {zh ? '标记完成' : 'Mark done'}
              </button>
              <button type="button" className="ab-btn sm" onClick={() => void applyNodeStatus(menuNodeId, 'skipped')}>
                {zh ? '跳过此步' : 'Skip'}
              </button>
              <button type="button" className="ab-btn sm" onClick={() => void applyNodeStatus(menuNodeId, 'pending')}>
                {zh ? '恢复待办' : 'Reset'}
              </button>
            </div>
          ) : null}
        </div>
      ) : null}
    </div>
  );
}
