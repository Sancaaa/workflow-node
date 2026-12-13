<script lang="ts">
  import { AlertTriangle, RefreshCw, RotateCcw } from '@lucide/svelte';
  import { api, formatIso, safeGitHubUrl } from '../api';
  import { sseStore } from '../sse.svelte';
  import Dialog from '../components/Dialog.svelte';
  import type { EnvironmentView, FreezeState, MatrixAppRow, MatrixDeployButton } from '../types';

  let columns = $state<string[]>(['staging', 'production']);
  let rows = $state<MatrixAppRow[]>([]);
  let freeze = $state<FreezeState>({ enabled: false, reason: '', set_by: '', set_at: 0 });
  let loading = $state(true);
  let errorMsg = $state('');
  let statusMsg = $state('');

  // Quick Rollback modal state
  let rollbackRow = $state<MatrixAppRow | null>(null);
  let selectedBtnId = $state<number>(0);
  let rollbackEnv = $state('production');
  let rollbackVersion = $state('');
  let confirmName = $state('');
  let overrideReason = $state('');
  let gateList = $state<string[]>([]);
  let needOverride = $state(false);
  let rollbackErr = $state('');
  let rollbackBusy = $state(false);

  const selectedButton = $derived<MatrixDeployButton | null>(
    rollbackRow?.deploy_buttons.find((b) => b.id === selectedBtnId) ?? null,
  );

  const groupedErrors = $derived.by(() => {
    const map = new Map<string, string[]>();
    for (const r of rows) {
      if (!r.error) continue;
      const list = map.get(r.error) || [];
      list.push(r.app_name);
      map.set(r.error, list);
    }
    return [...map.entries()].map(([message, appNames]) => ({ message, appNames }));
  });

  function envCell(row: MatrixAppRow, envName: string): EnvironmentView | undefined {
    return row.environments.find((e) => e.name === envName);
  }

  async function loadMatrix() {
    const r = await api<{
      columns: string[];
      rows: MatrixAppRow[];
      freeze: FreezeState;
    }>('GET', '/api/matrix');
    loading = false;
    if (!r.ok) {
      errorMsg = r.error || 'Could not load Environment Matrix.';
      return;
    }
    errorMsg = '';
    columns = r.data.columns || ['staging', 'production'];
    rows = r.data.rows || [];
    if (r.data.freeze) freeze = r.data.freeze;
  }

  $effect(() => {
    void sseStore.updateVersion;
    void loadMatrix();
  });

  function openRollback(row: MatrixAppRow) {
    rollbackRow = row;
    statusMsg = '';
    rollbackErr = '';
    confirmName = '';
    overrideReason = '';
    gateList = [];
    needOverride = freeze.enabled;
    rollbackVersion = row.previous_version || row.latest_release || '';
    const pressable = row.deploy_buttons.filter((b) => b.can_press);
    const prodBtn = pressable.find((b) => b.env_scope === 'production') || pressable[0];
    selectedBtnId = prodBtn ? prodBtn.id : 0;
    rollbackEnv = prodBtn?.env_scope || 'production';
  }

  async function submitRollback(e: SubmitEvent) {
    e.preventDefault();
    if (!rollbackRow || !selectedBtnId) return;
    rollbackErr = '';
    rollbackBusy = true;
    const r = await api<{ dispatch?: { id: number }; error?: string; gate?: string[] }>(
      'POST',
      `/api/apps/${rollbackRow.app_id}/rollback`,
      {
        button_id: selectedBtnId,
        version: rollbackVersion.trim(),
        environment: rollbackEnv,
        confirm: confirmName,
        override_reason: overrideReason,
      },
    );
    rollbackBusy = false;
    if (!r.ok) {
      rollbackErr = r.error || 'Quick rollback failed.';
      if (r.status === 409 && Array.isArray(r.data.gate)) {
        gateList = r.data.gate;
        needOverride = true;
      }
      return;
    }
    const name = rollbackRow.app_name;
    rollbackRow = null;
    statusMsg = `Rollback dispatch queued for ${name} -> ${rollbackVersion}.`;
    await loadMatrix();
  }
</script>

<header class="page-head">
  <div>
    <h1>Env Matrix</h1>
    <p class="desc">Live versions by environment, drift, and rollbacks.</p>
  </div>
  <div class="page-actions">
    <button class="btn btn-small" type="button" onclick={() => loadMatrix()}>
      <RefreshCw size={14} /> Refresh
    </button>
  </div>
</header>

