<script lang="ts">
  import { RefreshCw } from '@lucide/svelte';
  import { ACTION_LABELS, api, formatUnix, safeGitHubUrl } from '../api';
  import type { HistoryEvent } from '../types';

  let events = $state<HistoryEvent[]>([]);
  let loading = $state(true);
  let errorMsg = $state('');
  let search = $state('');
  let resultFilter = $state('all');

  const filtered = $derived.by(() => {
    const q = search.trim().toLowerCase();
    return events.filter((ev) => {
      if (resultFilter !== 'all' && ev.result !== resultFilter) return false;
      if (!q) return true;
      const actionLabel = (ACTION_LABELS[ev.action] || ev.action).toLowerCase();
      return (
        (ev.username || '').toLowerCase().includes(q) ||
        actionLabel.includes(q) ||
        (ev.target || '').toLowerCase().includes(q) ||
        (ev.detail || '').toLowerCase().includes(q)
      );
    });
  });

  async function load() {
    const r = await api<{ events: HistoryEvent[] }>('GET', '/api/history');
    loading = false;
    if (!r.ok) {
      errorMsg = r.error || 'Could not load history.';
      return;
    }
    errorMsg = '';
    events = (r.data.events || []).slice().sort((a, b) => (b.at - a.at) || (b.id - a.id));
  }

  $effect(() => {
    void load();
  });

  function extractRunLink(e: HistoryEvent): string {
    if (e.action !== 'button.run') return '';
    const match = /https:\/\/github\.com\/\S+/.exec(e.detail);
    return match ? safeGitHubUrl(match[0]) : '';
  }
</script>

<header class="page-head">
  <div>
    <h1>History</h1>
    <p class="desc">Security, access, and deployment audit log.</p>
  </div>
  <div class="page-actions">
    <button class="btn btn-small" type="button" onclick={() => load()}>
      <RefreshCw size={14} /> Refresh
    </button>
  </div>
</header>

<div class="toolbar toolbar-end">
  <label class="field">
    <span>Search</span>
    <input class="input input-small" type="search" placeholder="User, target, action…" bind:value={search} />
  </label>
  <label class="field">
    <span>Result</span>
    <select class="input input-small" bind:value={resultFilter}>
      <option value="all">All</option>
      <option value="ok">ok</option>
      <option value="refused">refused</option>
      <option value="failed">failed</option>
    </select>
  </label>
</div>

{#if loading}
  <p class="sub">Loading audit trail…</p>
{:else if errorMsg}
  <div class="notice">{errorMsg}</div>
{:else if filtered.length === 0}
  <div class="empty">No matching history events.</div>
{:else}
  <table>
    <thead>
      <tr><th>When</th><th>User</th><th>Action</th><th>Target</th><th>Result</th><th>Detail</th><th class="col-hide">IP</th></tr>
    </thead>
    <tbody>
      {#each filtered as ev, idx (`${ev.id}-${idx}`)}
        {@const url = extractRunLink(ev)}
        <tr>
          <td class="num sub">{formatUnix(ev.at)}</td>
          <td>{ev.username || '—'}</td>
          <td>{ACTION_LABELS[ev.action] || ev.action}</td>
          <td>{ev.target || '—'}</td>
          <td class={`st-${ev.result}`}>{ev.result}</td>
          <td class="wrap">
            {ev.detail}
            {#if url}
              · <a href={url} target="_blank" rel="noopener noreferrer">open run</a>
            {/if}
          </td>
          <td class="col-hide sub">{ev.ip}</td>
        </tr>
      {/each}
    </tbody>
  </table>
{/if}
