import dagre from '@dagrejs/dagre';
import { Position, type Edge, type Node } from '@xyflow/svelte';
import type { WorkflowIR, WorkflowJobIR } from './types';

export interface CanvasJobData extends Record<string, unknown> {
  jobId: string;
  label: string;
  kind: 'steps' | 'reusable_caller';
  runsOn: string;
  uses: string;
  stepsCount: number;
  needsCount: number;
}

export type CanvasFlowNode = Node<CanvasJobData, 'job'>;

export const NODE_W = 240;
export const NODE_H = 104;
export const PARALLEL_GAP_Y = 28;
export const STAGE_GAP_X = 84;

export const DEFAULT_CHECKOUT_SHA = 'actions/checkout@11bd71901bbe5b1630ceea73d27597364c9af683';
export const DEFAULT_SECURITY_SHA =
  'Sancaaa/pipelines/.github/workflows/security.yml@3f9c2ab0123456789abcdef0123456789abcdef0';

export function starterWorkflowIR(name = 'CI & Deploy'): WorkflowIR {
  return {
    schema_version: 1,
    name,
    button_ready: true,
    permissions: {},
    on: {
      push: { branches: ['main'] },
      workflow_dispatch: {},
    },
    jobs: [
      {
        id: 'build',
        name: 'Build & Test',
        kind: 'steps',
        runs_on: 'ubuntu-latest',
        permissions: { contents: 'read' },
        steps: [
          { name: 'Checkout', uses: DEFAULT_CHECKOUT_SHA },
          { name: 'Run tests', run: 'go test ./...' },
        ],
      },
      {
        id: 'security',
        name: 'Shared Security Scan',
        kind: 'reusable_caller',
        needs: ['build'],
        permissions: { contents: 'read', 'security-events': 'write' },
        uses: DEFAULT_SECURITY_SHA,
      },
    ],
    layout: {
      build: { x: 40, y: 60 },
      security: { x: 364, y: 60 },
    },
  };
}

/**
 * Computes the next position so parallel jobs in the same stage stack vertically downward
 * rather than stretching horizontally across the canvas.
 */
export function nextParallelPosition(
  jobs: WorkflowJobIR[],
  layout: Record<string, { x: number; y: number }> | undefined,
  targetColumnX?: number,
): { x: number; y: number } {
  const safeLayout = layout || {};
  let colX = targetColumnX;

  if (colX === undefined) {
    const rootXs = jobs
      .filter((j) => !(j.needs && j.needs.length))
      .map((j) => safeLayout[j.id]?.x)
      .filter((x): x is number => typeof x === 'number');
    colX = rootXs.length > 0 ? Math.min(...rootXs) : 40;
  }

  const colYs = jobs
    .map((j) => safeLayout[j.id])
    .filter((pos): pos is { x: number; y: number } => Boolean(pos) && Math.abs(pos.x - colX) < NODE_W * 0.75)
    .map((pos) => pos.y);

  if (colYs.length === 0) {
    return { x: Math.round(colX), y: 40 };
  }

  return {
    x: Math.round(colX),
    y: Math.round(Math.max(...colYs) + NODE_H + PARALLEL_GAP_Y),
  };
}

export function applyDagreLayout(nodes: CanvasFlowNode[], edges: Edge[], dir: 'LR' | 'TB' = 'LR'): CanvasFlowNode[] {
  const g = new dagre.graphlib.Graph();
  g.setGraph({ rankdir: dir, nodesep: PARALLEL_GAP_Y, ranksep: STAGE_GAP_X, marginx: 40, marginy: 40 });
  g.setDefaultEdgeLabel(() => ({}));

  for (const n of nodes) {
    g.setNode(n.id, { width: NODE_W, height: NODE_H });
  }
  for (const e of edges) {
    g.setEdge(e.source, e.target);
  }
  dagre.layout(g);

  return nodes.map((n) => {
    const pt = g.node(n.id);
    if (!pt) return n;
    return {
      ...n,
      sourcePosition: dir === 'LR' ? Position.Right : Position.Bottom,
      targetPosition: dir === 'LR' ? Position.Left : Position.Top,
      position: {
        x: Math.round(pt.x - NODE_W / 2),
        y: Math.round(pt.y - NODE_H / 2),
      },
    };
  });
}

export function irToFlow(ir: WorkflowIR): { nodes: CanvasFlowNode[]; edges: Edge[] } {
  const jobIds = new Set(ir.jobs.map((j) => j.id));
  const edges: Edge[] = [];
  for (const job of ir.jobs) {
    for (const dep of job.needs || []) {
      if (!jobIds.has(dep)) continue;
      edges.push({
        id: `${dep}->${job.id}`,
        source: dep,
        target: job.id,
      });
    }
  }

  const baseNodes: CanvasFlowNode[] = ir.jobs.map((job) => {
    const firstUses = job.kind === 'reusable_caller' ? job.uses || '' : job.steps?.[0]?.uses || '';
    const saved = ir.layout?.[job.id];
    return {
      id: job.id,
      type: 'job',
      sourcePosition: Position.Right,
      targetPosition: Position.Left,
      position: saved ? { x: saved.x, y: saved.y } : { x: 40, y: 40 },
      data: {
        jobId: job.id,
        label: job.name || job.id,
        kind: job.kind,
        runsOn: job.runs_on || 'ubuntu-latest',
        uses: firstUses,
        stepsCount: job.steps?.length || 0,
        needsCount: job.needs?.length || 0,
      },
    };
  });

  if (!ir.layout || Object.keys(ir.layout).length === 0) {
    return { nodes: applyDagreLayout(baseNodes, edges, 'LR'), edges };
  }

  const hasMissing = ir.jobs.some((j) => !ir.layout?.[j.id]);
  if (!hasMissing) {
    return { nodes: baseNodes, edges };
  }

  const laidOut = applyDagreLayout(baseNodes, edges, 'LR');
  const nodes = laidOut.map((n) => {
    const saved = ir.layout?.[n.id];
    return saved ? { ...n, position: { x: saved.x, y: saved.y } } : n;
  });

  return { nodes, edges };
}
