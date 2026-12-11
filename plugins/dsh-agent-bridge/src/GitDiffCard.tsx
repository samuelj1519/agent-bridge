import * as React from 'react';
import { parseUnifiedDiff } from './diff.ts';
import type { WorkbenchState, WorkbenchStore } from './types.ts';

export function GitDiffCard(props: {
  cwd: string;
  snap: WorkbenchState;
  zh: boolean;
  store: WorkbenchStore;
}) {
  const { cwd, snap, zh, store } = props;
  const [expanded, setExpanded] = React.useState(false);
  const [openFiles, setOpenFiles] = React.useState<Record<string, boolean>>({});
  const [loadingFile, setLoadingFile] = React.useState('');

  React.useEffect(() => {
    if (cwd) {
      void store.refreshSpaceGit(cwd);
    }
  }, [cwd, store]);

  const git = snap.spaceGit;
  if (!cwd || !git || !git.is_git || !git.dirty_count || !git.files || git.files.length === 0) {
    return null;
  }

  let totalAdd = 0;
  let totalDel = 0;
  for (const f of git.files) {
    totalAdd += f.added || 0;
    totalDel += f.removed || 0;
  }

  const toggleFile = async (filePath: string) => {
    const nextOpen = !openFiles[filePath];
    setOpenFiles((prev) => ({ ...prev, [filePath]: nextOpen }));
    const cacheKey = `${cwd}::${filePath}`;
    if (nextOpen && !snap.gitDiffCache[cacheKey]) {
      setLoadingFile(filePath);
      await store.loadGitFileDiff(cwd, filePath);
      setLoadingFile((cur) => (cur === filePath ? '' : cur));
    }
  };

  return (
    <div className="ab-git-card">
      <div className="ab-git-head" onClick={() => setExpanded((v) => !v)}>
        <div className="ab-row ab-grow" style={{ minWidth: 0 }}>
          <span style={{ fontWeight: 600 }}>{zh ? '工作区变更' : 'Workspace changes'}</span>
          {git.branch ? <span className="ab-badge">{git.branch}</span> : null}
          <span className="ab-muted">
            {`${git.dirty_count} ${zh ? '个文件' : git.dirty_count === 1 ? 'file' : 'files'}`}
          </span>
          {totalAdd > 0 ? <span className="ab-stat-add">{`+${totalAdd}`}</span> : null}
          {totalDel > 0 ? <span className="ab-stat-del">{`-${totalDel}`}</span> : null}
        </div>
        <div className="ab-row">
          <button
            type="button"
            className="ab-btn sm"
            title={zh ? '刷新工作区变更' : 'Refresh git status'}
            onClick={(e) => {
              e.stopPropagation();
              void store.refreshSpaceGit(cwd);
            }}
          >
            ↻
          </button>
          <span className="ab-muted">{expanded ? '▴' : '▾'}</span>
        </div>
      </div>

      {expanded ? (
        <div className="ab-git-files">
          {git.files.map((f) => {
            const isOpen = Boolean(openFiles[f.path]);
            const cacheKey = `${cwd}::${f.path}`;
            const cached = snap.gitDiffCache[cacheKey];
            const isUntracked = f.status === '??';
            const diffLines = cached?.diff ? parseUnifiedDiff(cached.diff) : [];

            return (
              <div key={f.path}>
                <button type="button" className="ab-git-row" onClick={() => void toggleFile(f.path)}>
                  <span className="ab-row ab-grow" style={{ minWidth: 0 }}>
                    <span className={`ab-badge${f.status === 'D' ? ' err' : isUntracked ? ' warn' : ''}`}>
                      {isUntracked ? 'new' : f.status}
                    </span>
                    <span className="ab-ellipsis">{f.path}</span>
                  </span>
                  <span className="ab-row" style={{ flexShrink: 0 }}>
                    {isUntracked ? (
                      <span className="ab-muted">{zh ? '未跟踪' : 'new'}</span>
                    ) : (
                      <>
                        {f.added > 0 ? <span className="ab-stat-add">{`+${f.added}`}</span> : null}
                        {f.removed > 0 ? <span className="ab-stat-del">{`-${f.removed}`}</span> : null}
                      </>
                    )}
                    <span className="ab-muted">{isOpen ? '▴' : '▾'}</span>
                  </span>
                </button>

                {isOpen ? (
                  loadingFile === f.path && !cached ? (
                    <div className="ab-diff-box ab-muted">{zh ? '正在加载 Diff…' : 'Loading diff…'}</div>
                  ) : cached?.error ? (
                    <div className="ab-diff-box" style={{ color: '#dc2626' }}>
                      {cached.error}
                    </div>
                  ) : cached?.binary ? (
                    <div className="ab-diff-box ab-muted">
                      {zh ? '（二进制文件，暂不内联预览）' : '(binary file — inline preview skipped)'}
                    </div>
                  ) : (
                    <pre className="ab-diff-box">
                      {diffLines.map((line, i) => (
                        <span key={i} className={`ab-diff-line ${line.kind}`}>
                          {line.text || ' '}
                        </span>
                      ))}
                      {cached?.truncated ? (
                        <span className="ab-diff-line meta">
                          {zh ? '…（输出已截断，仅展示前 300 行）' : '… (truncated to first 300 lines)'}
                        </span>
                      ) : null}
                    </pre>
                  )
                ) : null}
              </div>
            );
          })}
          {git.truncated ? (
            <div className="ab-muted" style={{ padding: '6px 10px' }}>
              {zh ? '文件数过多，仅展示前 200 项。' : 'Showing first 200 changed files.'}
            </div>
          ) : null}
        </div>
      ) : null}
    </div>
  );
}
