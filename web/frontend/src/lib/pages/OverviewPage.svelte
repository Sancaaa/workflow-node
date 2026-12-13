<script lang="ts">
  import { AlertTriangle, ChevronRight, ExternalLink, Play, RefreshCw } from '@lucide/svelte';
  import { api, formatIso, runDotClass, safeGitHubUrl } from '../api';
  import { sseStore } from '../sse.svelte';
  import PressButtonModal from '../components/PressButtonModal.svelte';
  import type { AppCard, AppsResponse, ButtonView, FreezeState } from '../types';

  interface Props {
    isAdmin: boolean;
    onopenapp: (appId: number) => void;
    ongotosettings: () => void;
  }

  let { isAdmin, onopenapp, ongotosettings }: Props = $props();

  let cards = $state<AppCard[]>([]);
  let freeze = $state<FreezeState>({ enabled: false, reason: '', set_by: '', set_at: 0 });
  let refreshSeconds = $state(10);
  let loading = $state(true);
  let errorMsg = $state('');

  let pressTarget = $state<{ app: AppCard; btn: ButtonView } | null>(null);

  const sharedError = $derived.by(() => {
    const errs = cards.map((c) => c.error).filter(Boolean);
    if (errs.length < 2) return '';
    const first = errs[0];
    return errs.every((e) => e === first) ? first : '';
  });

  const sharedErrorCount = $derived(
    sharedError ? cards.filter((c) => c.error === sharedError).length : 0,
  );

  async function loadApps() {
    const r = await api<AppsResponse>('GET', '/api/apps');
    loading = false;
    if (!r.ok) {
      errorMsg = r.error || 'Could not load apps.';
      return;
    }
    errorMsg = '';
    cards = r.data.apps || [];
    if (r.data.freeze) freeze = r.data.freeze;
    refreshSeconds = r.data.refresh_seconds || 10;
  }

  $effect(() => {
    void sseStore.updateVersion;
    void loadApps();
  });

  $effect(() => {
    const waitSec = sseStore.connected ? Math.max(refreshSeconds, 60) : refreshSeconds;
    const handle = setInterval(() => {
      if (document.visibilityState === 'visible') {
        void loadApps();
      }
    }, waitSec * 1000);
    return () => clearInterval(handle);
  });
</script>

<header class="page-head">
  <div>
    <h1>Apps</h1>
    <p class="desc">Repositories, live environments, and deploy actions.</p>
  </div>
  <div class="page-actions">
    <span class={sseStore.connected ? 'pill pill-live' : 'pill'}>
      {sseStore.connected ? 'Live SSE' : `Polling ${refreshSeconds}s`}
    </span>
    <button class="btn btn-small" type="button" onclick={() => loadApps()}>
      <RefreshCw size={14} /> Refresh
    </button>
  </div>
</header>

