<script lang="ts">
  import { AlertTriangle, FileText, RefreshCw, RotateCcw } from '@lucide/svelte';
  import { api, formatIso, safeGitHubUrl } from '../api';
  import { sseStore } from '../sse.svelte';
  import Dialog from '../components/Dialog.svelte';
  import type { AppInfo, InboxFailureItem, JobLogTail } from '../types';

  let apps = $state<AppInfo[]>([]);
  let failures = $state<InboxFailureItem[]>([]);
  let repoErrors = $state<Array<{ app_id: number; app_name: string; error: string }>>([]);
  let appFilter = $state('');
  let selectedKeys = $state<string[]>([]);
  let loading = $state(true);
  let errorMsg = $state('');
  let actionNote = $state('');
  let bulkBusy = $state(false);

  // Bounded log viewer modal state (in-memory only, never persisted)
  let logsOpen = $state(false);
  let logsTitle = $state('');
  let logsBusy = $state(false);
  let logsErr = $state('');
  let logTails = $state<JobLogTail[]>([]);

  const groupedRepoErrors = $derived.by(() => {
    const map = new Map<string, string[]>();
    for (const re of repoErrors) {
      const list = map.get(re.error) || [];
      list.push(re.app_name);
      map.set(re.error, list);
    }
    return [...map.entries()].map(([message, appNames]) => ({ message, appNames }));
  });

  const allSelectedErrored = $derived.by(() => {
    const selectedCount = appFilter ? 1 : apps.length;
    return selectedCount > 0 && repoErrors.length >= selectedCount;
  });

  function keyOf(item: InboxFailureItem): string {
    return `${item.app_id}:${item.id}`;
  }

  async function loadInbox() {
    const qs = appFilter ? `?app_id=${encodeURIComponent(appFilter)}` : '';
    const [appsRes, inboxRes] = await Promise.all([
      api<{ apps: AppInfo[] }>('GET', '/api/apps'),
      api<{
        failures: InboxFailureItem[];
        errors: Array<{ app_id: number; app_name: string; error: string }>;
      }>('GET', `/api/inbox/failures${qs}`),
    ]);
    loading = false;
    if (appsRes.ok) {
      apps = appsRes.data.apps || [];
    }
    if (!inboxRes.ok) {
      errorMsg = inboxRes.error || 'Could not load Failure Inbox.';
      return;
    }
    errorMsg = '';
    failures = inboxRes.data.failures || [];
    repoErrors = inboxRes.data.errors || [];
    const valid = new Set(failures.map(keyOf));
    selectedKeys = selectedKeys.filter((k) => valid.has(k));
  }

  $effect(() => {
    void appFilter;
    void sseStore.updateVersion;
    void loadInbox();
  });

  function toggleSelection(item: InboxFailureItem) {
    const k = keyOf(item);
    if (selectedKeys.includes(k)) {
      selectedKeys = selectedKeys.filter((x) => x !== k);
    } else {
      selectedKeys = [...selectedKeys, k];
    }
  }

  function selectAllRerunnable() {
    selectedKeys = failures.filter((f) => f.can_rerun).map(keyOf);
  }

  function clearSelection() {
    selectedKeys = [];
  }

  async function rerunOne(item: InboxFailureItem) {
    actionNote = '';
    const r = await api<{ ok: boolean }>('POST', `/api/apps/${item.app_id}/runs/${item.id}/rerun-failed`, {});
    if (!r.ok) {
      errorMsg = r.error || 'Could not re-run failed jobs.';
      return;
    }
    actionNote = `Re-run queued for ${item.app_name} run #${item.id}.`;
    await loadInbox();
  }

  async function bulkRerun() {
    actionNote = '';
    const items = failures
      .filter((f) => selectedKeys.includes(keyOf(f)))
      .map((f) => ({ app_id: f.app_id, run_id: f.id }));
    if (items.length === 0) return;

    bulkBusy = true;
    const r = await api<{ restarted: number; results: Array<{ ok: boolean; message: string }> }>(
      'POST',
      '/api/inbox/rerun-failed',
      { items },
    );
    bulkBusy = false;
    if (!r.ok) {
      errorMsg = r.error || 'Bulk re-run failed.';
      return;
    }
    actionNote = `Queued failed-job re-run for ${r.data.restarted}/${items.length} run(s).`;
    selectedKeys = [];
    await loadInbox();
  }

  async function openLogs(item: InboxFailureItem) {
    logsTitle = `${item.app_name} · ${item.name || item.workflow} (#${item.id})`;
    logsOpen = true;
    logsBusy = true;
    logsErr = '';
    logTails = [];
    const r = await api<{ jobs: JobLogTail[] }>('GET', `/api/apps/${item.app_id}/runs/${item.id}/logs`);
    logsBusy = false;
    if (!r.ok) {
      logsErr = r.error || 'Could not load job logs.';
      return;
    }
    logTails = r.data.jobs || [];
  }
</script>

<header class="page-head">
  <div>
    <h1>Failure Inbox</h1>
    <p class="desc">Failed runs and quick re-run recovery.</p>
  </div>
  <div class="page-actions">
    <button class="btn btn-small" type="button" onclick={() => loadInbox()}>
      <RefreshCw size={14} /> Refresh
    </button>
  </div>
