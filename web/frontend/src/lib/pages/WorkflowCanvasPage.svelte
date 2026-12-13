<script lang="ts">
  import {
    Background,
    Controls,
    SvelteFlow,
    type Connection,
    type Edge,
    type NodeTypes,
  } from '@xyflow/svelte';
  import {
    AlertTriangle,
    ArrowLeft,
    CheckCircle2,
    GitPullRequest,
    LayoutGrid,
    Plus,
    Save,
    ShieldAlert,
  } from '@lucide/svelte';
  import { api, safeGitHubUrl } from '../api';
  import CanvasJobNode from '../components/CanvasJobNode.svelte';
  import {
    applyDagreLayout,
    DEFAULT_CHECKOUT_SHA,
    DEFAULT_SECURITY_SHA,
    irToFlow,
    starterWorkflowIR,
    type CanvasFlowNode,
  } from '../workflowLayout';
  import type {
    AppInfo,
    CompileResult,
    DesignerWorkflowView,
    DriftReport,
    LintFinding,
    RepoReadiness,
    WorkflowIR,
    WorkflowJobIR,
  } from '../types';

  interface Props {
    appId: number;
    knownApp?: AppInfo | null;
    isAdmin: boolean;
    userRole?: 'viewer' | 'operator' | 'admin';
    onback: () => void;
  }

  let { appId, knownApp = null, isAdmin, userRole = 'viewer', onback }: Props = $props();
  const canEdit = $derived(userRole !== 'viewer');

  function normalizeWorkflowFile(file: string): string {
    return String(file || '').replace(/^\.?\/?\.github\/workflows\//, '').trim();
  }

  const nodeTypes = {
    job: CanvasJobNode,
  } satisfies NodeTypes;

  let app = $state<AppInfo>({ id: 0, name: '', owner: '', repo: '', url: '' });
  let readiness = $state<RepoReadiness | null>(null);
  let workflows = $state<DesignerWorkflowView[]>([]);
  let selectedFile = $state('ci.yml');
  let newFileName = $state('');
  let loading = $state(true);
  let errorMsg = $state('');
  let statusMsg = $state('');

  let ir = $state<WorkflowIR>(starterWorkflowIR());
  let nodes = $state<CanvasFlowNode[]>([]);
  let edges = $state<Edge[]>([]);
  let selectedJobId = $state<string>('build');

  let compiledYAML = $state('');
  let compiledHash = $state('');
  let lintFindings = $state<LintFinding[]>([]);
  let drift = $state<DriftReport | null>(null);
  let confirmGuardrails = $state(false);
  let overwriteDrift = $state(false);
  let prUrl = $state('');
  let busy = $state(false);

  const selectedView = $derived(
    workflows.find((w) => normalizeWorkflowFile(w.file) === normalizeWorkflowFile(selectedFile)) ?? null,
  );
  const selectedJob = $derived(ir.jobs.find((j) => j.id === selectedJobId) ?? null);

  function syncFlowFromIR(nextIR: WorkflowIR) {
    const built = irToFlow(nextIR, patchJob);
    nodes = built.nodes;
    edges = built.edges;
  }

  function patchJob(jobId: string, patch: Partial<WorkflowJobIR>) {
    ir = {
      ...ir,
      jobs: ir.jobs.map((j) => (j.id === jobId ? { ...j, ...patch } : j)),
    };
    syncFlowFromIR(ir);
  }

  async function loadDesigner(keepSelection = false) {
    const r = await api<{
      app: AppInfo;
      default_branch: string;
      readiness: RepoReadiness | null;
      workflows: DesignerWorkflowView[];
    }>('GET', `/api/apps/${appId}/workflows/designer`);
    loading = false;
    if (!r.ok) {
      errorMsg = r.error || 'Could not load workflow designer.';
      return;
    }
    errorMsg = '';
    app = r.data.app;
    readiness = r.data.readiness;
    workflows = r.data.workflows || [];

    if (!keepSelection) {
      if (workflows.length > 0) {
        selectWorkflow(workflows[0].file);
      } else {
        const fresh = starterWorkflowIR(app.name || 'CI');
        ir = fresh;
        syncFlowFromIR(fresh);
      }
    }
  }

  function selectWorkflow(file: string) {
    const cleanFile = normalizeWorkflowFile(file);
    selectedFile = cleanFile;
    prUrl = '';
    statusMsg = '';
    errorMsg = '';
    confirmGuardrails = false;
    overwriteDrift = false;
    const item = workflows.find((w) => normalizeWorkflowFile(w.file) === cleanFile);
    if (item?.ir) {
      ir = structuredClone($state.snapshot(item.ir));
      compiledYAML = item.compiled?.yaml || '';
      compiledHash = item.compiled?.ir_hash || item.ir_hash || '';
      lintFindings = item.compiled?.findings || [];
      drift = item.drift || null;
      selectedJobId = ir.jobs[0]?.id || '';
      syncFlowFromIR(ir);
    } else if (item?.inspection?.imported_ir) {
      ir = structuredClone($state.snapshot(item.inspection.imported_ir));
      compiledYAML = item.github_yaml || '';
      compiledHash = '';
      lintFindings = item.inspection.findings || [];
      drift = null;
      selectedJobId = ir.jobs[0]?.id || '';
      syncFlowFromIR(ir);
    } else {
      const fresh = starterWorkflowIR(app.name || 'CI');
      ir = fresh;
      compiledYAML = '';
      compiledHash = '';
      lintFindings = [];
      drift = null;
      selectedJobId = fresh.jobs[0]?.id || '';
      syncFlowFromIR(fresh);
    }
  }

  function addNewWorkflow() {
    let fname = normalizeWorkflowFile(newFileName);
    if (!fname) return;
    if (!fname.endsWith('.yml') && !fname.endsWith('.yaml')) {
      fname += '.yml';
    }
    newFileName = '';
    const fresh = starterWorkflowIR(fname.replace(/\.ya?ml$/, ''));
    selectedFile = fname;
    ir = fresh;
    compiledYAML = '';
    compiledHash = '';
    lintFindings = [];
    drift = null;
    selectedJobId = fresh.jobs[0]?.id || '';
    syncFlowFromIR(fresh);
  }

  $effect(() => {
    void appId;
    app = knownApp ? { ...knownApp } : { id: appId, name: '', owner: '', repo: '', url: '' };
    loading = true;
    errorMsg = '';
    statusMsg = '';
    prUrl = '';
    compiledYAML = '';
    compiledHash = '';
    lintFindings = [];
    drift = null;
    void loadDesigner();
  });

  function handleConnect(conn: Connection) {
    if (!conn.source || !conn.target || conn.source === conn.target) return;
    const targetJob = ir.jobs.find((j) => j.id === conn.target);
    if (!targetJob) return;
    const needs = targetJob.needs || [];
    if (!needs.includes(conn.source)) {
      patchJob(conn.target, { needs: [...needs, conn.source] });
    }
  }

  function handleEdgeDelete(deleted: Edge[]) {
    for (const edge of deleted) {
      const targetJob = ir.jobs.find((j) => j.id === edge.target);
      if (!targetJob) continue;
      patchJob(edge.target, {
        needs: (targetJob.needs || []).filter((n) => n !== edge.source),
      });
    }
  }

  function handleNodeDragStop() {
    const nextLayout: Record<string, { x: number; y: number }> = {};
    for (const n of nodes) {
      nextLayout[n.id] = { x: Math.round(n.position.x), y: Math.round(n.position.y) };
    }
    ir = { ...ir, layout: nextLayout };
  }

  function autoLayout(dir: 'LR' | 'TB') {
    const next = applyDagreLayout(nodes, edges, dir);
    nodes = next;
    handleNodeDragStop();
  }

  function addJob(kind: 'steps' | 'reusable_caller') {
    let idx = ir.jobs.length + 1;
    let id = `${kind === 'reusable_caller' ? 'security' : 'job'}_${idx}`;
    while (ir.jobs.some((j) => j.id === id)) {
      idx += 1;
      id = `job_${idx}`;
    }
    const newJob: WorkflowJobIR =
      kind === 'reusable_caller'
        ? {
            id,
            name: 'Shared Security Scan',
            kind: 'reusable_caller',
            permissions: { contents: 'read', 'security-events': 'write' },
            uses: DEFAULT_SECURITY_SHA,
          }
        : {
            id,
            name: `Job ${idx}`,
            kind: 'steps',
            runs_on: 'ubuntu-latest',
            permissions: { contents: 'read' },
            steps: [
              { name: 'Checkout', uses: DEFAULT_CHECKOUT_SHA },
              { name: 'Run command', run: 'echo ok' },
            ],
          };
    ir = {
      ...ir,
      jobs: [...ir.jobs, newJob],
      layout: { ...(ir.layout || {}), [id]: { x: 80 + idx * 40, y: 80 + idx * 30 } },
    };
    selectedJobId = id;
    syncFlowFromIR(ir);
  }

  function removeSelectedJob() {
    if (!selectedJob || ir.jobs.length <= 1) return;
    const remId = selectedJob.id;
    const nextJobs = ir.jobs
      .filter((j) => j.id !== remId)
      .map((j) => ({ ...j, needs: (j.needs || []).filter((d) => d !== remId) }));
    ir = { ...ir, jobs: nextJobs };
    selectedJobId = nextJobs[0]?.id || '';
    syncFlowFromIR(ir);
  }

  async function compilePreview() {
    busy = true;
    errorMsg = '';
    statusMsg = '';
    const file = normalizeWorkflowFile(selectedFile);
    const r = await api<{ compiled?: CompileResult; drift?: DriftReport; findings?: LintFinding[]; error?: string }>(
      'POST',
      `/api/apps/${appId}/workflows/compile`,
      { file, ir },
    );
    busy = false;
    if (!r.ok) {
      errorMsg = r.error || 'Compilation failed.';
      lintFindings = r.data.findings || [];
      return;
    }
    compiledYAML = r.data.compiled?.yaml || '';
    compiledHash = r.data.compiled?.ir_hash || '';
    lintFindings = r.data.compiled?.findings || [];
    drift = r.data.drift || null;
    statusMsg = `Compiled valid YAML (${compiledHash}).`;
  }

  async function saveDraft() {
    busy = true;
    errorMsg = '';
    statusMsg = '';
    const file = normalizeWorkflowFile(selectedFile);
    const r = await api<{ compiled: CompileResult; findings?: LintFinding[] }>(
      'POST',
      `/api/apps/${appId}/workflows/save`,
      { file, ir },
    );
    busy = false;
    if (!r.ok) {
      errorMsg = r.error || 'Could not save IR draft.';
      lintFindings = r.data.findings || [];
      return;
    }
    compiledYAML = r.data.compiled.yaml;
    compiledHash = r.data.compiled.ir_hash;
    lintFindings = r.data.compiled.findings || [];
    statusMsg = `Saved ${file} IR draft.`;
    await loadDesigner(true);
  }

  async function openPR() {
    busy = true;
    errorMsg = '';
    statusMsg = '';
    prUrl = '';
    const file = normalizeWorkflowFile(selectedFile);
    const r = await api<{
      pull_request?: { number: number; url: string };
      drift?: DriftReport;
      readiness?: RepoReadiness;
      findings?: LintFinding[];
      error?: string;
    }>('POST', `/api/apps/${appId}/workflows/pr`, {
      file,
      ir,
      confirm_guardrails_override: confirmGuardrails,
      overwrite_drift: overwriteDrift,
    });
    busy = false;
    if (r.status === 409) {
      if (r.data.drift) drift = r.data.drift;
      if (r.data.readiness) readiness = r.data.readiness;
      errorMsg = r.data.error || 'Confirmation required before opening PR.';
      return;
    }
    if (!r.ok) {
      errorMsg = r.error || 'Could not open Pull Request.';
      lintFindings = r.data.findings || [];
      return;
    }
    prUrl = r.data.pull_request?.url || '';
    statusMsg = `Opened Pull Request #${r.data.pull_request?.number}.`;
    await loadDesigner(true);
  }

  async function bootstrapGuardrails() {
    busy = true;
    errorMsg = '';
    statusMsg = '';
    const r = await api<{ pull_request: { number: number; url: string } }>(
      'POST',
      `/api/apps/${appId}/workflows/bootstrap-guardrails`,
      {},
    );
    busy = false;
    if (!r.ok) {
      errorMsg = r.error || 'Could not open CODEOWNERS PR.';
      return;
    }
    prUrl = r.data.pull_request.url;
    statusMsg = `Opened Bootstrap Guardrails PR #${r.data.pull_request.number}.`;
  }
</script>

<header class="page-head">
  <div>
    <button class="link-button sub" type="button" onclick={onback}>
      <ArrowLeft size={14} /> Back to {app.name || `App #${appId}`}
    </button>
    <h1>Workflow Canvas</h1>
    <p class="desc">Visual IR graph compiled to PR-only workflow YAML.</p>
  </div>
  <div class="page-actions">
    {#if !canEdit}
      <span class="pill">Read-only</span>
    {/if}
    <button class="btn btn-small" type="button" disabled={!canEdit} onclick={() => autoLayout('LR')}>
      <LayoutGrid size={14} /> Auto-Layout
    </button>
    <button class="btn btn-small" type="button" disabled={busy} onclick={compilePreview}>
      Compile &amp; Diff
    </button>
    <button class="btn btn-small" type="button" disabled={busy || !canEdit} onclick={saveDraft}>
      <Save size={14} /> Save Draft
    </button>
    <button class="btn btn-small btn-primary" type="button" disabled={busy || !canEdit} onclick={openPR}>
      <GitPullRequest size={14} /> Open PR
    </button>
  </div>
</header>

{#if loading}
  <p class="sub">Loading workflow designer…</p>
{:else}
  {#if readiness}
    <div class={readiness.ready ? 'notice st-ok' : 'notice'}>
      <div>
        {#if readiness.ready}
          <CheckCircle2 size={14} /> Repo guardrails ready on <span class="mono">{readiness.default_branch}</span> (Branch Protection + CODEOWNERS).
        {:else}
          <div>
            <strong><ShieldAlert size={14} /> Repo Readiness Warnings ({readiness.default_branch}):</strong>
            {readiness.warnings.join(' · ')}
          </div>
          {#if isAdmin}
            <label class="check">
              <input type="checkbox" bind:checked={confirmGuardrails} />
              <span>Admin confirmation: proceed opening PR despite missing guardrails</span>
            </label>
          {/if}
        {/if}
      </div>
      {#if !readiness.codeowners_covers_workflows}
        <button class="btn btn-small" type="button" disabled={busy || !canEdit} onclick={bootstrapGuardrails}>
          Bootstrap Guardrails PR (.github/CODEOWNERS)
        </button>
      {/if}
    </div>
  {/if}

  <div class="toolbar toolbar-end">
    <label class="field">
      <span>Workflow file</span>
      <select class="input input-small" value={selectedFile} onchange={(e) => selectWorkflow(e.currentTarget.value)}>
        {#each workflows as wf}
          {@const cleanName = normalizeWorkflowFile(wf.file)}
          <option value={cleanName}>{cleanName} {wf.managed ? '(IR)' : '(legacy)'}</option>
        {/each}
        {#if !workflows.some((w) => normalizeWorkflowFile(w.file) === normalizeWorkflowFile(selectedFile))}
          <option value={normalizeWorkflowFile(selectedFile)}>{normalizeWorkflowFile(selectedFile)} (new draft)</option>
        {/if}
      </select>
    </label>
    <div class="inline-form">
      <input class="input input-small" type="text" placeholder="deploy-prod.yml" disabled={!canEdit} bind:value={newFileName} />
      <button class="btn btn-small" type="button" disabled={!canEdit} onclick={addNewWorkflow}><Plus size={14} /> New IR</button>
    </div>
    <button class="btn btn-small" type="button" disabled={!canEdit} onclick={() => addJob('steps')}>+ Steps Job</button>
    <button class="btn btn-small" type="button" disabled={!canEdit} onclick={() => addJob('reusable_caller')}>+ Reusable Caller</button>
  </div>

  {#if selectedView && !selectedView.managed && selectedView.inspection}
    <div class="notice">
      <div>
        <strong>Legacy unmanaged workflow</strong> ({selectedView.inspection.jobs_count} job(s)) — imported into editable IR draft.
        {#if selectedView.inspection.findings.length > 0}
          <div class="danger">
            {selectedView.inspection.findings.length} lint finding(s) must be resolved before opening a PR.
          </div>
        {/if}
      </div>
    </div>
  {/if}

  {#if drift && drift.drifted}
    <div class="freeze-banner">
      <div>
        <div class="freeze-banner-title">
          <AlertTriangle size={15} /> Manual Drift Detected on GitHub
        </div>
        <div class="sub">
          GitHub's copy differs from compiled IR ({drift.expected_hash}). Review the unified diff below before overwriting.
        </div>
        <label class="check">
          <input type="checkbox" bind:checked={overwriteDrift} />
          <span>Confirm overwriting manual edits on GitHub via PR</span>
        </label>
      </div>
    </div>
  {/if}

  {#if errorMsg}<div class="form-error" role="alert">{errorMsg}</div>{/if}
  {#if statusMsg}
    <div class="st-ok">
      {statusMsg}
      {#if prUrl && safeGitHubUrl(prUrl)}
        · <a href={safeGitHubUrl(prUrl)} target="_blank" rel="noopener noreferrer">Open Pull Request</a>
      {/if}
    </div>
  {/if}

  <div class="canvas-shell">
    <div class="canvas-board">
      <SvelteFlow
        bind:nodes
        bind:edges
        {nodeTypes}
        fitView
        onconnect={handleConnect}
        ondelete={({ edges: del }) => handleEdgeDelete(del)}
        onnodedragstop={handleNodeDragStop}
        onnodeclick={({ node }) => { selectedJobId = node.id; }}
      >
        <Background />
        <Controls />
      </SvelteFlow>
    </div>

    <section class="canvas-panel" aria-label="Workflow inspector">
      <h3>Workflow Settings</h3>
      <label class="field">
        <span>Workflow name</span>
        <input class="input" type="text" disabled={!canEdit} bind:value={ir.name} />
      </label>
      <label class="check">
        <input type="checkbox" disabled={!canEdit} bind:checked={ir.button_ready} />
        <span>Button-ready (workflow_dispatch + request_id + concurrency)</span>
      </label>

      {#if selectedJob}
        <div class="section-head">
          <h3>Job: <span class="mono">{selectedJob.id}</span></h3>
          {#if ir.jobs.length > 1}
            <button class="btn btn-small btn-danger-text" type="button" disabled={!canEdit} onclick={removeSelectedJob}>Remove</button>
          {/if}
        </div>
        <label class="field">
          <span>Display name</span>
          <input
            class="input"
            type="text"
            value={selectedJob.name || ''}
            oninput={(e) => patchJob(selectedJob.id, { name: e.currentTarget.value })}
          />
        </label>
        {#if selectedJob.kind === 'reusable_caller'}
          <label class="field">
            <span>Reusable workflow (40-char SHA pinned)</span>
            <input
              class="input mono"
              type="text"
              value={selectedJob.uses || ''}
              oninput={(e) => patchJob(selectedJob.id, { uses: e.currentTarget.value })}
            />
          </label>
        {:else if selectedJob.steps && selectedJob.steps.length > 0}
          {#each selectedJob.steps as st, idx}
            <div class="field">
              <span>Step #{idx + 1} ({st.name || (st.uses ? 'uses' : 'run')})</span>
              {#if st.uses !== undefined && st.uses !== ''}
                <input
                  class="input mono"
                  type="text"
                  value={st.uses}
                  oninput={(e) => {
                    const steps = (selectedJob.steps || []).map((s, i) =>
                      i === idx ? { ...s, uses: e.currentTarget.value } : s,
                    );
                    patchJob(selectedJob.id, { steps });
                  }}
                />
              {:else}
                <textarea
                  class="input"
                  rows={2}
                  value={st.run || ''}
                  oninput={(e) => {
                    const steps = (selectedJob.steps || []).map((s, i) =>
                      i === idx ? { ...s, run: e.currentTarget.value } : s,
                    );
                    patchJob(selectedJob.id, { steps });
                  }}
                ></textarea>
              {/if}
            </div>
          {/each}
        {/if}
      {/if}

      {#if lintFindings.length > 0}
        <h3>Lint &amp; Security Findings</h3>
        <ul class="gate-list">
          {#each lintFindings as f}
            <li>line {f.line}: [{f.rule}] {f.message}</li>
          {/each}
        </ul>
      {/if}

      {#if drift && drift.diff}
        <h3>Unified Diff</h3>
        <pre class="yaml-pre">{drift.diff}</pre>
      {/if}

      {#if compiledYAML}
        <h3>Compiled YAML {compiledHash ? `(${compiledHash.slice(0, 18)}…)` : ''}</h3>
        <pre class="yaml-pre">{compiledYAML}</pre>
      {/if}
    </section>
  </div>
{/if}
