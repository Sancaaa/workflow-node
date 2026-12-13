<script lang="ts">
  import { Handle, Position, type NodeProps } from '@xyflow/svelte';
  import { ShieldCheck, Terminal } from '@lucide/svelte';
  import type { CanvasFlowNode } from '../workflowLayout';

  let {
    id,
    data,
    selected = false,
    isConnectable = true,
    sourcePosition = Position.Right,
    targetPosition = Position.Left,
  }: NodeProps<CanvasFlowNode> = $props();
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
      {data.jobId}
    </span>
    <span class="tag">{data.kind === 'reusable_caller' ? 'caller' : 'steps'}</span>
  </div>

  <input
    class="input nodrag"
    type="text"
    aria-label="Job name"
    value={data.label}
    oninput={(e) => data.onPatch?.(id, { name: e.currentTarget.value })}
  />

  {#if data.kind === 'steps'}
    <select
      class="input nodrag"
      aria-label="Runner"
      value={data.runsOn}
      onchange={(e) => data.onPatch?.(id, { runs_on: e.currentTarget.value })}
    >
      <option value="ubuntu-latest">ubuntu-latest</option>
      <option value="ubuntu-24.04">ubuntu-24.04</option>
      <option value="self-hosted">self-hosted</option>
    </select>
  {/if}

  <div class="wf-job-foot sub">needs: {data.needsCount}</div>

  <Handle type="source" position={sourcePosition} {isConnectable} />
</div>
