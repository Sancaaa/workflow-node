<script lang="ts">
  import { ArrowLeft, Download, FileText, Pencil, Play, Plus, RefreshCw, RotateCcw, Trash2, XCircle } from '@lucide/svelte';
  import { api, formatIso, runDotClass, safeGitHubUrl } from '../api';
  import { sseStore } from '../sse.svelte';
  import Dialog from '../components/Dialog.svelte';
  import PressButtonModal from '../components/PressButtonModal.svelte';
  import type {
    AppInfo,
    AppRunsResponse,
    AppVersionsResponse,
    Button,
    ButtonInput,
    ButtonView,
    EnvironmentView,
    JobLogTail,
    Release,
    RunView,
    WorkflowItem,
  } from '../types';

  interface Props {
    appId: number;
    knownApp?: AppInfo | null;
    isAdmin: boolean;
    onback: () => void;
    onopencanvas: () => void;
  }

  let { appId, knownApp = null, isAdmin, onback, onopencanvas }: Props = $props();

  let app = $state<AppInfo>({ id: 0, name: '', owner: '', repo: '', url: '' });
  let workflows = $state<WorkflowItem[]>([]);
  let runs = $state<RunView[]>([]);
  let buttons = $state<ButtonView[]>([]);
  let releases = $state<Release[]>([]);
  let environments = $state<EnvironmentView[]>([]);
  let latestRelease = $state('');
  let releasesError = $state('');
  let refreshSeconds = $state(10);
  let loading = $state(true);
  let errorMsg = $state('');
  let forbidden = $state(false);

  let workflowFilter = $state('');
  let branchFilter = $state('');
  let pressBtn = $state<ButtonView | null>(null);
  let canControlRuns = $state(false);
  let logsOpen = $state(false);
  let logsTitle = $state('');
  let logsBusy = $state(false);
  let logsErr = $state('');
  let logTails = $state<JobLogTail[]>([]);

  // Button editor modal state
  let editorOpen = $state(false);
  let editId = $state<number | null>(null);
  let label = $state('');
  let workflow = $state('deploy.yml');
  let ref = $state('main');
  let envScope = $state<'' | 'staging' | 'production'>('');
  let role = $state<'operator' | 'admin'>('operator');
  let strongConfirm = $state(false);
  let gated = $state(false);
  let inputs = $state<ButtonInput[]>([]);
  let editorError = $state('');
  let warnings = $state<string[]>([]);
  let savingBtn = $state(false);

  async function loadData() {
    const params = new URLSearchParams();
    if (workflowFilter) params.set('workflow', workflowFilter);
    if (branchFilter.trim()) params.set('branch', branchFilter.trim());
    const qs = params.toString() ? `?${params.toString()}` : '';

    const [runsRes, verRes] = await Promise.all([
      api<AppRunsResponse>('GET', `/api/apps/${appId}/runs${qs}`),
      api<AppVersionsResponse>('GET', `/api/apps/${appId}/versions`),
    ]);

    loading = false;
    if (!runsRes.ok) {
      forbidden = runsRes.status === 403;
      errorMsg = runsRes.error || 'Could not load app.';
      if (runsRes.data && (runsRes.data as { app?: AppInfo }).app?.name) {
        app = (runsRes.data as { app: AppInfo }).app;
      } else if (knownApp && !app.name) {
        app = { ...knownApp };
      }
      return;
    }
    forbidden = false;
    errorMsg = '';
    app = runsRes.data.app;
    workflows = runsRes.data.workflows || [];
    runs = runsRes.data.runs || [];
    buttons = runsRes.data.buttons || [];
    canControlRuns = Boolean(runsRes.data.can_control);
    releases = runsRes.data.releases || [];
    releasesError = runsRes.data.releases_error || '';
    refreshSeconds = runsRes.data.refresh_seconds || 10;

    if (verRes.ok) {
      environments = verRes.data.environments || [];
      latestRelease = verRes.data.latest_release || '';
    }
  }

  $effect(() => {
    void appId;
    app = knownApp ? { ...knownApp } : { id: appId, name: '', owner: '', repo: '', url: '' };
    loading = true;
    errorMsg = '';
    forbidden = false;
    workflows = [];
    runs = [];
    buttons = [];
    releases = [];
    environments = [];
    void loadData();
  });

  $effect(() => {
    void workflowFilter;
    void sseStore.updateVersion;
    void loadData();
  });

  $effect(() => {
    const waitSec = sseStore.connected ? Math.max(refreshSeconds, 60) : refreshSeconds;
    const handle = setInterval(() => {
      if (document.visibilityState === 'visible') {
        void loadData();
      }
    }, waitSec * 1000);
    return () => clearInterval(handle);
  });

  function openNewButton() {
    editId = null;
    label = '';
    workflow = 'deploy.yml';
    ref = 'main';
    envScope = '';
    role = 'operator';
    strongConfirm = false;
    gated = false;
    inputs = [];
    editorError = '';
    editorOpen = true;
  }

  function openEditButton(b: Button) {
    editId = b.id;
    label = b.label;
    workflow = b.workflow;
    ref = b.ref;
    envScope = b.env_scope || '';
    role = b.role;
    strongConfirm = b.strong_confirm;
    gated = b.gated;
    inputs = b.inputs.map((x) => ({ ...x }));
    editorError = '';
    editorOpen = true;
  }

  function addInputRow() {
    inputs = [...inputs, { name: '', value: '', ask: false, label: '', pattern: '' }];
  }

  function removeInputRow(idx: number) {
    inputs = inputs.filter((_, i) => i !== idx);
  }

  async function saveButton(e: SubmitEvent) {
    e.preventDefault();
    savingBtn = true;
    editorError = '';
    const path = editId ? `/api/buttons/${editId}` : `/api/apps/${appId}/buttons`;
    const r = await api<{ button: Button; warnings?: string[] }>('POST', path, {
      label,
      workflow,
      ref,
      env_scope: envScope,
      role,
      strong_confirm: strongConfirm,
      gated,
      inputs,
    });
    savingBtn = false;
    if (!r.ok) {
      editorError = r.error || 'Could not save button.';
      return;
    }
    warnings = r.data.warnings || [];
    editorOpen = false;
    await loadData();
  }

  async function deleteBtn(id: number) {
    const r = await api('POST', `/api/buttons/${id}/delete`, {});
    if (!r.ok) {
      errorMsg = r.error || 'Could not remove button.';
      return;
    }
    await loadData();
  }

  async function cancelRun(runId: number) {
    const r = await api('POST', `/api/apps/${appId}/runs/${runId}/cancel`, {});
    if (!r.ok) {
      errorMsg = r.error || 'Could not cancel run.';
      return;
    }
    await loadData();
  }

  async function rerunFailed(runId: number) {
    const r = await api('POST', `/api/apps/${appId}/runs/${runId}/rerun-failed`, {});
    if (!r.ok) {
      errorMsg = r.error || 'Could not re-run failed jobs.';
      return;
    }
    await loadData();
  }

  async function viewRunLogs(run: RunView) {
    logsTitle = `Failed logs · ${run.name || run.workflow} (#${run.id})`;
    logsOpen = true;
    logsBusy = true;
    logsErr = '';
    logTails = [];
    const r = await api<{ jobs: JobLogTail[] }>('GET', `/api/apps/${appId}/runs/${run.id}/logs`);
    logsBusy = false;
    if (!r.ok) {
      logsErr = r.error || 'Could not fetch job logs.';
      return;
    }
    logTails = r.data.jobs || [];
  }
