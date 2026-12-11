import type { PlanNode, SessionSummary } from './types.ts';

export interface LayoutNode {
  node: PlanNode;
  layer: number;
  row: number;
  x: number;
  y: number;
  w: number;
  h: number;
}

export interface LayoutEdge {
  key: string;
  from: string;
  to: string;
  d: string;
}

export interface DagLayout {
  nodes: LayoutNode[];
  edges: LayoutEdge[];
  width: number;
  height: number;
}

export const NODE_W = 116;
export const NODE_H = 26;
export const COL_GAP = 26;
export const ROW_GAP = 8;
export const PAD_X = 6;
export const PAD_Y = 5;

/**
 * Process-agnostic emergence rule: Mini-DAG stays 0px hidden unless at least one valid
 * depends_on dependency edge exists between nodes in the task plan.
 */
export function hasEmergentDependencies(nodes: PlanNode[] | undefined): boolean {
  if (!Array.isArray(nodes) || nodes.length < 2) return false;
  const ids = new Set(nodes.map((n) => n.id));
  for (const n of nodes) {
    if (!Array.isArray(n.depends_on)) continue;
    for (const dep of n.depends_on) {
      if (dep && dep !== n.id && ids.has(dep)) return true;
    }
  }
  return false;
}

export function effectiveNodeStatus(node: PlanNode, sessionsById: Map<string, SessionSummary>): string {
  const base = node.status || 'pending';
  if (base === 'done' || base === 'skipped') return base;
  if (node.session_id) {
    const sess = sessionsById.get(node.session_id);
    if (sess) {
      if (sess.state === 'needs_approval' || sess.state === 'needs_input') return 'needs_approval';
      if (sess.state === 'failed') return 'failed';
      if (sess.state === 'working' || sess.state === 'starting') return 'running';
    }
  }
  return base;
}

export function layoutMiniDag(nodes: PlanNode[]): DagLayout {
  if (!Array.isArray(nodes) || nodes.length === 0) {
    return { nodes: [], edges: [], width: 0, height: 0 };
  }

  const byId = new Map<string, PlanNode>();
  const indegree = new Map<string, number>();
  const dependents = new Map<string, string[]>();
  const layerById = new Map<string, number>();

  for (const n of nodes) {
    byId.set(n.id, n);
    indegree.set(n.id, 0);
    dependents.set(n.id, []);
    layerById.set(n.id, 0);
  }

  for (const n of nodes) {
    const seen = new Set<string>();
    for (const dep of n.depends_on || []) {
      if (!dep || dep === n.id || !byId.has(dep) || seen.has(dep)) continue;
      seen.add(dep);
      dependents.get(dep)!.push(n.id);
      indegree.set(n.id, (indegree.get(n.id) || 0) + 1);
    }
  }

  // Kahn topological layering
  const queue: string[] = [];
  for (const n of nodes) {
    if ((indegree.get(n.id) || 0) === 0) queue.push(n.id);
  }
  const ordered: string[] = [];
  while (queue.length > 0) {
    const cur = queue.shift()!;
    ordered.push(cur);
    const curLayer = layerById.get(cur) || 0;
    for (const nxt of dependents.get(cur) || []) {
      const nextLayer = Math.max(layerById.get(nxt) || 0, curLayer + 1);
      layerById.set(nxt, nextLayer);
      const deg = (indegree.get(nxt) || 1) - 1;
      indegree.set(nxt, deg);
      if (deg === 0) queue.push(nxt);
    }
  }
  // Defensive fallback if any malformed cyclic input reaches the renderer.
  for (const n of nodes) {
    if (!ordered.includes(n.id)) ordered.push(n.id);
  }

  const columns = new Map<number, PlanNode[]>();
  let maxLayer = 0;
  for (const id of ordered) {
    const l = layerById.get(id) || 0;
    maxLayer = Math.max(maxLayer, l);
    if (!columns.has(l)) columns.set(l, []);
    columns.get(l)!.push(byId.get(id)!);
  }

  let maxRows = 1;
  for (const col of columns.values()) {
    maxRows = Math.max(maxRows, col.length);
  }

  const posById = new Map<string, LayoutNode>();
  const layoutNodes: LayoutNode[] = [];
  const totalHeight = PAD_Y * 2 + maxRows * NODE_H + Math.max(0, maxRows - 1) * ROW_GAP;

  for (let l = 0; l <= maxLayer; l++) {
    const col = columns.get(l) || [];
    const colHeight = col.length * NODE_H + Math.max(0, col.length - 1) * ROW_GAP;
    const yOffset = Math.round((totalHeight - colHeight) / 2);
    col.forEach((n, row) => {
      const x = PAD_X + l * (NODE_W + COL_GAP);
      const y = yOffset + row * (NODE_H + ROW_GAP);
      const ln: LayoutNode = { node: n, layer: l, row, x, y, w: NODE_W, h: NODE_H };
      posById.set(n.id, ln);
      layoutNodes.push(ln);
    });
  }

  const edges: LayoutEdge[] = [];
  for (const n of nodes) {
    const to = posById.get(n.id);
    if (!to) continue;
    for (const dep of n.depends_on || []) {
      const from = posById.get(dep);
      if (!from || from.node.id === to.node.id) continue;
      const x1 = from.x + from.w;
      const y1 = from.y + from.h / 2;
      const x2 = to.x;
      const y2 = to.y + to.h / 2;
      const cx = Math.round((x1 + x2) / 2);
      edges.push({
        key: `${dep}->${n.id}`,
        from: dep,
        to: n.id,
        d: `M ${x1} ${y1} C ${cx} ${y1}, ${cx} ${y2}, ${x2} ${y2}`,
      });
    }
  }

  const totalWidth = PAD_X * 2 + (maxLayer + 1) * NODE_W + maxLayer * COL_GAP;
  return { nodes: layoutNodes, edges, width: totalWidth, height: totalHeight };
}
