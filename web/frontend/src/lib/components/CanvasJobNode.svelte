<script lang="ts">
  import { Handle, Position, type NodeProps } from '@xyflow/svelte';
  import { ShieldCheck, Terminal } from '@lucide/svelte';
  import type { CanvasFlowNode } from '../workflowLayout';

  let {
    data,
    selected = false,
    isConnectable = true,
    sourcePosition = Position.Right,
    targetPosition = Position.Left,
  }: NodeProps<CanvasFlowNode> = $props();

  function shortUses(uses: string): string {
    const clean = (uses || '').replace(/@[0-9a-f]{7,40}$/i, '').trim();
    if (!clean) return '';
    const idx = clean.indexOf('/.github/workflows/');
    if (idx !== -1) {
      const repo = clean.slice(0, idx);
      const file = clean.slice(idx + '/.github/workflows/'.length);
      return `${repo} · ${file}`;
    }
    return clean;
  }
</script>

<div class="wf-job-node" class:selected>
  <Handle type="target" position={targetPosition} {isConnectable} />

  <div class="wf-job-head">
    <span class="wf-job-id">
      {#if data.kind === 'reusable_caller'}
        <ShieldCheck size={14} />
      {:else}
        <Terminal size={14} />
      {/if}
      <span class="wf-job-id-text">{data.jobId}</span>
    </span>
    <span class="tag">{data.kind === 'reusable_caller' ? 'caller' : 'steps'}</span>
  </div>

  <div class="wf-job-title" title={data.label}>{data.label}</div>

  <div class="wf-job-meta">
    {#if data.kind === 'reusable_caller'}
      <span class="wf-job-chip mono" title={data.uses || ''}>
        {shortUses(data.uses) || 'reusable workflow'}
      </span>
    {:else}
      <span class="wf-job-chip">{data.runsOn}</span>
      <span class="wf-job-stat">{data.stepsCount} {data.stepsCount === 1 ? 'step' : 'steps'}</span>
    {/if}
    {#if data.needsCount > 0}
      <span class="wf-job-stat">{data.needsCount} {data.needsCount === 1 ? 'dep' : 'deps'}</span>
    {/if}
  </div>

  <Handle type="source" position={sourcePosition} {isConnectable} />
</div>
