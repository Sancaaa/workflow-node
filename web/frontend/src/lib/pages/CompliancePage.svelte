<script lang="ts">
  import { api } from '../api';
  import type { ComplianceRow } from '../types';

  let pipelines = $state('');
  let latestTag = $state('');
  let latestError = $state('');
  let rows = $state<ComplianceRow[]>([]);
  let loading = $state(true);
  let errorMsg = $state('');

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
      Calls to shared <span class="mono">{pipelines || 'Sancaaa/pipelines'}</span> workflows and commit-SHA pinning.
      {#if latestTag}Latest release: <span class="mono">{latestTag}</span>{/if}
    </p>
  </div>
</header>

{#if latestError}
  <div class="notice">{latestError}</div>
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
              <span class="danger">{row.error}</span>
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
            {#if row.flagged}
              <span class="warn">{row.flag}</span>
            {:else}
              <span class="st-ok">OK</span>
            {/if}
          </td>
        </tr>
      {/each}
    </tbody>
  </table>
{/if}
