<script lang="ts">
  import { AlertTriangle, RefreshCw } from '@lucide/svelte';
  import { api } from '../api';
  import type { ComplianceRow } from '../types';

  let pipelines = $state('');
  let latestTag = $state('');
  let latestError = $state('');
  let rows = $state<ComplianceRow[]>([]);
  let loading = $state(true);
  let errorMsg = $state('');

  const groupedErrors = $derived.by(() => {
    const map = new Map<string, string[]>();
    for (const r of rows) {
      if (!r.error) continue;
      const list = map.get(r.error) || [];
      list.push(r.name);
      map.set(r.error, list);
    }
    return [...map.entries()].map(([message, apps]) => ({ message, apps }));
  });

  async function load() {
    const r = await api<{
      pipelines: string;
      latest_tag: string;
      latest_error: string;
      apps: ComplianceRow[];
    }>('GET', '/api/compliance');
    loading = false;
    if (!r.ok) {
      errorMsg = r.error || 'Could not load compliance.';
      return;
    }
    errorMsg = '';
    pipelines = r.data.pipelines || '';
    latestTag = r.data.latest_tag || '';
    latestError = r.data.latest_error || '';
    rows = r.data.apps || [];
  }

  $effect(() => {
    void load();
  });
</script>

<header class="page-head">
  <div>
    <h1>Compliance</h1>
    <p class="desc">
      Shared <span class="mono">{pipelines || 'Sancaaa/pipelines'}</span> workflows and commit-SHA pins.
      {#if latestTag}Latest: <span class="mono">{latestTag}</span>{/if}
    </p>
  </div>
  <div class="page-actions">
    <button class="btn btn-small" type="button" onclick={() => load()}>
      <RefreshCw size={14} /> Refresh
    </button>
  </div>
</header>

{#if latestError}
  <div class="notice">{latestError}</div>
{/if}

{#if groupedErrors.length > 0}
  <div class="notice">
    <div>
      <strong><AlertTriangle size={14} /> Unable to inspect workflows:</strong>
      <ul class="notice-list">
        {#each groupedErrors as err}
          <li>{err.message} ({err.apps.join(', ')})</li>
        {/each}
      </ul>
    </div>
  </div>
{/if}

{#if loading}
  <p class="sub">Checking repository workflows…</p>
{:else if errorMsg}
  <div class="notice">{errorMsg}</div>
{:else}
  <table>
    <thead>
      <tr><th>App</th><th>Calls</th><th>Status</th></tr>
    </thead>
    <tbody>
      {#each rows as row (row.id)}
        <tr>
          <td class="name">{row.name}<div class="sub">{row.owner}/{row.repo}</div></td>
          <td>
            {#if row.error}
              <span class="tag tag-muted" title={row.error}>Unavailable</span>
            {:else if row.calls.length === 0}
              <span class="sub">None</span>
            {:else}
              {#each row.calls as call}
                <div class={call.state === 'current' || call.state === 'pinned' ? 'pipe-call pipe-ok' : 'pipe-call pipe-warn'}>
                  <span class="mono">{call.workflow}</span> → {call.file}@{call.ref.slice(0, 12)}
                  {#if call.tag} ({call.tag}){/if} · {call.state}
                </div>
              {/each}
            {/if}
          </td>
          <td>
            {#if row.error}
              <span class="tag tag-danger" title={row.error}><AlertTriangle size={12} /> Error</span>
            {:else if row.flagged}
              <span class="tag tag-warn">{row.flag}</span>
            {:else}
              <span class="tag tag-ok">OK</span>
            {/if}
          </td>
        </tr>
      {/each}
    </tbody>
  </table>
{/if}
