import type * as React from 'react';

export const PLUGIN_ID = '@local/dsh-agent-bridge';
export const TAB_KIND = 'agent-bridge-fleet';
export const STYLE_ID = 'ab-dsh-workbench-styles';

export type WorkerState =
  | 'needs_approval'
  | 'needs_input'
  | 'failed'
  | 'working'
  | 'starting'
  | 'idle'
  | 'exited'
  | string;

export interface AlertCard {
  category?: string;
  summary?: string;
  excerpt?: string;
  suggestions?: string[];
}

export interface SessionSummary {
  id: string;
  task_id?: string;
  manager: string;
  native_id: string;
  worker: string;
  title?: string;
  cwd?: string;
  state: WorkerState;
  progress?: string;
  updated_at?: number;
  screen_hash?: string;
  attach_cmd?: string;
  alert?: AlertCard;
}

export interface PlanNode {
  id: string;
  label: string;
  status?: 'pending' | 'running' | 'done' | 'failed' | 'skipped' | string;
  session_id?: string;
  depends_on?: string[];
}

export interface TaskSummary {
  id: string;
  title: string;
  goal: string;
  workspace_dir: string;
  status: string;
  handoff_summary?: string;
  last_user_agent?: string;
  plan_nodes?: PlanNode[];
}

export interface TimelineEntry {
  seq: number;
  kind: string;
  summary: string;
  created_at: number;
}

export interface InspectOutput {
  session?: SessionSummary;
  screen?: string;
  ansi_screen?: string;
  ansi?: boolean;
  screen_hash?: string;
  render_hash?: string;
  alert?: AlertCard;
  timeline?: TimelineEntry[];
  handoff_note?: string;
  task_status?: string;
  stopped?: boolean;
}

export interface InspectBatchItem {
  session_id: string;
  state?: WorkerState;
  progress?: string;
  screen_hash?: string;
  render_hash?: string;
  unchanged?: boolean;
  ansi?: boolean;
  screen?: string;
  ansi_screen?: string;
  alert?: AlertCard;
  error?: string;
}

export interface WatchSnapshot {
  sessionId?: string;
  mode: 'off' | 'quiet' | 'active' | string;
  taskId: string;
  activeTasks: Record<string, string>;
  autoWakeCount: number;
  maxAutoWakeups: number;
}

export interface SpaceOwnership {
  ownedSessionIds: string[];
  ownedTaskIds: string[];
}

export interface ApprovalConflict {
  screenHash: string;
  freshScreen: string;
  attachCmd: string;
  message: string;
}

export interface ToastMessage {
  text: string;
  isError: boolean;
  id: number;
}

export interface SpaceFeedItem {
  seq: number;
  kind: string;
  session_id?: string;
  task_id?: string;
  worker?: string;
  manager?: string;
  title?: string;
  state?: string;
  summary: string;
  tool_name?: string;
  files?: string[];
  detail?: string;
  created_at: number;
}

export interface SpaceGitFile {
  path: string;
  status: string;
  added: number;
  removed: number;
}

export interface SpaceGitSummary {
  is_git: boolean;
  branch?: string;
  dirty_count?: number;
  files?: SpaceGitFile[];
  truncated?: boolean;
}

export interface SpaceGitFileDiff {
  is_git: boolean;
  file?: string;
  status?: string;
  diff?: string;
  binary?: boolean;
  truncated?: boolean;
  error?: string;
}

export interface ChatReceipt {
  id: string;
  text: string;
  isError?: boolean;
  createdAt: number;
}

export interface WorkbenchState {
  connected: boolean;
  offlineError: string;
  managers: string[];
  tasks: TaskSummary[];
  sessions: SessionSummary[];
  watch: WatchSnapshot;
  space: SpaceOwnership;
  selectedBySpace: Record<string, string>;
  showAllSpaces: boolean;
  lang: 'zh' | 'en';
  dockVisible: boolean;
  primaryMode: 'chat' | 'terminal';
  terminalLayout: 'single' | 'grid';
  spaceFeed: SpaceFeedItem[];
  spaceFeedMaxSeq: number;
  spaceFeedCwd: string;
  spaceGit: SpaceGitSummary | null;
  spaceGitCwd: string;
  gitDiffCache: Record<string, SpaceGitFileDiff>;
  chatReceipts: ChatReceipt[];
  dismissedFailed: Record<string, boolean>;
  drafts: Record<string, string>;
  conflicts: Record<string, ApprovalConflict>;
  inspectCache: Record<string, InspectOutput>;
  toast: ToastMessage | null;
}

