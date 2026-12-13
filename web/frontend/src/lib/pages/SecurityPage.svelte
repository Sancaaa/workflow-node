<script lang="ts">
  import { api, formatIso } from '../api';
  import type { SecurityRow } from '../types';

  let tools = $state<string[]>([]);
  let rows = $state<SecurityRow[]>([]);
  let loading = $state(true);
  let errorMsg = $state('');

  async function load() {
    const r = await api<{ tools: string[]; apps: SecurityRow[] }>('GET', '/api/security');
    loading = false;
    if (!r.ok) {
      errorMsg = r.error || 'Could not load security summaries.';
      return;
    }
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
    <p class="desc">Latest scan summary artifacts reported by each repository.</p>
  </div>
</header>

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
                <span class="sec-problem">{cell.message}</span>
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
