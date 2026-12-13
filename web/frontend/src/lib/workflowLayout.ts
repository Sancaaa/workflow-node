import dagre from '@dagrejs/dagre';
import { Position, type Edge, type Node } from '@xyflow/svelte';
import type { WorkflowIR, WorkflowJobIR } from './types';

export interface CanvasJobData extends Record<string, unknown> {
  jobId: string;
  label: string;
  kind: 'steps' | 'reusable_caller';
  runsOn: string;
  uses: string;
  needsCount: number;
  onPatch?: (jobId: string, patch: Partial<WorkflowJobIR>) => void;
}

export type CanvasFlowNode = Node<CanvasJobData, 'job'>;

const NODE_W = 230;
const NODE_H = 124;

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
      security: { x: 340, y: 60 },
    },
  };
}

export function irToFlow(
  ir: WorkflowIR,
  onPatch: (jobId: string, patch: Partial<WorkflowJobIR>) => void,
): { nodes: CanvasFlowNode[]; edges: Edge[] } {
  const nodes: CanvasFlowNode[] = ir.jobs.map((job, idx) => {
    const pos = ir.layout?.[job.id] ?? { x: 40 + idx * 290, y: 60 };
    const firstUses = job.kind === 'reusable_caller' ? job.uses || '' : job.steps?.[0]?.uses || '';
    return {
      id: job.id,
      type: 'job',
      position: { x: pos.x, y: pos.y },
      data: {
        jobId: job.id,
        label: job.name || job.id,
        kind: job.kind,
        runsOn: job.runs_on || 'ubuntu-latest',
        uses: firstUses,
        needsCount: job.needs?.length || 0,
        onPatch,
      },
    };
  });

  const edges: Edge[] = [];
  for (const job of ir.jobs) {
    for (const dep of job.needs || []) {
      edges.push({
        id: `${dep}->${job.id}`,
        source: dep,
        target: job.id,
      });
    }
  }
  return { nodes, edges };
}

export function applyDagreLayout(nodes: CanvasFlowNode[], edges: Edge[], dir: 'LR' | 'TB' = 'LR'): CanvasFlowNode[] {
  const g = new dagre.graphlib.Graph();
  g.setGraph({ rankdir: dir, nodesep: 36, ranksep: 64 });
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
