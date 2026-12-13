<script lang="ts">
  import {
    AlertTriangle,
    CheckCircle2,
    FileCode2,
    GitPullRequest,
    Layers,
    Plus,
    RefreshCw,
    Trash2,
  } from '@lucide/svelte';
  import { api, safeGitHubUrl } from '../api';
  import Dialog from '../components/Dialog.svelte';
  import type {
    AppInfo,
    BulkApplyResult,
    BulkPreviewItem,
    TemplateSpec,
    TemplatesListResponse,
  } from '../types';

  let templates = $state<TemplateSpec[]>([]);
  let apps = $state<AppInfo[]>([]);
  let pipelinesTag = $state('');
  let pipelinesSha = $state('');
  let loading = $state(true);
  let errorMsg = $state('');

  let mode = $state<'template' | 'bump_pin'>('template');
  let selectedSlug = $state('');
  let targetFile = $state('');
  let paramValues = $state<Record<string, string>>({});

  let matchPrefix = $state('Sancaaa/pipelines/.github/workflows/security.yml@');
  let newUses = $state('');

  let selectedAppIds = $state<number[]>([]);
  let overwriteDrift = $state(false);
  let confirmWarnings = $state(false);

  let previews = $state<BulkPreviewItem[]>([]);
  let previewBusy = $state(false);
  let previewErr = $state('');
  let applyBusy = $state(false);
  let applyResults = $state<BulkApplyResult[]>([]);

  // Custom template modal
  let createOpen = $state(false);
  let newSlug = $state('');
  let newName = $state('');
  let newDesc = $state('');
  let newDefaultFile = $state('ci.yml');
  let newIRJSON = $state('');
  let createBusy = $state(false);
  let createErr = $state('');

  const selectedTemplate = $derived(
    templates.find((t) => t.slug === selectedSlug) ?? templates[0] ?? null,
  );

  function stripWorkflowsPrefix(file: string): string {
    return String(file || '').replace(/^\.?\/?\.github\/workflows\//, '').trim();
  }

  function selectTemplate(tpl: TemplateSpec) {
    selectedSlug = tpl.slug;
    targetFile = stripWorkflowsPrefix(tpl.default_file);
    const nextParams: Record<string, string> = {};
    for (const p of tpl.params || []) {
      nextParams[p.name] = p.default || '';
    }
    paramValues = nextParams;
    previews = [];
    applyResults = [];
    previewErr = '';
  }

  async function load() {
    const [tplRes, appsRes] = await Promise.all([
      api<TemplatesListResponse>('GET', '/api/templates'),
      api<{ apps: AppInfo[] }>('GET', '/api/apps'),
    ]);
    loading = false;
    if (!tplRes.ok) {
      errorMsg = tplRes.error || 'Could not load workflow templates.';
      return;
    }
    templates = tplRes.data.templates || [];
    pipelinesTag = tplRes.data.pipelines_tag || '';
    pipelinesSha = tplRes.data.pipelines_sha || '';
    if (templates.length > 0 && !templates.some((t) => t.slug === selectedSlug)) {
      selectTemplate(templates[0]);
    }
    if (appsRes.ok) {
      apps = appsRes.data.apps || [];
    }
  }

  $effect(() => {
    void load();
  });

  function toggleApp(id: number) {
    if (selectedAppIds.includes(id)) {
      selectedAppIds = selectedAppIds.filter((x) => x !== id);
    } else {
      selectedAppIds = [...selectedAppIds, id];
    }
  }

  function selectAllApps() {
    selectedAppIds = apps.map((a) => a.id);
  }

  function clearApps() {
    selectedAppIds = [];
  }

  function usePipelinesPreset(workflowName: 'security.yml' | 'release-android.yml') {
    matchPrefix = `Sancaaa/pipelines/.github/workflows/${workflowName}@`;
    if (pipelinesSha) {
      newUses = `Sancaaa/pipelines/.github/workflows/${workflowName}@${pipelinesSha}`;
    }
  }

  async function runPreview() {
    previewErr = '';
    applyResults = [];
    if (selectedAppIds.length === 0) {
      previewErr = 'Select at least one target app.';
      return;
    }
    previewBusy = true;
    const payload =
      mode === 'template'
        ? {
            mode: 'template',
            slug: selectedSlug,
            file: targetFile,
            params: paramValues,
            app_ids: selectedAppIds,
          }
        : {
            mode: 'bump_pin',
            match_prefix: matchPrefix,
            new_uses: newUses,
            app_ids: selectedAppIds,
          };
    const r = await api<{ pipelines_sha: string; previews: BulkPreviewItem[] }>(
      'POST',
      '/api/templates/bulk-preview',
      payload,
    );
    previewBusy = false;
    if (!r.ok) {
      previewErr = r.error || 'Could not compute bulk diff preview.';
      return;
    }
    previews = r.data.previews || [];
  }

  async function runBulkApply() {
    previewErr = '';
    if (selectedAppIds.length === 0) {
      previewErr = 'Select at least one target app.';
      return;
    }
    applyBusy = true;
    const payload =
      mode === 'template'
        ? {
            mode: 'template',
            slug: selectedSlug,
            file: targetFile,
            params: paramValues,
            app_ids: selectedAppIds,
            overwrite_drift: overwriteDrift,
            confirm_guardrails_override: confirmWarnings,
          }
        : {
            mode: 'bump_pin',
            match_prefix: matchPrefix,
            new_uses: newUses,
            app_ids: selectedAppIds,
            overwrite_drift: overwriteDrift,
            confirm_guardrails_override: confirmWarnings,
          };
    const r = await api<{ opened: number; results: BulkApplyResult[] }>(
      'POST',
      '/api/templates/bulk-apply',
      payload,
    );
    applyBusy = false;
    if (!r.ok) {
      previewErr = r.error || 'Bulk PR apply failed.';
      return;
    }
    applyResults = r.data.results || [];
  }

  function openCreateDialog() {
    newSlug = '';
    newName = '';
    newDesc = '';
    newDefaultFile = 'custom-ci.yml';
    newIRJSON = selectedTemplate?.ir_json || '';
    createErr = '';
    createOpen = true;
  }

  async function submitCustomTemplate(e: SubmitEvent) {
    e.preventDefault();
    createErr = '';
    let parsedIR: unknown;
    try {
      parsedIR = JSON.parse(newIRJSON);
    } catch {
      createErr = 'IR JSON is not valid JSON.';
      return;
    }
    createBusy = true;
    const r = await api<TemplateSpec>('POST', '/api/templates', {
      slug: newSlug,
      name: newName,
      description: newDesc,
      default_file: newDefaultFile,
      params: [],
      ir: parsedIR,
    });
    createBusy = false;
    if (!r.ok) {
      createErr = r.error || 'Could not save custom template.';
      return;
    }
    createOpen = false;
    await load();
  }

  async function removeTemplate(slug: string) {
    const r = await api('POST', `/api/templates/${encodeURIComponent(slug)}/delete`, {});
    if (!r.ok) {
      errorMsg = r.error || 'Could not delete custom template.';
      return;
    }
    await load();
  }
</script>

<header class="page-head">
  <div>
    <h1>Templates</h1>
    <p class="desc">Roll out SHA-pinned workflows or bump shared pins via PR.</p>
  </div>
  <div class="page-actions">
    {#if pipelinesSha}
      <span class="pill" title="Resolved Sancaaa/pipelines commit SHA">
        pipelines {pipelinesTag || 'latest'} @ {pipelinesSha.slice(0, 7)}
      </span>
    {/if}
    <button class="btn btn-primary" type="button" onclick={openCreateDialog}>
      <Plus size={16} /> New custom template
    </button>
  </div>
</header>

{#if errorMsg}
  <p class="form-error">{errorMsg}</p>
{/if}

{#if loading}
  <p class="sub">Loading templates and apps…</p>
{:else}
  <div class="canvas-shell">
    <section class="canvas-panel">
      <div class="sub-tabs">
        <button
          class={mode === 'template' ? 'btn btn-small active' : 'btn btn-small'}
          type="button"
          onclick={() => { mode = 'template'; previews = []; applyResults = []; }}
        >
          <Layers size={14} /> Apply Template
        </button>
        <button
          class={mode === 'bump_pin' ? 'btn btn-small active' : 'btn btn-small'}
          type="button"
          onclick={() => { mode = 'bump_pin'; previews = []; applyResults = []; }}
        >
          <RefreshCw size={14} /> Bulk Bump SHA Pin
        </button>
      </div>

      {#if mode === 'template'}
        <h3>Template Catalog</h3>
        <table>
          <thead>
            <tr>
              <th>Template</th>
              <th>File</th>
              <th>Type</th>
              <th class="col-act">Action</th>
            </tr>
          </thead>
          <tbody>
            {#each templates as tpl}
              <tr>
                <td>
                  <div class="name">{tpl.name}</div>
                  <div class="sub">{tpl.description}</div>
                </td>
                <td><code>.github/workflows/{stripWorkflowsPrefix(tpl.default_file)}</code></td>
                <td>
                  <span class="pill">{tpl.built_in ? 'Built-in' : 'Custom'}</span>
                  {#if tpl.uses_pipelines_sha}
                    <span class="pill">Sancaaa/pipelines</span>
                  {/if}
                </td>
                <td class="col-act">
                  <button
                    class={selectedSlug === tpl.slug ? 'btn btn-primary btn-small' : 'btn btn-small'}
                    type="button"
                    onclick={() => selectTemplate(tpl)}
                  >
                    {selectedSlug === tpl.slug ? 'Selected' : 'Select'}
                  </button>
                  {#if !tpl.built_in}
                    <button
                      class="btn btn-small btn-danger-text"
                      type="button"
                      onclick={() => removeTemplate(tpl.slug)}
                      aria-label="Delete custom template"
                      title="Delete custom template"
                    >
                      <Trash2 size={14} />
                    </button>
                  {/if}
                </td>
              </tr>
            {/each}
          </tbody>
        </table>

        {#if selectedTemplate}
          <h3>Parameters · {selectedTemplate.name}</h3>
          <label class="field">
            <span>Target workflow filename (inside <code>.github/workflows/</code>)</span>
            <input class="input" type="text" bind:value={targetFile} placeholder="ci.yml" />
          </label>
          {#each selectedTemplate.params || [] as param}
            <label class="field">
              <span>{param.label} (<code>{'{{' + param.name + '}}'}</code>)</span>
              <input
                class="input"
                type="text"
                bind:value={paramValues[param.name]}
                placeholder={param.default}
              />
              {#if param.description}
                <span class="hint">{param.description}</span>
              {/if}
            </label>
          {/each}
        {/if}
      {:else}
        <h3>Bump SHA Pin Across Managed Workflows</h3>
        <div class="toolbar">
          <button
            class="btn btn-small"
            type="button"
            onclick={() => usePipelinesPreset('security.yml')}
          >
            Preset: pipelines security.yml
          </button>
          <button
            class="btn btn-small"
            type="button"
            onclick={() => usePipelinesPreset('release-android.yml')}
          >
            Preset: pipelines release-android.yml
          </button>
        </div>
        <label class="field">
          <span>Match <code>uses:</code> prefix</span>
          <input
            class="input"
            type="text"
            bind:value={matchPrefix}
            placeholder="Sancaaa/pipelines/.github/workflows/security.yml@"
          />
        </label>
        <label class="field">
          <span>New SHA-pinned <code>uses:</code> reference (40-char SHA required)</span>
          <input
            class="input"
            type="text"
            bind:value={newUses}
            placeholder="owner/repo@<40-char-sha>"
          />
        </label>
      {/if}

      <div class="gate-box">
        <div class="toolbar">
        <button
          class="btn"
          type="button"
          disabled={previewBusy || selectedAppIds.length === 0}
          onclick={runPreview}
        >
          <FileCode2 size={16} />
          {previewBusy ? 'Computing diffs…' : 'Preview per-repo diffs'}
        </button>
        <button
          class="btn btn-primary"
          type="button"
          disabled={applyBusy || selectedAppIds.length === 0}
          onclick={runBulkApply}
        >
          <GitPullRequest size={16} />
          {applyBusy ? 'Opening PRs…' : `Open PRs (${selectedAppIds.length} ${selectedAppIds.length === 1 ? 'app' : 'apps'})`}
        </button>
      </div>

      <label class="check">
        <input type="checkbox" bind:checked={overwriteDrift} />
        <span>Overwrite repositories with manual YAML drift</span>
      </label>
      <label class="check">
        <input type="checkbox" bind:checked={confirmWarnings} />
        <span>Confirm Repo Readiness warnings (allow PR even if branch protection or CODEOWNERS checks warn)</span>
      </label>

      {#if previewErr}
        <p class="form-error">{previewErr}</p>
      {/if}
      </div>
    </section>

    <section class="canvas-panel" aria-label="Target apps">
      <h3>Target Apps ({selectedAppIds.length}/{apps.length})</h3>
      <div class="toolbar">
        <button class="btn btn-small" type="button" onclick={selectAllApps}>Select all</button>
        <button class="btn btn-small" type="button" onclick={clearApps}>Clear</button>
      </div>
      {#if apps.length === 0}
        <p class="sub">No apps configured yet.</p>
      {:else}
        {#each apps as app}
          <label class="check">
            <input
              type="checkbox"
              checked={selectedAppIds.includes(app.id)}
              onchange={() => toggleApp(app.id)}
            />
            <span>
              <strong>{app.name}</strong>
              <span class="sub">({app.owner}/{app.repo})</span>
            </span>
          </label>
        {/each}
      {/if}
    </section>
  </div>

  {#if applyResults.length > 0}
    <section class="canvas-panel">
      <h3>Bulk PR Apply Results</h3>
      <table>
        <thead>
          <tr>
            <th>App</th>
            <th>File</th>
            <th>Status</th>
            <th>Pull Request</th>
          </tr>
        </thead>
        <tbody>
          {#each applyResults as res}
            {@const prHref = safeGitHubUrl(res.pull_request?.html_url)}
            <tr>
              <td class="name">{res.app_name}</td>
              <td><code>.github/workflows/{stripWorkflowsPrefix(res.file) || '—'}</code></td>
              <td>
                {#if res.ok}
                  <span class="pill"><CheckCircle2 size={13} /> {res.message}</span>
                {:else}
                  <span class="pill danger"><AlertTriangle size={13} /> {res.message}</span>
                {/if}
              </td>
              <td>
                {#if prHref}
                  <a href={prHref} target="_blank" rel="noopener noreferrer">
                    PR #{res.pull_request?.number}
                  </a>
                {:else}
                  <span class="sub">—</span>
                {/if}
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </section>
  {/if}

  {#if previews.length > 0}
    <section class="canvas-panel">
      <h3>Per-Repo Unified Diff Preview</h3>
      {#each previews as p}
        <div class="gate-box">
          <div class="toolbar">
            <strong>{p.app_name}</strong>
            <span class="sub">{p.repo} · <code>.github/workflows/{stripWorkflowsPrefix(p.file) || '—'}</code></span>
            {#if p.ir_hash}
              <span class="pill">{p.ir_hash.slice(0, 19)}…</span>
            {/if}
            {#if p.drifted}
              <span class="pill warn">Manual Drift</span>
            {/if}
            {#if p.readiness && !p.readiness.ready}
              <span class="pill warn">Readiness warnings: {p.readiness.warnings.length}</span>
            {/if}
          </div>
          {#if p.error}
            <p class="form-error">{p.error}</p>
          {:else if p.diff}
            <pre class="yaml-pre">{p.diff}</pre>
          {:else}
            <p class="sub">No YAML changes against remote branch.</p>
          {/if}
        </div>
      {/each}
    </section>
  {/if}
{/if}

<Dialog open={createOpen} title="Save Custom Workflow Template" wide={true} onclose={() => { createOpen = false; }}>
  <form onsubmit={submitCustomTemplate}>
    <label class="field">
      <span>Template slug (lowercase letters, digits, hyphens)</span>
      <input class="input" type="text" bind:value={newSlug} placeholder="team-go-service" required />
    </label>
    <label class="field">
      <span>Display name</span>
      <input class="input" type="text" bind:value={newName} placeholder="Team Go Service CI" required />
    </label>
    <label class="field">
      <span>Description</span>
      <input class="input" type="text" bind:value={newDesc} placeholder="Internal Go CI caller" />
    </label>
    <label class="field">
      <span>Default workflow filename</span>
      <input class="input" type="text" bind:value={newDefaultFile} placeholder="ci.yml" required />
    </label>
    <label class="field">
      <span>Workflow IR JSON</span>
      <textarea class="input" rows={10} bind:value={newIRJSON} required></textarea>
    </label>
    {#if createErr}
      <p class="form-error">{createErr}</p>
    {/if}
    <div class="dialog-actions">
      <button class="btn" type="button" onclick={() => { createOpen = false; }}>Cancel</button>
      <button class="btn btn-primary" type="submit" disabled={createBusy}>
        {createBusy ? 'Saving…' : 'Save Template'}
      </button>
    </div>
  </form>
</Dialog>
