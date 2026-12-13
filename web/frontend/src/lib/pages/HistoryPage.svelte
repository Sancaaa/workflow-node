<script lang="ts">
  import { ACTION_LABELS, api, formatUnix, safeGitHubUrl } from '../api';
  import type { HistoryEvent } from '../types';

  let events = $state<HistoryEvent[]>([]);
  let loading = $state(true);
  let errorMsg = $state('');

  async function load() {
    const r = await api<{ events: HistoryEvent[] }>('GET', '/api/history');
    loading = false;
    if (!r.ok) {
      errorMsg = r.error || 'Could not load history.';
      return;
    }
    events = r.data.events || [];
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
    <p class="desc">Audit trail of logins, permission refusals, dispatches, gate overrides, freeze switches, and webhooks.</p>
  </div>
</header>

{#if loading}
  <p class="sub">Loading audit trail…</p>
{:else if errorMsg}
  <div class="notice">{errorMsg}</div>
{:else if events.length === 0}
  <div class="empty">No history events yet.</div>
{:else}
  <table>
    <thead>
      <tr><th>When</th><th>User</th><th>Action</th><th>Target</th><th>Result</th><th>Detail</th><th class="col-hide">IP</th></tr>
    </thead>
    <tbody>
      {#each events as ev (ev.id)}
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