{#if freeze.enabled}
  <div class="freeze-banner">
    <div class="freeze-banner-title">
      <AlertTriangle size={16} /> Global Deployment Freeze ACTIVE: {freeze.reason}
    </div>
    <span class="sub">Production rollbacks require an admin break-glass override reason.</span>
  </div>
{/if}

{#if errorMsg}
  <div class="notice">{errorMsg}</div>
{/if}
{#if statusMsg}
  <div class="notice st-ok">{statusMsg}</div>
{/if}
{#if groupedErrors.length > 0}
  <div class="notice">
    <div>
      <strong><AlertTriangle size={14} /> Drift comparison unavailable:</strong>
      <ul class="notice-list">
        {#each groupedErrors as ge}
          <li>{ge.message} ({ge.appNames.join(', ')})</li>
        {/each}
      </ul>
    </div>
  </div>
{/if}

{#if loading}
  <p class="sub">Computing environment matrix…</p>
{:else if rows.length === 0}
  <div class="empty">No apps visible for your account.</div>
{:else}
  <table>
    <thead>
      <tr>
        <th>App</th>
        {#each columns as col}
          <th>{col}</th>
        {/each}
        <th>Drift vs Prod</th>
        <th>Latest Release</th>
        <th class="col-act">Rollback</th>
      </tr>
    </thead>
    <tbody>
      {#each rows as row (row.app_id)}
        {@const pressable = row.deploy_buttons.filter((b) => b.can_press)}
        <tr>
          <td>
            <div class="name">{row.app_name}</div>
            <div class="sub mono">{row.owner}/{row.repo}</div>
          </td>
          {#each columns as col}
            {@const cell = envCell(row, col)}
            <td>
              {#if cell}
                <div class="mono">
                  {#if safeGitHubUrl(cell.run_url)}
                    <a href={safeGitHubUrl(cell.run_url)} target="_blank" rel="noopener noreferrer">{cell.version}</a>
                  {:else}
                    {cell.version}
                  {/if}
                  {#if cell.short}
                    <span class="sub">({cell.short})</span>
                  {/if}
                </div>
                <div class="sub num">{formatIso(cell.ran_at)}</div>
              {:else}
                <span class="sub">—</span>
              {/if}
            </td>
          {/each}
          <td>
            {#if row.error}
              <span class="tag tag-muted" title={row.error}>Unavailable</span>
            {:else if row.ahead_of_prod !== undefined}
              {@const cmpUrl = safeGitHubUrl(row.compare_url)}
              {#if cmpUrl}
                <a href={cmpUrl} target="_blank" rel="noopener noreferrer">
                  {row.ahead_of_prod} commits ahead of Prod
                </a>
              {:else}
                <span>{row.ahead_of_prod} commits ahead of Prod</span>
              {/if}
            {:else}
              <span class="sub">—</span>
            {/if}
          </td>
          <td class="mono">{row.latest_release || '—'}</td>
          <td class="col-act">
            <button
              class="btn btn-small"
              type="button"
              disabled={pressable.length === 0 || !row.previous_version}
              onclick={() => openRollback(row)}
            >
              <RotateCcw size={13} /> Quick Rollback
            </button>
          </td>
        </tr>
      {/each}
    </tbody>
  </table>
{/if}

<Dialog
  open={rollbackRow !== null}
  title={rollbackRow ? `Quick Rollback · ${rollbackRow.app_name}` : ''}
  onclose={() => { rollbackRow = null; }}
>
  {#if rollbackRow}
    <form onsubmit={submitRollback}>
      <label class="field">
        <span>Deploy button</span>
        <select class="input" bind:value={selectedBtnId}>
          {#each rollbackRow.deploy_buttons.filter((b) => b.can_press) as btn}
            <option value={btn.id}>{btn.label} ({btn.workflow})</option>
          {/each}
        </select>
      </label>

      <label class="field">
        <span>Target version to re-deploy</span>
        <input class="input mono" type="text" required bind:value={rollbackVersion} placeholder="v1.0.0" />
        {#if rollbackRow.previous_version}
          <span class="hint">Previous known-good release: {rollbackRow.previous_version}</span>
        {/if}
      </label>

      {#if selectedButton?.strong_confirm || selectedButton?.env_scope === 'production' || rollbackEnv === 'production'}
        <label class="field">
          <span>Type <code>{rollbackRow.app_name}</code> to confirm production rollback</span>
          <input class="input" type="text" required bind:value={confirmName} placeholder={rollbackRow.app_name} />
        </label>
      {/if}

      {#if needOverride || gateList.length > 0}
        <div class="gate-box">
          {#if gateList.length > 0}
            <ul class="gate-list">
              {#each gateList as g}
                <li>{g}</li>
              {/each}
            </ul>
          {/if}
          <label class="field">
            <span>Admin override reason (10–500 chars)</span>
            <input
              class="input"
              type="text"
              minlength={10}
              maxlength={500}
              required={needOverride}
              bind:value={overrideReason}
              placeholder="Incident ticket or break-glass justification"
            />
          </label>
        </div>
      {/if}

      {#if rollbackErr}<div class="form-error">{rollbackErr}</div>{/if}
      <div class="dialog-actions">
        <button class="btn" type="button" onclick={() => { rollbackRow = null; }}>Cancel</button>
        <button class="btn btn-danger" type="submit" disabled={rollbackBusy || !selectedBtnId}>
          {rollbackBusy ? 'Rolling back…' : 'Execute Rollback'}
        </button>
      </div>
    </form>
  {/if}
</Dialog>