</script>

<header class="page-head">
  <div>
    <button class="link-button sub" type="button" onclick={onback}>
      <ArrowLeft size={14} /> Back to Apps
    </button>
    <h1>{app.name || `App #${appId}`}</h1>
    {#if app.owner}
      <p class="desc">{app.owner}/{app.repo}</p>
    {/if}
  </div>
  <div class="page-actions">
    {#if !forbidden}
      <button class="btn btn-small btn-primary" type="button" onclick={onopencanvas}>
        Workflow Canvas
      </button>
    {/if}
    <button class="btn btn-small" type="button" onclick={() => loadData()}>
      <RefreshCw size={14} /> Refresh
    </button>
  </div>
</header>

{#if loading}
  <p class="sub">Loading app…</p>
{:else if errorMsg}
  <div class="notice">{errorMsg}</div>
{:else}
  {#if warnings.length > 0}
    <div class="notice">
      <div>
        <strong>Workflow checks:</strong>
        <ul>
          {#each warnings as w}
            <li>{w}</li>
          {/each}
        </ul>
      </div>
    </div>
  {/if}

  <section>
    <div class="section-head">
      <div>
        <h2>Where it runs</h2>
        <div class="sub">
          {#if latestRelease}Latest release: <span class="mono">{latestRelease}</span>{:else}Last 100 runs{/if}
        </div>
      </div>
    </div>
    {#if environments.length === 0}
      <p class="sub">No recognized deploy runs yet (see docs/conventions.md).</p>
    {:else}
      <table>
        <thead>
          <tr><th>Environment</th><th>Version</th><th>Status</th><th>When</th></tr>
        </thead>
        <tbody>
          {#each environments as env}
            <tr>
              <td class="name">{env.name}</td>
              <td class="mono">
                {#if safeGitHubUrl(env.run_url)}
                  <a href={safeGitHubUrl(env.run_url)} target="_blank" rel="noopener noreferrer">{env.version}</a>
                {:else}
                  {env.version}
                {/if}
              </td>
              <td>{(env.behind ?? 0) > 0 ? `${env.behind} releases behind` : 'Up to date'}</td>
              <td class="num sub">{formatIso(env.ran_at || env.at)}</td>
            </tr>
          {/each}
        </tbody>
      </table>
    {/if}
  </section>

  <section>
    <div class="section-head">
      <div>
        <h2>Buttons</h2>
        <div class="sub">Manual workflow dispatches with scope & safety checks.</div>
      </div>
      {#if isAdmin}
        <button class="btn btn-small btn-primary" type="button" onclick={openNewButton}>
          <Plus size={14} /> Add button
        </button>
      {/if}
    </div>
    {#if buttons.length === 0}
      <p class="sub">No buttons configured.</p>
    {:else}
      <table>
        <thead>
          <tr><th>Label</th><th>Workflow</th><th>Scope / Guard</th><th>Role</th><th class="col-act"></th></tr>
        </thead>
        <tbody>
          {#each buttons as b (b.id)}
            <tr>
              <td class="name">{b.label}</td>
              <td class="mono">{b.workflow} @ {b.ref}</td>
              <td>
                {#if b.env_scope}<span class="tag">{b.env_scope}</span>{/if}
                {#if b.strong_confirm}<span class="tag">confirm name</span>{/if}
                {#if b.gated}<span class="tag tag-warn">gated</span>{/if}
              </td>
              <td>{b.role}</td>
              <td class="col-act">
                <button
                  class="btn btn-small"
                  type="button"
                  disabled={!b.can_press}
                  onclick={() => { pressBtn = b; }}
                >
                  <Play size={12} /> Run
                </button>
                {#if isAdmin}
                  <button class="btn btn-small" type="button" onclick={() => openEditButton(b)}>
                    <Pencil size={12} />
                  </button>
                  <button class="btn btn-small btn-danger-text" type="button" onclick={() => deleteBtn(b.id)}>
                    <Trash2 size={12} />
                  </button>
                {/if}
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    {/if}
  </section>

  <section>
    <div class="section-head">
      <div>
        <h2>Recent runs</h2>
      </div>
    </div>
    <div class="filters">
      <label class="field">
        <span>Workflow</span>
        <select class="input input-small" bind:value={workflowFilter}>
          <option value="">All workflows</option>
          {#each workflows as wf}
            <option value={String(wf.id)}>{wf.name}</option>
          {/each}
        </select>
      </label>
      <label class="field">
        <span>Branch</span>
        <input class="input input-small" type="text" placeholder="Any branch" bind:value={branchFilter} />
      </label>
      <button class="btn btn-small" type="button" onclick={() => loadData()}>Apply</button>
    </div>

    <table>
      <thead>
        <tr><th>Run</th><th>Branch</th><th>Event</th><th>Status</th><th>Updated</th><th class="col-act">Controls</th></tr>
      </thead>
      <tbody>
        {#each runs as run (run.id)}
          {@const href = safeGitHubUrl(run.html_url || run.url)}
          {@const isFailed = run.status === 'completed' && (run.conclusion === 'failure' || run.conclusion === 'timed_out' || run.conclusion === 'startup_failure')}
          <tr>
            <td>
              <span class={`dot ${runDotClass(run.status, run.conclusion)}`}></span>
              {#if href}
                <a href={href} target="_blank" rel="noopener noreferrer">{run.name || run.workflow}</a>
              {:else}
                {run.name || run.workflow}
              {/if}
              {#if run.failure?.failed_job}
                <div class="failure-note danger">{run.failure.failed_job}{run.failure.message ? `: ${run.failure.message}` : ''}</div>
              {:else if run.failure?.note}
                <div class="failure-note danger">{run.failure.note}</div>
              {/if}
            </td>
            <td class="mono">{run.head_branch || run.branch}</td>
            <td>{run.event}</td>
            <td>{run.status === 'completed' ? run.conclusion : run.status}</td>
            <td class="num sub">{formatIso(run.updated_at)}</td>
            <td class="col-act">
              {#if canControlRuns && run.status !== 'completed'}
                <button class="btn btn-small btn-danger-text" type="button" onclick={() => cancelRun(run.id)}>
                  <XCircle size={12} /> Cancel
                </button>
              {/if}
              {#if isFailed}
                <button class="btn btn-small" type="button" onclick={() => viewRunLogs(run)}>
                  <FileText size={12} /> Logs
                </button>
                {#if canControlRuns}
                  <button class="btn btn-small" type="button" onclick={() => rerunFailed(run.id)}>
                    <RotateCcw size={12} /> Re-run failed
                  </button>
                {/if}
              {/if}
            </td>
          </tr>
        {/each}
      </tbody>
    </table>
  </section>

  <section>
    <div class="section-head">
      <div><h2>Releases</h2></div>
    </div>
    {#if releasesError}
      <div class="notice">{releasesError}</div>
    {:else if releases.length === 0}
      <p class="sub">No releases found.</p>
    {:else}
      {#each releases as rel (rel.tag)}
        <div class="release">
          <strong>{rel.tag}</strong> {rel.name}
          <span class="sub">· {formatIso(rel.published_at)}</span>
          {#if rel.notes}
            <pre class="release-notes">{rel.notes}</pre>
          {/if}
          {#each rel.assets as asset (asset.id)}
            <div class="run-meta">
              <a href={`/api/apps/${app.id}/assets/${asset.id}/download`}>
                <Download size={12} /> {asset.name}
              </a>
              {#if asset.sha256}
                <span class="digest"> · sha256:{asset.sha256}</span>
              {/if}
            </div>
          {/each}
        </div>
      {/each}
    {/if}
  </section>
{/if}

<PressButtonModal
  {app}
  button={pressBtn}
  onclose={() => { pressBtn = null; }}
  onstarted={() => loadData()}
/>

<Dialog
  open={editorOpen}
  title={editId ? 'Edit button' : 'Add button'}
  wide={true}
  onclose={() => { editorOpen = false; }}
>
  <form onsubmit={saveButton}>
    <div class="row">
      <label class="field">
        <span>Label</span>
        <input class="input" type="text" required maxlength={40} bind:value={label} />
      </label>
      <label class="field">
        <span>Workflow file</span>
        <input class="input" type="text" required bind:value={workflow} placeholder="deploy.yml" />
      </label>
    </div>
    <div class="row three">
      <label class="field">
        <span>Ref</span>
        <input class="input" type="text" required bind:value={ref} />
      </label>
      <label class="field">
        <span>Environment scope</span>
        <select class="input" bind:value={envScope}>
          <option value="">Unscoped</option>
          <option value="staging">staging</option>
          <option value="production">production</option>
        </select>
      </label>
      <label class="field">
        <span>Required role</span>
        <select class="input" bind:value={role}>
          <option value="operator">operator</option>
          <option value="admin">admin</option>
        </select>
      </label>
    </div>

    <label class="check">
      <input type="checkbox" bind:checked={strongConfirm} />
      <span>Require typing app name to confirm (Strong Confirm)</span>
    </label>
    <label class="check">
      <input type="checkbox" bind:checked={gated} />
      <span>Require clean security summaries (Security Gate)</span>
    </label>

    <div class="section-head">
      <h3>Inputs</h3>
      <button class="btn btn-small" type="button" onclick={addInputRow}>Add input</button>
    </div>
    {#each inputs as inp, idx}
      <div class="input-row">
        <input class="input" type="text" placeholder="name" required bind:value={inp.name} />
        <label class="check">
          <input type="checkbox" bind:checked={inp.ask} />
          <span>Ask user on press</span>
        </label>
        {#if inp.ask}
          <input class="input" type="text" placeholder="Prompt label" bind:value={inp.label} />
          <input class="input" type="text" placeholder="Regex pattern" bind:value={inp.pattern} />
        {:else}
          <input class="input" type="text" placeholder="Fixed value" bind:value={inp.value} />
          <button class="btn btn-small btn-danger-text" type="button" onclick={() => removeInputRow(idx)}>Remove</button>
        {/if}
      </div>
    {/each}

    {#if editorError}
      <div class="form-error">{editorError}</div>
    {/if}

    <div class="dialog-actions">
      <button class="btn" type="button" onclick={() => { editorOpen = false; }}>Cancel</button>
      <button class="btn btn-primary" type="submit" disabled={savingBtn}>
        {savingBtn ? 'Saving…' : 'Save button'}
      </button>
    </div>
  </form>
</Dialog>

<Dialog open={logsOpen} title={logsTitle || 'Failed Job Logs'} wide={true} onclose={() => { logsOpen = false; }}>
  <p class="sub">Memory-only bounded log tail from GitHub (never persisted).</p>
  {#if logsBusy}
    <p class="sub">Loading failed job logs…</p>
  {:else if logsErr}
    <div class="form-error">{logsErr}</div>
  {:else if logTails.length === 0}
    <p class="sub">No failed job logs available.</p>
  {:else}
    {#each logTails as job (job.job_id)}
      <div class="gate-box">
        <div class="toolbar">
          <strong>{job.job_name}</strong>
          <span class="pill">{job.conclusion}</span>
        </div>
        <pre class="yaml-pre">{#each job.lines as ln}<span class={ln.error ? 'log-line is-error' : 'log-line'}>{ln.number}: {ln.text}</span>{/each}</pre>
      </div>
    {/each}
  {/if}
  <div class="dialog-actions">
    <button class="btn btn-primary" type="button" onclick={() => { logsOpen = false; }}>Close</button>
  </div>
</Dialog>
