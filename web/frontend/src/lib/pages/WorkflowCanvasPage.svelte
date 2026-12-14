<script lang="ts">
  import {
    Background,
    Controls,
    MiniMap,
    Panel,
    SvelteFlow,
    type Connection,
    type Edge,
    type NodeTypes,
  } from '@xyflow/svelte';
  import {
    AlertTriangle,
    ArrowLeft,
    Check,
    CheckCircle2,
    ChevronDown,
    ChevronRight,
    Code2,
    Copy,
    GitPullRequest,
    LayoutGrid,
    Menu,
    PanelRight,
    PanelRightClose,
    Plus,
    Save,
    ShieldAlert,
    SlidersHorizontal,
    Trash2,
    X,
  } from '@lucide/svelte';
  import { api, safeGitHubUrl } from '../api';
  import CanvasJobNode from '../components/CanvasJobNode.svelte';
  import {
    applyDagreLayout,
    DEFAULT_CHECKOUT_SHA,
    DEFAULT_SECURITY_SHA,
    irToFlow,
    nextParallelPosition,
    NODE_W,
    STAGE_GAP_X,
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
    ontogglesidebar?: () => void;
  }

  let { appId, knownApp = null, isAdmin, userRole = 'viewer', onback, ontogglesidebar }: Props = $props();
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

  // Studio UI state (right inspector starts collapsed for full-bleed canvas)
  let inspectorOpen = $state(false);
  let inspectorTab = $state<'edit' | 'code' | 'checks'>('edit');
  let editScope = $state<'job' | 'workflow'>('job');
  let codeView = $state<'yaml' | 'diff'>('yaml');
  let expandedStepIdx = $state<number | null>(0);
  let newModalOpen = $state(false);
  let newFileInput = $state<HTMLInputElement | null>(null);
  let copiedCode = $state(false);
  let flowKey = $state(0);

  const selectedView = $derived(
    workflows.find((w) => normalizeWorkflowFile(w.file) === normalizeWorkflowFile(selectedFile)) ?? null,
  );
  const selectedJob = $derived(ir.jobs.find((j) => j.id === selectedJobId) ?? null);
  const readinessWarningsCount = $derived(readiness && !readiness.ready ? readiness.warnings.length : 0);
  const lintCount = $derived(lintFindings.length);
  const isLegacy = $derived(Boolean(selectedView && !selectedView.managed && selectedView.inspection));
  const isDrifted = $derived(Boolean(drift && drift.drifted));
  const checksIssueCount = $derived(readinessWarningsCount + lintCount + (isDrifted ? 1 : 0));

  function syncFlowFromIR(nextIR: WorkflowIR) {
    const built = irToFlow(nextIR);
    nodes = built.nodes.map((n) => ({
      ...n,
      selected: n.id === selectedJobId,
    }));
    edges = built.edges;
  }

  function getLiveLayoutMap(): Record<string, { x: number; y: number }> {
    const map: Record<string, { x: number; y: number }> = { ...(ir.layout || {}) };
    for (const n of nodes) {
      map[n.id] = { x: Math.round(n.position.x), y: Math.round(n.position.y) };
    }
    return map;
  }

  function patchJob(jobId: string, patch: Partial<WorkflowJobIR>) {
    ir = {
      ...ir,
      jobs: ir.jobs.map((j) => (j.id === jobId ? { ...j, ...patch } : j)),
      layout: getLiveLayoutMap(),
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
        selectedJobId = fresh.jobs[0]?.id || '';
        editScope = 'job';
        inspectorOpen = false;
        syncFlowFromIR(fresh);
        flowKey += 1;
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
    expandedStepIdx = 0;
    editScope = 'job';
    inspectorOpen = false;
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
    flowKey += 1;
  }

  function addNewWorkflow(e?: Event) {
    e?.preventDefault();
    if (!canEdit) return;
    let fname = normalizeWorkflowFile(newFileName);
    if (!fname) return;
    if (!fname.endsWith('.yml') && !fname.endsWith('.yaml')) {
      fname += '.yml';
    }
    newFileName = '';
    newModalOpen = false;
    const fresh = starterWorkflowIR(fname.replace(/\.ya?ml$/, ''));
    selectedFile = fname;
    ir = fresh;
    compiledYAML = '';
    compiledHash = '';
    lintFindings = [];
    drift = null;
    prUrl = '';
    statusMsg = '';
    errorMsg = '';
    selectedJobId = fresh.jobs[0]?.id || '';
    editScope = 'job';
    expandedStepIdx = 0;
    inspectorOpen = false;
    syncFlowFromIR(fresh);
    flowKey += 1;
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
    inspectorOpen = false;
    inspectorTab = 'edit';
    editScope = 'job';
    codeView = 'yaml';
    expandedStepIdx = 0;
    newModalOpen = false;
    copiedCode = false;
    void loadDesigner();
  });

  $effect(() => {
    if (newModalOpen) {
      queueMicrotask(() => newFileInput?.focus());
    }
  });

  $effect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return;
      if (newModalOpen) {
        newModalOpen = false;
        return;
      }
      const tag = (document.activeElement?.tagName || '').toUpperCase();
      if (inspectorOpen && tag !== 'INPUT' && tag !== 'TEXTAREA' && tag !== 'SELECT') {
        inspectorOpen = false;
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  });

  function handleConnect(conn: Connection) {
    if (!canEdit || !conn.source || !conn.target || conn.source === conn.target) return;
    const targetJob = ir.jobs.find((j) => j.id === conn.target);
    if (!targetJob) return;
    const needs = targetJob.needs || [];
    if (needs.includes(conn.source)) return;

    const curLayout = getLiveLayoutMap();
    const sourcePos = curLayout[conn.source];
    const targetPos = curLayout[conn.target];
    let nextLayout = curLayout;

    // Place downstream jobs to the next column right and stack parallel siblings downward.
    if (sourcePos && (!targetPos || targetPos.x <= sourcePos.x + NODE_W)) {
      const targetColX = Math.round(sourcePos.x + NODE_W + STAGE_GAP_X);
      const otherJobs = ir.jobs.filter((j) => j.id !== conn.target);
      const nextPos = nextParallelPosition(otherJobs, curLayout, targetColX);
      nextLayout = { ...curLayout, [conn.target]: nextPos };
    }

    ir = {
      ...ir,
      jobs: ir.jobs.map((j) => (j.id === conn.target ? { ...j, needs: [...needs, conn.source!] } : j)),
      layout: nextLayout,
    };
    syncFlowFromIR(ir);
  }

  function handleDelete({ nodes: delNodes, edges: delEdges }: { nodes: CanvasFlowNode[]; edges: Edge[] }) {
    if (!canEdit) return;
    let nextJobs = ir.jobs;
    const nextLayout = getLiveLayoutMap();

    if (delNodes.length > 0 && ir.jobs.length - delNodes.length >= 1) {
      const remIds = new Set(delNodes.map((n) => n.id));
      nextJobs = nextJobs
        .filter((j) => !remIds.has(j.id))
        .map((j) => ({ ...j, needs: (j.needs || []).filter((n) => !remIds.has(n)) }));
      for (const remId of remIds) {
        delete nextLayout[remId];
      }
      if (remIds.has(selectedJobId)) {
        selectedJobId = nextJobs[0]?.id || '';
      }
    }

    for (const edge of delEdges) {
      nextJobs = nextJobs.map((j) =>
        j.id === edge.target ? { ...j, needs: (j.needs || []).filter((n) => n !== edge.source) } : j,
      );
    }

    ir = { ...ir, jobs: nextJobs, layout: nextLayout };
    syncFlowFromIR(ir);
  }

  function handleNodeDragStop() {
    const nextLayout: Record<string, { x: number; y: number }> = {};
    for (const n of nodes) {
      nextLayout[n.id] = { x: Math.round(n.position.x), y: Math.round(n.position.y) };
    }
    ir = { ...ir, layout: nextLayout };
  }

  function autoLayout() {
    const next = applyDagreLayout(nodes, edges, 'LR');
    nodes = next.map((n) => ({ ...n, selected: n.id === selectedJobId }));
    handleNodeDragStop();
    flowKey += 1;
  }

  function addJob(kind: 'steps' | 'reusable_caller') {
    if (!canEdit) return;
    let idx = ir.jobs.length + 1;
    let id = `${kind === 'reusable_caller' ? 'security' : 'job'}_${idx}`;
    while (ir.jobs.some((j) => j.id === id)) {
      idx += 1;
      id = `${kind === 'reusable_caller' ? 'security' : 'job'}_${idx}`;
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

    const curLayout = getLiveLayoutMap();
    const pos = nextParallelPosition(ir.jobs, curLayout);

    ir = {
      ...ir,
      jobs: [...ir.jobs, newJob],
      layout: { ...curLayout, [id]: pos },
    };
    selectedJobId = id;
    editScope = 'job';
    inspectorTab = 'edit';
    inspectorOpen = true;
    expandedStepIdx = 0;
    syncFlowFromIR(ir);
  }

  function removeSelectedJob() {
    if (!canEdit || !selectedJob || ir.jobs.length <= 1) return;
    const remId = selectedJob.id;
    const nextLayout = getLiveLayoutMap();
    delete nextLayout[remId];
    const nextJobs = ir.jobs
      .filter((j) => j.id !== remId)
      .map((j) => ({ ...j, needs: (j.needs || []).filter((d) => d !== remId) }));
    ir = { ...ir, jobs: nextJobs, layout: nextLayout };
    selectedJobId = nextJobs[0]?.id || '';
    expandedStepIdx = 0;
    syncFlowFromIR(ir);
  }

  function removeNeed(jobId: string, depId: string) {
    if (!canEdit) return;
    const job = ir.jobs.find((j) => j.id === jobId);
    if (!job) return;
    patchJob(jobId, { needs: (job.needs || []).filter((d) => d !== depId) });
  }

  function addStep(jobId: string) {
    if (!canEdit) return;
    const job = ir.jobs.find((j) => j.id === jobId);
    if (!job) return;
    const nextSteps = [...(job.steps || []), { name: 'Run command', run: 'echo ok' }];
    patchJob(jobId, { steps: nextSteps });
    expandedStepIdx = nextSteps.length - 1;
  }

  function removeStep(jobId: string, idx: number) {
    if (!canEdit) return;
    const job = ir.jobs.find((j) => j.id === jobId);
    if (!job || !job.steps || job.steps.length <= 1) return;
    const nextSteps = job.steps.filter((_, i) => i !== idx);
    patchJob(jobId, { steps: nextSteps });
    if (expandedStepIdx === idx) {
      expandedStepIdx = Math.max(0, idx - 1);
    } else if (expandedStepIdx !== null && expandedStepIdx > idx) {
      expandedStepIdx -= 1;
    }
  }

  function openChecks() {
    inspectorTab = 'checks';
    inspectorOpen = true;
  }

  async function copyActiveCode() {
    const text = codeView === 'diff' ? drift?.diff || '' : compiledYAML;
    if (!text || !navigator.clipboard?.writeText) return;
    try {
      await navigator.clipboard.writeText(text);
      copiedCode = true;
      setTimeout(() => {
        copiedCode = false;
      }, 1500);
    } catch {
      copiedCode = false;
    }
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
      if (lintFindings.length > 0) {
        inspectorTab = 'checks';
        inspectorOpen = true;
      }
      return;
    }
    compiledYAML = r.data.compiled?.yaml || '';
    compiledHash = r.data.compiled?.ir_hash || '';
    lintFindings = r.data.compiled?.findings || [];
    drift = r.data.drift || null;
    statusMsg = `Compiled valid YAML (${compiledHash.slice(0, 18)}).`;
    inspectorTab = 'code';
    codeView = r.data.drift?.drifted && r.data.drift?.diff ? 'diff' : 'yaml';
    inspectorOpen = true;
  }

  async function saveDraft() {
    if (!canEdit) return;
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
      if (lintFindings.length > 0) {
        inspectorTab = 'checks';
        inspectorOpen = true;
      }
      return;
    }
    compiledYAML = r.data.compiled.yaml;
    compiledHash = r.data.compiled.ir_hash;
    lintFindings = r.data.compiled.findings || [];
    statusMsg = `Saved ${file} IR draft.`;
    await loadDesigner(true);
  }

  async function openPR() {
    if (!canEdit) return;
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
      inspectorTab = 'checks';
      inspectorOpen = true;
      return;
    }
    if (!r.ok) {
      errorMsg = r.error || 'Could not open Pull Request.';
      lintFindings = r.data.findings || [];
      if (lintFindings.length > 0) {
        inspectorTab = 'checks';
        inspectorOpen = true;
      }
      return;
    }
    prUrl = r.data.pull_request?.url || '';
    statusMsg = `Opened Pull Request #${r.data.pull_request?.number}.`;
    await loadDesigner(true);
  }

  async function bootstrapGuardrails() {
    if (!canEdit) return;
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

<div class="canvas-studio">
  <header class="canvas-topbar">
    <div class="canvas-topbar-left">
      {#if ontogglesidebar}
        <button
          class="icon-button"
          type="button"
          aria-label="Toggle navigation"
          title="Navigation menu"
          onclick={ontogglesidebar}
        >
          <Menu size={16} />
        </button>
      {/if}
      <button class="btn btn-small canvas-back-btn" type="button" onclick={onback}>
        <ArrowLeft size={14} /> {app.name || `App #${appId}`}
      </button>
      <span class="canvas-sep" aria-hidden="true"></span>
      <select
        class="input input-small canvas-file-select"
        aria-label="Workflow file"
        value={selectedFile}
        onchange={(e) => selectWorkflow(e.currentTarget.value)}
      >
        {#each workflows as wf}
          {@const cleanName = normalizeWorkflowFile(wf.file)}
          <option value={cleanName}>{cleanName} {wf.managed ? '(IR)' : '(legacy)'}</option>
        {/each}
        {#if !workflows.some((w) => normalizeWorkflowFile(w.file) === normalizeWorkflowFile(selectedFile))}
          <option value={normalizeWorkflowFile(selectedFile)}>{normalizeWorkflowFile(selectedFile)} (new draft)</option>
        {/if}
      </select>
      <button
        class="btn btn-small"
        type="button"
        disabled={!canEdit}
        onclick={() => {
          newFileName = '';
          newModalOpen = true;
        }}
      >
        <Plus size={14} /> New
      </button>
    </div>

    <div class="canvas-topbar-status">
      {#if !canEdit}
        <span class="pill">Read-only</span>
      {/if}
      {#if readiness}
        <button
          class={readiness.ready ? 'pill-btn pill-btn-ok' : 'pill-btn pill-btn-warn'}
          type="button"
          onclick={openChecks}
          title="Inspect repo guardrails"
        >
          <span class={readiness.ready ? 'status-dot ok' : 'status-dot warn'}></span>
          {readiness.ready ? 'Guardrails OK' : `${readinessWarningsCount} Guardrail${readinessWarningsCount === 1 ? '' : 's'}`}
        </button>
      {/if}
      {#if isDrifted}
        <button class="pill-btn pill-btn-danger" type="button" onclick={openChecks} title="Inspect GitHub drift">
          <AlertTriangle size={12} /> Drift
        </button>
      {/if}
      {#if isLegacy}
        <button class="pill-btn pill-btn-warn" type="button" onclick={openChecks} title="Imported legacy workflow">
          Legacy
        </button>
      {/if}
      {#if lintCount > 0}
        <button class="pill-btn pill-btn-danger" type="button" onclick={openChecks} title="Inspect lint findings">
          <ShieldAlert size={12} /> {lintCount} Lint
        </button>
      {/if}
    </div>

    <div class="canvas-topbar-right">
      <button class="btn btn-small" type="button" disabled={busy} onclick={compilePreview}>
        <Code2 size={14} /> Compile
      </button>
      <button class="btn btn-small" type="button" disabled={busy || !canEdit} onclick={saveDraft}>
        <Save size={14} /> Save
      </button>
      <button class="btn btn-small btn-primary" type="button" disabled={busy || !canEdit} onclick={openPR}>
        <GitPullRequest size={14} /> Open PR
      </button>
      <span class="canvas-sep" aria-hidden="true"></span>
      <button
        class={inspectorOpen ? 'btn btn-small canvas-toggle-btn active' : 'btn btn-small canvas-toggle-btn'}
        type="button"
        aria-expanded={inspectorOpen}
        aria-label={inspectorOpen ? 'Close inspector drawer' : 'Open inspector drawer'}
        onclick={() => {
          inspectorOpen = !inspectorOpen;
        }}
      >
        {#if inspectorOpen}
          <PanelRightClose size={15} />
        {:else}
          <PanelRight size={15} />
        {/if}
        <span>Inspector</span>
        {#if !inspectorOpen && checksIssueCount > 0}
          <span class="tab-badge">{checksIssueCount}</span>
        {/if}
      </button>
    </div>
  </header>

  <div class="canvas-stage">
    {#if loading}
      <div class="canvas-loading sub">Loading workflow designer…</div>
    {:else}
      <div class="canvas-board">
        {#key flowKey}
          <SvelteFlow
            bind:nodes
            bind:edges
            {nodeTypes}
            fitView
            fitViewOptions={{ padding: 0.22, maxZoom: 1 }}
            nodesDraggable={canEdit}
            nodesConnectable={canEdit}
            deleteKey={canEdit ? 'Backspace' : null}
            onconnect={handleConnect}
            ondelete={handleDelete}
            onnodedragstop={handleNodeDragStop}
            onnodeclick={({ node }) => {
              selectedJobId = node.id;
              editScope = 'job';
              inspectorTab = 'edit';
              inspectorOpen = true;
              expandedStepIdx = 0;
            }}
          >
            <Background gap={20} size={1} />
            <Controls position="bottom-left" />
            <Panel position="top-left" class="canvas-dock">
              <button class="btn btn-small" type="button" disabled={!canEdit} onclick={() => addJob('steps')}>
                <Plus size={14} /> Steps Job
              </button>
              <button class="btn btn-small" type="button" disabled={!canEdit} onclick={() => addJob('reusable_caller')}>
                <Plus size={14} /> Reusable
              </button>
              <span class="canvas-dock-sep" aria-hidden="true"></span>
              <button
                class="btn btn-small"
                type="button"
                disabled={!canEdit}
                onclick={autoLayout}
                title="Arrange sequential stages left-to-right and stack parallel jobs vertically"
              >
                <LayoutGrid size={14} /> Auto-Layout
              </button>
              <button
                class="btn btn-small"
                type="button"
                onclick={() => {
                  editScope = 'workflow';
                  inspectorTab = 'edit';
                  inspectorOpen = true;
                }}
                title="Workflow settings"
              >
                <SlidersHorizontal size={14} /> Settings
              </button>
            </Panel>
            {#if !inspectorOpen && nodes.length > 2}
              <MiniMap position="bottom-right" pannable zoomable />
            {/if}
          </SvelteFlow>
        {/key}
      </div>

      {#if errorMsg || statusMsg}
        <div
          class={errorMsg ? 'canvas-toast is-error' : 'canvas-toast is-ok'}
          role={errorMsg ? 'alert' : 'status'}
        >
          <span class="canvas-toast-text">
            {errorMsg || statusMsg}
            {#if !errorMsg && prUrl && safeGitHubUrl(prUrl)}
              · <a href={safeGitHubUrl(prUrl)} target="_blank" rel="noopener noreferrer">Open Pull Request</a>
            {/if}
          </span>
          <button
            class="icon-button"
            type="button"
            aria-label="Dismiss message"
            onclick={() => {
              errorMsg = '';
              statusMsg = '';
            }}
          >
            <X size={14} />
          </button>
        </div>
      {/if}

      {#if inspectorOpen}
        <aside class="canvas-drawer" aria-label="Workflow inspector">
          <div class="canvas-drawer-head">
            <div class="canvas-drawer-tabs" role="tablist" aria-label="Inspector sections">
              <button
                class={inspectorTab === 'edit' ? 'canvas-drawer-tab active' : 'canvas-drawer-tab'}
                type="button"
                role="tab"
                aria-selected={inspectorTab === 'edit'}
                onclick={() => {
                  inspectorTab = 'edit';
                }}
              >
                Edit
              </button>
              <button
                class={inspectorTab === 'code' ? 'canvas-drawer-tab active' : 'canvas-drawer-tab'}
                type="button"
                role="tab"
                aria-selected={inspectorTab === 'code'}
                onclick={() => {
                  inspectorTab = 'code';
                }}
              >
                <Code2 size={13} /> Code
              </button>
              <button
                class={inspectorTab === 'checks' ? 'canvas-drawer-tab active' : 'canvas-drawer-tab'}
                type="button"
                role="tab"
                aria-selected={inspectorTab === 'checks'}
                onclick={() => {
                  inspectorTab = 'checks';
                }}
              >
                Checks
                {#if checksIssueCount > 0}
                  <span class="tab-badge">{checksIssueCount}</span>
                {/if}
              </button>
            </div>
            <button
              class="icon-button"
              type="button"
              aria-label="Close inspector"
              onclick={() => {
                inspectorOpen = false;
              }}
            >
              <X size={16} />
            </button>
          </div>

          <div class={inspectorTab === 'code' ? 'canvas-drawer-body code-body' : 'canvas-drawer-body'}>
            {#if inspectorTab === 'edit'}
              <div class="canvas-scope-switch">
                <button
                  class={editScope === 'job' ? 'btn btn-small active' : 'btn btn-small'}
                  type="button"
                  onclick={() => {
                    editScope = 'job';
                  }}
                >
                  Job {selectedJob ? `(${selectedJob.id})` : ''}
                </button>
                <button
                  class={editScope === 'workflow' ? 'btn btn-small active' : 'btn btn-small'}
                  type="button"
                  onclick={() => {
                    editScope = 'workflow';
                  }}
                >
                  Workflow
                </button>
              </div>

              {#if editScope === 'workflow'}
                <div class="drawer-section">
                  <label class="field">
                    <span>Workflow name</span>
                    <input class="input" type="text" disabled={!canEdit} bind:value={ir.name} />
                  </label>
                  <label class="check">
                    <input type="checkbox" disabled={!canEdit} bind:checked={ir.button_ready} />
                    <span>Button-ready (<span class="mono">workflow_dispatch</span> + <span class="mono">request_id</span> + concurrency)</span>
                  </label>
                </div>

                <div class="drawer-section">
                  <div class="drawer-section-head">
                    <h4>Jobs ({ir.jobs.length})</h4>
                  </div>
                  <div class="drawer-job-list">
                    {#each ir.jobs as job}
                      <button
                        class={job.id === selectedJobId ? 'drawer-job-item active' : 'drawer-job-item'}
                        type="button"
                        onclick={() => {
                          selectedJobId = job.id;
                          editScope = 'job';
                          expandedStepIdx = 0;
                        }}
                      >
                        <span class="mono">{job.id}</span>
                        <span class="sub">{job.name || job.id}</span>
                      </button>
                    {/each}
                  </div>
                </div>
              {:else if selectedJob}
                <div class="drawer-section-head">
                  <h3>Job <span class="mono">{selectedJob.id}</span></h3>
                  {#if ir.jobs.length > 1}
                    <button
                      class="btn btn-small btn-danger-text"
                      type="button"
                      disabled={!canEdit}
                      onclick={removeSelectedJob}
                    >
                      <Trash2 size={13} /> Remove
                    </button>
                  {/if}
                </div>

                <label class="field">
                  <span>Display name</span>
                  <input
                    class="input"
                    type="text"
                    disabled={!canEdit}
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
                      disabled={!canEdit}
                      value={selectedJob.uses || ''}
                      oninput={(e) => patchJob(selectedJob.id, { uses: e.currentTarget.value })}
                    />
                  </label>
                {:else}
                  <label class="field">
                    <span>Runner</span>
                    <select
                      class="input"
                      disabled={!canEdit}
                      value={selectedJob.runs_on || 'ubuntu-latest'}
                      onchange={(e) => patchJob(selectedJob.id, { runs_on: e.currentTarget.value })}
                    >
                      <option value="ubuntu-latest">ubuntu-latest</option>
                      <option value="ubuntu-24.04">ubuntu-24.04</option>
                      <option value="self-hosted">self-hosted</option>
                    </select>
                  </label>
                {/if}

                <div class="field">
                  <span>Depends on (<span class="mono">needs</span>)</span>
                  {#if selectedJob.needs && selectedJob.needs.length > 0}
                    <div class="needs-chips">
                      {#each selectedJob.needs as dep}
                        <span class="needs-chip mono">
                          {dep}
                          {#if canEdit}
                            <button
                              type="button"
                              aria-label={`Remove dependency ${dep}`}
                              onclick={() => removeNeed(selectedJob.id, dep)}
                            >
                              <X size={12} />
                            </button>
                          {/if}
                        </span>
                      {/each}
                    </div>
                  {:else}
                    <span class="hint">Parallel root job (stage 1). Drag from another job's right handle to connect.</span>
                  {/if}
                </div>

                {#if selectedJob.kind === 'steps'}
                  <div class="drawer-section-head">
                    <h4>Steps ({selectedJob.steps?.length || 0})</h4>
                    <button
                      class="btn btn-small"
                      type="button"
                      disabled={!canEdit}
                      onclick={() => addStep(selectedJob.id)}
                    >
                      <Plus size={13} /> Step
                    </button>
                  </div>

                  <div class="step-list">
                    {#each selectedJob.steps || [] as st, idx}
                      {@const expanded = expandedStepIdx === idx}
                      <div class="step-card">
                        <div class="step-card-head">
                          <button
                            class="step-card-toggle"
                            type="button"
                            aria-expanded={expanded}
                            onclick={() => {
                              expandedStepIdx = expanded ? null : idx;
                            }}
                          >
                            {#if expanded}
                              <ChevronDown size={14} />
                            {:else}
                              <ChevronRight size={14} />
                            {/if}
                            <span class="step-num">#{idx + 1}</span>
                            <span class="step-title">{st.name || (st.uses ? 'Action step' : 'Run command')}</span>
                            <span class="tag">{st.uses !== undefined && st.uses !== '' ? 'uses' : 'run'}</span>
                          </button>
                          {#if canEdit && (selectedJob.steps?.length || 0) > 1}
                            <button
                              class="icon-button"
                              type="button"
                              aria-label={`Remove step ${idx + 1}`}
                              onclick={() => removeStep(selectedJob.id, idx)}
                            >
                              <Trash2 size={13} />
                            </button>
                          {/if}
                        </div>
                        {#if expanded}
                          <div class="step-card-body">
                            <label class="field">
                              <span>Step name</span>
                              <input
                                class="input"
                                type="text"
                                disabled={!canEdit}
                                value={st.name || ''}
                                oninput={(e) => {
                                  const steps = (selectedJob.steps || []).map((s, i) =>
                                    i === idx ? { ...s, name: e.currentTarget.value } : s,
                                  );
                                  patchJob(selectedJob.id, { steps });
                                }}
                              />
                            </label>
                            {#if st.uses !== undefined && st.uses !== ''}
                              <label class="field">
                                <span>Uses (SHA pinned)</span>
                                <input
                                  class="input mono"
                                  type="text"
                                  disabled={!canEdit}
                                  value={st.uses}
                                  oninput={(e) => {
                                    const steps = (selectedJob.steps || []).map((s, i) =>
                                      i === idx ? { ...s, uses: e.currentTarget.value } : s,
                                    );
                                    patchJob(selectedJob.id, { steps });
                                  }}
                                />
                              </label>
                            {:else}
                              <label class="field">
                                <span>Run script</span>
                                <textarea
                                  class="input"
                                  rows={3}
                                  disabled={!canEdit}
                                  value={st.run || ''}
                                  oninput={(e) => {
                                    const steps = (selectedJob.steps || []).map((s, i) =>
                                      i === idx ? { ...s, run: e.currentTarget.value } : s,
                                    );
                                    patchJob(selectedJob.id, { steps });
                                  }}
                                ></textarea>
                              </label>
                            {/if}
                          </div>
                        {/if}
                      </div>
                    {/each}
                  </div>
                {/if}
              {:else}
                <p class="sub">Select a job node on the canvas to inspect or edit it.</p>
              {/if}
            {:else if inspectorTab === 'code'}
              <div class="code-toolbar">
                <div class="canvas-scope-switch">
                  <button
                    class={codeView === 'yaml' ? 'btn btn-small active' : 'btn btn-small'}
                    type="button"
                    onclick={() => {
                      codeView = 'yaml';
                    }}
                  >
                    Compiled YAML
                  </button>
                  <button
                    class={codeView === 'diff' ? 'btn btn-small active' : 'btn btn-small'}
                    type="button"
                    onclick={() => {
                      codeView = 'diff';
                    }}
                  >
                    Diff {#if drift?.diff}<span class="status-dot warn"></span>{/if}
                  </button>
                </div>
                <div class="code-toolbar-actions">
                  <button
                    class="btn btn-small"
                    type="button"
                    disabled={codeView === 'diff' ? !drift?.diff : !compiledYAML}
                    onclick={copyActiveCode}
                  >
                    {#if copiedCode}
                      <Check size={13} /> Copied
                    {:else}
                      <Copy size={13} /> Copy
                    {/if}
                  </button>
                  <button class="btn btn-small" type="button" disabled={busy} onclick={compilePreview}>
                    Refresh
                  </button>
                </div>
              </div>

              {#if codeView === 'diff'}
                {#if drift?.diff}
                  <pre class="canvas-code-pre">{drift.diff}</pre>
                {:else}
                  <div class="code-empty">
                    <p class="sub">No unified diff available. Click Compile to compare with GitHub.</p>
                    <button class="btn btn-small" type="button" disabled={busy} onclick={compilePreview}>
                      Compile &amp; Diff
                    </button>
                  </div>
                {/if}
              {:else if compiledYAML}
                {#if compiledHash}
                  <div class="code-meta sub mono">hash: {compiledHash.slice(0, 24)}…</div>
                {/if}
                <pre class="canvas-code-pre">{compiledYAML}</pre>
              {:else}
                <div class="code-empty">
                  <p class="sub">No compiled YAML preview yet.</p>
                  <button class="btn btn-small btn-primary" type="button" disabled={busy} onclick={compilePreview}>
                    Compile &amp; Preview YAML
                  </button>
                </div>
              {/if}
            {:else}
              {#if readiness}
                <div class={readiness.ready ? 'check-card check-ok' : 'check-card check-warn'}>
                  <div class="check-card-title">
                    {#if readiness.ready}
                      <CheckCircle2 size={15} /> Repo Guardrails Ready (<span class="mono">{readiness.default_branch}</span>)
                    {:else}
                      <ShieldAlert size={15} /> Repo Readiness Warnings (<span class="mono">{readiness.default_branch}</span>)
                    {/if}
                  </div>
                  {#if readiness.ready}
                    <p class="sub">Branch Protection and CODEOWNERS cover workflow paths.</p>
                  {:else}
                    <ul class="check-list">
                      {#each readiness.warnings as w}
                        <li>{w}</li>
                      {/each}
                    </ul>
                    {#if !readiness.codeowners_covers_workflows}
                      <button
                        class="btn btn-small"
                        type="button"
                        disabled={busy || !canEdit}
                        onclick={bootstrapGuardrails}
                      >
                        Bootstrap Guardrails PR (.github/CODEOWNERS)
                      </button>
                    {/if}
                    {#if isAdmin}
                      <label class="check">
                        <input type="checkbox" bind:checked={confirmGuardrails} />
                        <span>Admin override: open PR despite missing guardrails</span>
                      </label>
                    {/if}
                  {/if}
                </div>
              {/if}

              {#if isDrifted && drift}
                <div class="check-card check-danger">
                  <div class="check-card-title">
                    <AlertTriangle size={15} /> Manual Drift Detected on GitHub
                  </div>
                  <p class="sub">
                    GitHub's file differs from compiled IR (<span class="mono">{drift.expected_hash.slice(0, 18)}</span>).
                  </p>
                  {#if drift.diff}
                    <button
                      class="btn btn-small"
                      type="button"
                      onclick={() => {
                        inspectorTab = 'code';
                        codeView = 'diff';
                      }}
                    >
                      View Unified Diff
                    </button>
                  {/if}
                  <label class="check">
                    <input type="checkbox" disabled={!canEdit} bind:checked={overwriteDrift} />
                    <span>Confirm overwriting manual edits on GitHub via PR</span>
                  </label>
                </div>
              {/if}

              {#if isLegacy && selectedView?.inspection}
                <div class="check-card check-warn">
                  <div class="check-card-title">Legacy Unmanaged Workflow</div>
                  <p class="sub">
                    Imported {selectedView.inspection.jobs_count} job(s) into an editable IR draft. Save or open PR to bring it under IR management.
                  </p>
                </div>
              {/if}

              <div class="check-card">
                <div class="check-card-title">
                  Lint &amp; Security Findings ({lintFindings.length})
                </div>
                {#if lintFindings.length > 0}
                  <ul class="gate-list">
                    {#each lintFindings as f}
                      <li>line {f.line}: [{f.rule}] {f.message}</li>
                    {/each}
                  </ul>
                {:else}
                  <p class="sub check-ok-inline">
                    <CheckCircle2 size={14} /> No lint or security findings.
                  </p>
                {/if}
              </div>
            {/if}
          </div>
        </aside>
      {/if}
    {/if}
  </div>
</div>

{#if newModalOpen}
  <div
    class="canvas-modal-backdrop"
    role="presentation"
    onclick={() => {
      newModalOpen = false;
    }}
  ></div>
  <div class="canvas-modal" role="dialog" aria-modal="true" aria-labelledby="new-wf-title">
    <div class="canvas-modal-head">
      <h2 id="new-wf-title">New Workflow IR</h2>
      <button
        class="icon-button"
        type="button"
        aria-label="Close modal"
        onclick={() => {
          newModalOpen = false;
        }}
      >
        <X size={16} />
      </button>
    </div>
    <form onsubmit={addNewWorkflow}>
      <label class="field">
        <span>Workflow file name</span>
        <input
          bind:this={newFileInput}
          class="input"
          type="text"
          placeholder="deploy-prod.yml"
          required
          bind:value={newFileName}
        />
        <span class="hint">Saved under <span class="mono">.github/workflows/</span> when opening a PR.</span>
      </label>
      <div class="dialog-actions">
        <button
          class="btn"
          type="button"
          onclick={() => {
            newModalOpen = false;
          }}
        >
          Cancel
        </button>
        <button class="btn btn-primary" type="submit" disabled={!newFileName.trim()}>Create IR</button>
      </div>
    </form>
  </div>
{/if}