</header>

<div class="toolbar toolbar-end">
  <label class="field">
    <span>Repository</span>
    <select class="input input-small" bind:value={appFilter}>
      <option value="">All repositories</option>
      {#each apps as a (a.id)}
        <option value={String(a.id)}>{a.name} ({a.owner}/{a.repo})</option>
      {/each}
    </select>
  </label>
  <button class="btn btn-small" type="button" onclick={selectAllRerunnable}>Select all recoverable</button>
  <button class="btn btn-small" type="button" onclick={clearSelection}>Clear</button>
  <button
    class="btn btn-primary btn-small"
    type="button"
    disabled={bulkBusy || selectedKeys.length === 0}
    onclick={bulkRerun}
  >
    <RotateCcw size={14} />
    {bulkBusy ? 'Re-running…' : `Bulk Re-run Failed (${selectedKeys.length})`}
  </button>
</div>

{#if errorMsg}
  <div class="notice">{errorMsg}</div>
{/if}
{#if actionNote}
  <div class="notice st-ok">{actionNote}</div>
{/if}
{#if groupedRepoErrors.length > 0}
  <div class="notice">
    <div>
      <strong><AlertTriangle size={14} /> Unable to read repositories:</strong>
      <ul class="notice-list">
        {#each groupedRepoErrors as ge}
          <li>{ge.message} ({ge.appNames.join(', ')})</li>
        {/each}
      </ul>
    </div>
  </div>
{/if}

{#if loading}
  <p class="sub">Loading failed runs across repositories…</p>
{:else if failures.length === 0 && allSelectedErrored}
  <div class="empty">Unable to inspect failed runs while GitHub connections have errors above.</div>
{:else if failures.length === 0}
  <div class="empty">No failed runs found across the selected repositories.</div>
{:else}
  <table>
    <thead>
      <tr>
        <th></th>
        <th>App</th>
        <th>Workflow / Error</th>
        <th>Branch</th>
        <th>Updated</th>
        <th class="col-act">Actions</th>
      </tr>
    </thead>
    <tbody>
      {#each failures as item (keyOf(item))}
        {@const href = safeGitHubUrl(item.html_url || item.url)}
        <tr>
          <td>
            <input
              type="checkbox"
              aria-label={`Select ${item.app_name} run ${item.id}`}
              disabled={!item.can_rerun}
              checked={selectedKeys.includes(keyOf(item))}
              onchange={() => toggleSelection(item)}
            />
          </td>
          <td>
            <div class="name">{item.app_name}</div>
            <div class="sub mono">{item.owner}/{item.repo}</div>
          </td>
          <td>
            <div>
              <span class="dot bad"></span>
              {#if href}
                <a href={href} target="_blank" rel="noopener noreferrer">{item.name || item.workflow} #{item.id}</a>
              {:else}
                <span>{item.name || item.workflow} #{item.id}</span>
              {/if}
              <span class="tag tag-danger">{item.conclusion}</span>
            </div>
            {#if item.failure?.failed_job}
              <div class="failure-note danger">
                <AlertTriangle size={12} /> {item.failure.failed_job}{item.failure.message ? `: ${item.failure.message}` : ''}
              </div>
            {:else if item.failure?.error}
              <div class="failure-note sub">{item.failure.error}</div>
            {/if}
          </td>
          <td class="mono">{item.head_branch || item.branch || '—'}</td>
          <td class="num sub">{formatIso(item.updated_at)}</td>
          <td class="col-act">
            <button class="btn btn-small" type="button" onclick={() => openLogs(item)}>
              <FileText size={13} /> Logs
            </button>
            <button
              class="btn btn-small"
              type="button"
              disabled={!item.can_rerun}
              onclick={() => rerunOne(item)}
            >
              <RotateCcw size={13} /> Re-run
            </button>
          </td>
        </tr>
      {/each}
    </tbody>
  </table>
{/if}

<Dialog open={logsOpen} title={logsTitle || 'Failed Step Logs'} wide={true} onclose={() => { logsOpen = false; }}>
  <p class="sub">Streamed directly from GitHub into memory (never persisted). Lines matching <code>##[error]</code> are highlighted.</p>
  {#if logsBusy}
    <p class="sub">Loading failed job logs…</p>
  {:else if logsErr}
    <div class="form-error">{logsErr}</div>
  {:else if logTails.length === 0}
    <p class="sub">No failed jobs had logs available.</p>
  {:else}
    {#each logTails as job (job.job_id)}
      <div class="gate-box">
        <div class="toolbar">
          <strong>{job.job_name}</strong>
          <span class="pill">{job.conclusion}</span>
          {#if job.truncated}
            <span class="tag tag-warn">Tail capped in memory</span>
          {/if}
        </div>
        <pre class="yaml-pre">{#each job.lines as ln}<span class={ln.error ? 'log-line is-error' : 'log-line'}>{ln.number}: {ln.text}</span>{/each}</pre>
      </div>
    {/each}
  {/if}
  <div class="dialog-actions">
    <button class="btn btn-primary" type="button" onclick={() => { logsOpen = false; }}>Close</button>
  </div>
</Dialog>