{#if freeze.enabled}
  <div class="freeze-banner" role="status">
    <div>
      <div class="freeze-banner-title">
        <AlertTriangle size={16} /> Global Deployment Freeze Active
      </div>
      <div>{freeze.reason} {#if freeze.set_by}<span class="sub">(by {freeze.set_by})</span>{/if}</div>
    </div>
    {#if isAdmin}
      <button class="btn btn-small" type="button" onclick={ongotosettings}>Manage Freeze</button>
    {/if}
  </div>
{/if}

{#if sharedError}
  <div class="notice">
    <span>GitHub connection error ({sharedErrorCount} apps): {sharedError}</span>
    {#if isAdmin}
      <button class="btn btn-small" type="button" onclick={ongotosettings}>Settings</button>
    {/if}
  </div>
{/if}

{#if loading}
  <p class="sub">Loading apps…</p>
{:else if errorMsg}
  <div class="notice">{errorMsg}</div>
{:else if cards.length === 0}
  <div class="empty">
    <p>No apps yet (or none granted to your account).</p>
    {#if isAdmin}
      <button class="btn btn-primary" type="button" onclick={ongotosettings}>Open Settings</button>
    {/if}
  </div>
{:else}
  <div class="cards">
    {#each cards as app (app.id)}
      <article class="card">
        <div class="card-head">
          <button class="link-button card-title-btn" type="button" onclick={() => onopenapp(app.id)}>
            <span>{app.name}</span>
            <ChevronRight size={15} />
          </button>
          <span class="card-repo">
            {#if safeGitHubUrl(app.url)}
              <a href={safeGitHubUrl(app.url)} target="_blank" rel="noopener noreferrer">
                {app.owner}/{app.repo} <ExternalLink size={12} />
              </a>
            {:else}
              {app.owner}/{app.repo}
            {/if}
          </span>
        </div>

        <div class="env-strip">
          {#if app.release}
            <span class="pill">Release {app.release.tag}</span>
          {/if}
          {#each app.environments as env}
            <span class="pill">
              {env.name}: {env.version}{#if (env.behind ?? 0) > 0} ({env.behind} behind){/if}
            </span>
          {/each}
        </div>

        {#if app.error && app.error !== sharedError}
          <div class="notice">{app.error}</div>
        {:else if app.error}
          <p class="sub">Runs unavailable (GitHub token error).</p>
        {:else if app.runs.length === 0}
          <p class="sub">No runs on {app.default_branch || 'default branch'} yet.</p>
        {:else}
          <div class="button-lines">
            {#each app.runs as run (run.id)}
              <div class="run-line">
                <span class={`dot ${runDotClass(run.status, run.conclusion)}`}></span>
                {#if safeGitHubUrl(run.url)}
                  <a class="run-name" href={safeGitHubUrl(run.url)} target="_blank" rel="noopener noreferrer">
                    {run.workflow || run.name}
                  </a>
                {:else}
                  <span class="run-name">{run.workflow || run.name}</span>
                {/if}
                <span class="run-meta">{run.status === 'completed' ? run.conclusion : run.status}</span>
                <span class="run-meta">{formatIso(run.updated_at)}</span>
                {#if run.failure && run.failure.note}
                  <div class="failure">
                    <div class="failure-note danger">{run.failure.note}</div>
                  </div>
                {/if}
              </div>
            {/each}
          </div>
        {/if}

        {#if app.buttons.length > 0}
          <div class="button-lines">
            {#each app.buttons as btn (btn.id)}
              <div class="button-line">
                <button
                  class="btn btn-small"
                  type="button"
                  disabled={!btn.can_press}
                  onclick={() => { pressTarget = { app, btn }; }}
                >
                  <Play size={12} /> {btn.label}
                </button>
                {#if btn.env_scope}
                  <span class="tag">{btn.env_scope}</span>
                {/if}
                {#if btn.gated}
                  <span class="tag tag-warn">gated</span>
                {/if}
                {#if btn.last}
                  <span class="dispatch-note sub" title={btn.last.error || ''}>
                    <span class={btn.last.state === 'failed' ? 'tag tag-danger' : 'tag'}>
                      {btn.last.state}
                    </span>
                    <span>{btn.last.username}</span>
                    {#if btn.last.run_url && safeGitHubUrl(btn.last.run_url)}
                      · <a href={safeGitHubUrl(btn.last.run_url)} target="_blank" rel="noopener noreferrer">#{btn.last.run_id}</a>
                    {/if}
                    {#if btn.last.error}
                      · <span class="danger">{btn.last.error.length > 48 ? btn.last.error.slice(0, 48) + '…' : btn.last.error}</span>
                    {/if}
                  </span>
                {/if}
              </div>
            {/each}
          </div>
        {/if}
      </article>
    {/each}
  </div>
{/if}

<PressButtonModal
  app={pressTarget ? pressTarget.app : { id: 0, name: '', owner: '', repo: '', url: '' }}
  button={pressTarget ? pressTarget.btn : null}
  onclose={() => { pressTarget = null; }}
  onstarted={() => loadApps()}
/>
