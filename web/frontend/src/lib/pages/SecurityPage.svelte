<script lang="ts">
  import { AlertTriangle, RefreshCw } from '@lucide/svelte';
  import { api, formatIso } from '../api';
  import type { SecurityRow } from '../types';

  let tools = $state<string[]>([]);
  let rows = $state<SecurityRow[]>([]);
  let loading = $state(true);
  let errorMsg = $state('');

  const groupedErrors = $derived.by(() => {
    const map = new Map<string, Set<string>>();
    for (const app of rows) {
      for (const tool of tools) {
        const cell = app.cells[tool];
        if (cell && (cell.state === 'refused' || cell.state === 'error') && cell.message) {
          const set = map.get(cell.message) || new Set<string>();
          set.add(app.name);
          map.set(cell.message, set);
        }
      }
    }
    return [...map.entries()].map(([message, apps]) => ({ message, apps: [...apps] }));
  });

  async function load() {
    const r = await api<{ tools: string[]; apps: SecurityRow[] }>('GET', '/api/security');
    loading = false;
    if (!r.ok) {
      errorMsg = r.error || 'Could not load security summaries.';
      return;
    }
    errorMsg = '';
    tools = r.data.tools || [];
    rows = r.data.apps || [];
  }

  $effect(() => {
    void load();
  });
</script>

<header class="page-head">
  <div>
    <h1>Security</h1>
    <p class="desc">Latest scanner summary artifacts per repository.</p>
  </div>
  <div class="page-actions">
    <button class="btn btn-small" type="button" onclick={() => load()}>
      <RefreshCw size={14} /> Refresh
    </button>
  </div>
</header>

{#if groupedErrors.length > 0}
  <div class="notice">
    <div>
      <strong><AlertTriangle size={14} /> Scanner summaries unavailable:</strong>
      <ul class="notice-list">
        {#each groupedErrors as ge}
          <li>{ge.message} ({ge.apps.join(', ')})</li>
        {/each}
      </ul>
    </div>
  </div>
{/if}

{#if loading}
  <p class="sub">Loading security matrix…</p>
{:else if errorMsg}
  <div class="notice">{errorMsg}</div>
{:else if rows.length === 0}
  <div class="empty">No visible apps.</div>
{:else}
  <table>
    <thead>
      <tr>
        <th>App</th>
        {#each tools as tool}
          <th>{tool}</th>
        {/each}
      </tr>
    </thead>
    <tbody>
      {#each rows as app (app.id)}
        <tr>
          <td class="name">{app.name}<div class="sub">{app.owner}/{app.repo}</div></td>
          {#each tools as tool}
            {@const cell = app.cells[tool]}
            <td class={cell?.stale ? 'sec-cell stale' : 'sec-cell'}>
              {#if !cell || cell.state === 'none'}
                <span class="sub">None</span>
              {:else if cell.state === 'refused' || cell.state === 'error'}
                <span class="sub" title={cell.message}>—</span>
              {:else}
                <div class="sec-counts">
                  C:{cell.critical} H:{cell.high} M:{cell.medium} L:{cell.low}
                </div>
                {#if cell.ignored > 0}
                  <div class="sub">Ignored: {cell.ignored} (exp 7d: {cell.ignored_expiring_7d})</div>
                {/if}
                <div class="sec-age sub">
                  {formatIso(cell.scanned_at)}
                  {#if cell.stale}<span class="stale-mark">stale</span>{/if}
                </div>
              {/if}
            </td>
          {/each}
        </tr>
      {/each}
    </tbody>
  </table>
{/if}