export interface StartWorkerInput {
  worker: string;
  cwd: string;
  prompt: string;
  task_id?: string;
  title?: string;
  manager?: string;
}

export interface ApproveResult {
  ok: boolean;
  res?: unknown;
  error?: string;
}

export interface WorkbenchStore {
  getSnapshot: () => WorkbenchState;
  subscribe: (fn: () => void) => () => void;
  setActiveSpaceContext: (sessionId: string, cwd?: string) => void;
  trackDockMount: (mounted: boolean) => void;
  setShowAllSpaces: (v: boolean) => void;
  setPrimaryMode: (mode: 'chat' | 'terminal') => void;
  setTerminalLayout: (layout: 'single' | 'grid') => void;
  setLang: (lang: 'zh' | 'en') => void;
  setDraft: (sessionId: string, text: string) => void;
  dismissFailed: (sessionId: string) => void;
  getSelectedSessionId: (spaceSessions: SessionSummary[], cwd?: string) => string;
  selectSession: (sessionId: string, cwd?: string) => void;
  showToast: (text: string, isError?: boolean) => void;
  refresh: () => Promise<unknown>;
  inspectSession: (sessionId: string, lines?: number, extra?: Record<string, unknown>) => Promise<InspectOutput | null>;
  inspectBatch: (sessionIds: string[], lines?: number, ansi?: boolean) => Promise<void>;
  approveSession: (sessionId: string, decision: string, expectedScreenHash: string) => Promise<ApproveResult>;
  sendInput: (sessionId: string, text: string, idempotencyKey?: string) => Promise<void>;
  refreshSpaceFeed: (cwd: string, reset?: boolean) => Promise<void>;
  refreshSpaceGit: (cwd: string) => Promise<void>;
  loadGitFileDiff: (cwd: string, file: string) => Promise<SpaceGitFileDiff>;
  addChatReceipt: (text: string, isError?: boolean) => void;
  patchTaskPlanNode: (taskId: string, nodeId: string, status: string) => Promise<void>;
  startWorker: (input: StartWorkerInput) => Promise<{ session_id?: string; task_id?: string }>;
  stopSession: (sessionId: string) => Promise<void>;
  saveHandoff: (sessionId: string, handoffNote: string) => Promise<void>;
  setWatch: (patch: { mode?: string; taskId?: string }) => Promise<void>;
  feedToAgent: (sessionId: string, instruction?: string) => Promise<void>;
  openDockAndSelect: (sessionId: string, cwd?: string) => void;
  startStreaming: () => () => void;
}

export interface DshSessionsState {
  byId?: Record<string, { cwd?: string } | undefined>;
}

export interface RawSpaceProps {
  sessionId?: string;
  cwd?: string;
  useSessions?: <T>(selector: (state: DshSessionsState) => T) => T;
}

export interface ResolvedSpaceProps extends RawSpaceProps {
  resolvedSessionId: string;
  resolvedCwd: string;
}

export interface ToolBlock {
  args?: (() => Record<string, unknown>) | Record<string, unknown>;
  isError?: boolean;
  content?: Array<{ type?: string; text?: string }>;
  result?: {
    isError?: boolean;
    content?: Array<{ type?: string; text?: string }>;
  };
}

export interface RawToolSlotProps {
  phase?: string;
  block?: ToolBlock;
  cwd?: string;
  useDisclosure?: (initial: boolean) => { open?: boolean; toggle?: () => void };
}

export interface ResolvedToolSlotProps extends RawToolSlotProps {
  disclosureOpen: boolean;
  disclosureToggle: () => void;
}

export interface DshTransport {
  fetch?: typeof fetch;
}

export interface DshClientContext {
  effect: (fn: () => void | (() => void), label?: string) => void;
  on?: (event: string, listener: () => void) => () => void;
  sidebarRight?: {
    openTab?: (kind: string) => void;
  };
  sidebarRightTabs: {
    register: (def: {
      id: string;
      kind: string;
      priority: string;
      title: () => string;
      guide: Array<{
        id: string;
        order: number;
        title: () => string;
        description: () => string;
      }>;
    }) => () => void;
  };
  slots: {
    inject: (name: string, registerFn: () => () => void) => void;
    register: (
      meta: { name: string; key?: string; id?: string; order?: number },
      component: React.ComponentType<any>,
    ) => () => void;
  };
}

declare global {
  // Provided by DSH web/desktop runtime when available.
  // eslint-disable-next-line no-var
  var __DSH_TRANSPORT__: DshTransport | undefined;
}
