<script lang="ts">
  import { AlertTriangle, Download, Plus, Trash2, Upload } from '@lucide/svelte';
  import { api, formatUnix } from '../api';
  import Dialog from '../components/Dialog.svelte';
  import type { AccountView, AppInfo, ConfigImportResult, DashboardLinks, FreezeState } from '../types';

  interface Props {
    links: DashboardLinks;
    onlinksaved: (links: DashboardLinks) => void;
  }

  let { links, onlinksaved }: Props = $props();

  let accounts = $state<AccountView[]>([]);
  let apps = $state<AppInfo[]>([]);
  let freeze = $state<FreezeState>({ enabled: false, reason: '', set_by: '', set_at: 0 });
  let freezeReason = $state('');
  let freezeErr = $state('');
  let freezeBusy = $state(false);
  let activeTab = $state<'general' | 'github' | 'dashboards' | 'config'>('general');
  let loading = $state(true);
  let errorMsg = $state('');

  // Links form
  let headnodeUrl = $state('');
  let infraUrl = $state('');
  let orchestraUrl = $state('');
  let linksMsg = $state('');
  let linksErr = $state('');

  // Dialogs
  let addAccOpen = $state(false);
  let newLogin = $state('');
  let modalErr = $state('');

  let patTarget = $state<AccountView | null>(null);
  let patVal = $state('');

  let appAuthTarget = $state<AccountView | null>(null);
  let ghAppId = $state('');
  let ghInstallId = $state('');
  let ghPem = $state('');

  let whTarget = $state<AccountView | null>(null);
  let whSecret = $state('');

  // Config-as-Code (workflow-node.yaml)
  let configYAML = $state('');
  let configMsg = $state('');
  let configErr = $state('');
  let configBusy = $state(false);

  let testResult = $state<{
    login: string;
    checks: Array<{ app_id: number; name: string; repo: string; reachable: boolean; message: string }>;
  } | null>(null);

  let addAppOpen = $state(false);
  let appRepo = $state('');
  let appName = $state('');
  let appPos = $state('');

  $effect(() => {
    headnodeUrl = links.headnode_url || '';
    infraUrl = links.infra_url || '';
    orchestraUrl = links.orchestra_url || '';
  });

  async function load() {
    const [ghRes, frRes] = await Promise.all([
      api<{ accounts: AccountView[]; apps: AppInfo[] }>('GET', '/api/settings/github'),
      api<FreezeState>('GET', '/api/settings/freeze'),
    ]);
    loading = false;
    if (!ghRes.ok) {
      errorMsg = ghRes.error || 'Could not load settings.';
      return;
    }
    accounts = ghRes.data.accounts || [];
    apps = ghRes.data.apps || [];
    if (frRes.ok) {
      freeze = frRes.data;
      freezeReason = frRes.data.reason || '';
    }
  }

  $effect(() => {
    void load();
  });

  async function toggleFreeze(enable: boolean) {
    freezeErr = '';
    freezeBusy = true;
    const r = await api<FreezeState>('POST', '/api/settings/freeze', {
      enabled: enable,
      reason: enable ? freezeReason : '',
    });
    freezeBusy = false;
    if (!r.ok) {
      freezeErr = r.error || 'Could not change freeze state.';
      return;
    }
    freeze = r.data;
    freezeReason = r.data.reason || '';
  }

  async function saveLinks(e: SubmitEvent) {
    e.preventDefault();
    linksErr = '';
    linksMsg = '';
    const r = await api<DashboardLinks>('POST', '/api/settings/links', {
      headnode_url: headnodeUrl,
      infra_url: infraUrl,
      orchestra_url: orchestraUrl,
    });
    if (!r.ok) {
      linksErr = r.error || 'Could not save links.';
      return;
    }
    linksMsg = 'Saved.';
    onlinksaved(r.data);
  }

  async function createAccount(e: SubmitEvent) {
    e.preventDefault();
    modalErr = '';
    const r = await api('POST', '/api/github/accounts', { login: newLogin });
    if (!r.ok) {
      modalErr = r.error || 'Could not add account.';
      return;
    }
    newLogin = '';
    addAccOpen = false;
    await load();
  }

  async function savePat(e: SubmitEvent) {
    e.preventDefault();
    if (!patTarget) return;
    modalErr = '';
    const r = await api('POST', `/api/github/accounts/${patTarget.id}/token`, { token: patVal });
    patVal = '';
    if (!r.ok) {
      modalErr = r.error || 'Could not save token.';
      return;
    }
    patTarget = null;
    await load();
  }

  async function saveAppAuth(e: SubmitEvent) {
    e.preventDefault();
    if (!appAuthTarget) return;
    modalErr = '';
    const r = await api('POST', `/api/github/accounts/${appAuthTarget.id}/app`, {
      app_id: Number(ghAppId),
      installation_id: Number(ghInstallId),
      private_key: ghPem,
    });
    ghPem = '';
    if (!r.ok) {
      modalErr = r.error || 'Could not configure GitHub App.';
      return;
    }
    appAuthTarget = null;
    await load();
  }

  async function saveWebhook(e: SubmitEvent) {
    e.preventDefault();
    if (!whTarget) return;
    modalErr = '';
    const r = await api('POST', `/api/github/accounts/${whTarget.id}/webhook-secret`, { secret: whSecret });
    whSecret = '';
    if (!r.ok) {
      modalErr = r.error || 'Could not save webhook secret.';
      return;
    }
    whTarget = null;
    await load();
  }

  async function testAccount(a: AccountView) {
    const r = await api<{ checks: Array<{ app_id: number; name: string; repo: string; reachable: boolean; message: string }> }>(
      'POST',
      `/api/github/accounts/${a.id}/test`,
    );
    if (r.ok) {
      testResult = { login: a.login, checks: r.data.checks || [] };
      await load();
    } else {
      errorMsg = r.error || 'Test failed.';
    }
  }

  async function removeAccount(id: number) {
    const r = await api('POST', `/api/github/accounts/${id}/delete`, {});
    if (!r.ok) {
      errorMsg = r.error || 'Could not remove account.';
      return;
    }
    await load();
  }

  async function createApp(e: SubmitEvent) {
    e.preventDefault();
    modalErr = '';
    const body: Record<string, unknown> = { repo: appRepo, name: appName };
    if (appPos !== '') body.position = Number(appPos);
    const r = await api('POST', '/api/apps', body);
    if (!r.ok) {
      modalErr = r.error || 'Could not add app.';
      return;
    }
    appRepo = '';
    appName = '';
    appPos = '';
    addAppOpen = false;
    await load();
  }

  async function removeApp(id: number) {
    const r = await api('POST', `/api/apps/${id}/delete`, {});
    if (!r.ok) {
      errorMsg = r.error || 'Could not remove app.';
      return;
    }
    await load();
  }

  async function loadConfigYAML() {
    configErr = '';
    configMsg = '';
    configBusy = true;
    const resp = await fetch('/api/config/export', { credentials: 'same-origin' });
    configBusy = false;
    if (!resp.ok) {
      configErr = `Could not export configuration (HTTP ${resp.status}).`;
      return;
    }
    configYAML = await resp.text();
    configMsg = 'Loaded workflow-node.yaml snapshot (zero secrets included).';
  }

  async function importConfigYAML(e: SubmitEvent) {
    e.preventDefault();
    configErr = '';
    configMsg = '';
    if (!configYAML.trim()) {
      configErr = 'Paste workflow-node.yaml content first.';
      return;
    }
    configBusy = true;
    const resp = await fetch('/api/config/import', {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/yaml' },
      body: configYAML,
    });
    const text = await resp.text();
    configBusy = false;
    let parsed: ConfigImportResult & { error?: string } = {
      apps_upserted: 0,
      buttons_upserted: 0,
      roles_set: 0,
      mappings_created: 0,
    };
    try {
      parsed = JSON.parse(text);
    } catch {
      parsed.error = text;
    }
    if (!resp.ok) {
      configErr = parsed.error || `Import failed (HTTP ${resp.status}).`;
      return;
    }
    const warnSuffix = parsed.warnings && parsed.warnings.length > 0
      ? ` · warnings: ${parsed.warnings.join('; ')}`
      : '';
    configMsg = `Imported ${parsed.apps_upserted} app(s), ${parsed.buttons_upserted} button(s), ${parsed.roles_set} RBAC grant(s), ${parsed.mappings_created} OpenBao mapping(s)${warnSuffix}.`;
    await load();
  }
</script>

<header class="page-head">
  <div>
    <h1>Settings</h1>
    <p class="desc">Freeze switch, GitHub credentials, apps, links, and Config-as-Code.</p>
  </div>
</header>

<div class="sub-tabs" role="tablist" aria-label="Settings sections">
  <button
    class={activeTab === 'general' ? 'btn btn-small active' : 'btn btn-small'}
    type="button"
    role="tab"
    aria-selected={activeTab === 'general'}
    onclick={() => { activeTab = 'general'; }}
  >
    General &amp; Freeze
  </button>
  <button
    class={activeTab === 'github' ? 'btn btn-small active' : 'btn btn-small'}
    type="button"
    role="tab"
    aria-selected={activeTab === 'github'}
    onclick={() => { activeTab = 'github'; }}
  >
    GitHub &amp; Apps
  </button>
  <button
    class={activeTab === 'dashboards' ? 'btn btn-small active' : 'btn btn-small'}
    type="button"
    role="tab"
    aria-selected={activeTab === 'dashboards'}
    onclick={() => { activeTab = 'dashboards'; }}
  >
    Dashboards
  </button>
  <button
    class={activeTab === 'config' ? 'btn btn-small active' : 'btn btn-small'}
    type="button"
    role="tab"
    aria-selected={activeTab === 'config'}
    onclick={() => { activeTab = 'config'; }}
  >
    Config-as-Code
  </button>
</div>

{#if errorMsg}
  <div class="notice">{errorMsg}</div>
{/if}

{#if loading}
  <p class="sub">Loading settings…</p>
{:else if activeTab === 'general'}
  <section class="freeze-banner">
    <div>
      <div class="freeze-banner-title">
        <AlertTriangle size={16} /> Global Deployment Freeze
      </div>
      <div class="sub">
        {#if freeze.enabled}
          ACTIVE since {formatUnix(freeze.set_at)} by {freeze.set_by}: {freeze.reason}
        {:else}
          Blocks production deploys across all apps unless an admin provides an override reason.
        {/if}
      </div>
      <div class="inline-form">
        <input
          class="input input-small freeze-reason-input"
          type="text"
          placeholder="Freeze reason (e.g. Incident #42 / Friday freeze)"
          bind:value={freezeReason}
        />
        {#if freeze.enabled}
          <button class="btn btn-small" type="button" disabled={freezeBusy} onclick={() => toggleFreeze(false)}>
            Lift Freeze
          </button>
        {:else}
          <button class="btn btn-danger btn-small" type="button" disabled={freezeBusy} onclick={() => toggleFreeze(true)}>
            Enable Global Freeze
          </button>
        {/if}
      </div>
      {#if freezeErr}<div class="form-error">{freezeErr}</div>{/if}
    </div>
  </section>
{:else if activeTab === 'github'}
  <section>
    <div class="section-head">
      <div>
        <h2>GitHub accounts</h2>
        <div class="sub">GitHub App (.pem) or PAT credentials and optional webhook secret.</div>
      </div>
      <button class="btn btn-primary btn-small" type="button" onclick={() => { modalErr = ''; addAccOpen = true; }}>
        <Plus size={14} /> Add account
      </button>
    </div>

    <table>
      <thead>
        <tr><th>Account</th><th>Credentials</th><th>Webhook</th><th>Calls</th><th>Rate limit</th><th class="col-act"></th></tr>
      </thead>
      <tbody>
        {#each accounts as a (a.id)}
          <tr>
            <td class="name">{a.login}</td>
            <td>
              {#if a.auth_type === 'github_app'}
                GitHub App #{a.app_id} (inst. {a.installation_id})
                {#if a.token_set} · Key {formatUnix(a.token_set_at)}{:else} · <span class="danger">No key</span>{/if}
              {:else if a.token_set}
                PAT · Set {formatUnix(a.token_set_at)}
              {:else}
                <span class="st-refused">Not set</span>
              {/if}
            </td>
            <td>{a.webhook_secret_set ? 'Set' : 'Not set'}</td>
            <td class="sub">{a.stats.requests} req / {a.stats.not_modified} 304 / {a.stats.from_memory} mem</td>
            <td class="sub">{a.stats.rate_known ? `${a.stats.rate_remaining}/${a.stats.rate_limit}` : '—'}</td>
            <td class="col-act">
              <button class="btn btn-small" type="button" onclick={() => { modalErr = ''; patTarget = a; }}>
                Set PAT…
              </button>
              <button
                class="btn btn-small"
                type="button"
                onclick={() => {
                  modalErr = '';
                  ghAppId = a.app_id > 0 ? String(a.app_id) : '';
                  ghInstallId = a.installation_id > 0 ? String(a.installation_id) : '';
                  ghPem = '';
                  appAuthTarget = a;
                }}
              >
                GitHub App…
              </button>
              <button class="btn btn-small" type="button" onclick={() => { modalErr = ''; whTarget = a; }}>
                Webhook…
              </button>
              {#if a.token_set}
                <button class="btn btn-small" type="button" onclick={() => testAccount(a)}>Test</button>
              {/if}
              <button
                class="btn btn-small btn-danger-text"
                type="button"
                aria-label={`Delete account ${a.login}`}
                title="Delete account"
                onclick={() => removeAccount(a.id)}
              >
                <Trash2 size={12} />
              </button>
            </td>
          </tr>
        {/each}
      </tbody>
    </table>
  </section>

  <section>
    <div class="section-head">
      <div>
        <h2>Apps</h2>
        <div class="sub">Repositories shown on Apps and guarded by RBAC.</div>
      </div>
      <button class="btn btn-primary btn-small" type="button" onclick={() => { modalErr = ''; addAppOpen = true; }}>
        <Plus size={14} /> Add app
      </button>
    </div>

    <table>
      <thead><tr><th>Position</th><th>Name</th><th>Repository</th><th class="col-act"></th></tr></thead>
      <tbody>
        {#each apps as app (app.id)}
          <tr>
            <td class="num">{app.position}</td>
            <td class="name">{app.name}</td>
            <td class="mono">{app.owner}/{app.repo}</td>
            <td class="col-act">
              <button class="btn btn-small btn-danger-text" type="button" onclick={() => removeApp(app.id)}>
                <Trash2 size={12} /> Remove
              </button>
            </td>
          </tr>
        {/each}
      </tbody>
    </table>
  </section>
{:else if activeTab === 'dashboards'}
  <section>
    <div class="section-head">
      <div>
        <h2>Other dashboards</h2>
        <div class="sub">HTTPS URLs only (empty hides the sidebar link).</div>
      </div>
    </div>
    <form onsubmit={saveLinks}>
      <div class="row three">
        <label class="field">
          <span>Headnode</span>
          <input class="input" type="url" placeholder="https://..." bind:value={headnodeUrl} />
        </label>
        <label class="field">
          <span>Infra-node</span>
          <input class="input" type="url" placeholder="https://..." bind:value={infraUrl} />
        </label>
        <label class="field">
          <span>Orchestra-node</span>
          <input class="input" type="url" placeholder="https://..." bind:value={orchestraUrl} />
        </label>
      </div>
      {#if linksErr}<div class="form-error">{linksErr}</div>{/if}
      {#if linksMsg}<div class="st-ok">{linksMsg}</div>{/if}
      <div class="field">
        <button class="btn btn-primary btn-small" type="submit">Save dashboard links</button>
      </div>
    </form>
  </section>
{:else if activeTab === 'config'}
  <section>
    <div class="section-head">
      <div>
        <h2>Config-as-Code (<code>workflow-node.yaml</code>)</h2>
        <div class="sub">Export or import apps, buttons, RBAC grants, and OpenBao mappings (no secrets).</div>
      </div>
      <div class="page-actions">
        <button class="btn btn-small" type="button" disabled={configBusy} onclick={loadConfigYAML}>
          Load current YAML
        </button>
        <a class="btn btn-small" href="/api/config/export" download="workflow-node.yaml">
          <Download size={14} /> Download YAML
        </a>
      </div>
    </div>
    <form onsubmit={importConfigYAML}>
      <label class="field">
        <span>Declarative <code>workflow-node.yaml</code></span>
        <textarea class="input" rows={10} bind:value={configYAML} placeholder="api_version: 1&#10;apps: []"></textarea>
      </label>
      {#if configErr}<div class="form-error">{configErr}</div>{/if}
      {#if configMsg}<div class="st-ok">{configMsg}</div>{/if}
      <div class="field">
        <button class="btn btn-primary btn-small" type="submit" disabled={configBusy}>
          <Upload size={14} /> {configBusy ? 'Importing…' : 'Import workflow-node.yaml'}
        </button>
      </div>
    </form>
  </section>
{/if}

<Dialog open={addAccOpen} title="Add GitHub account" onclose={() => { addAccOpen = false; }}>
  <form onsubmit={createAccount}>
    <label class="field">
      <span>GitHub login</span>
      <input class="input" type="text" required autocapitalize="none" spellcheck="false" bind:value={newLogin} />
    </label>
    {#if modalErr}<div class="form-error">{modalErr}</div>{/if}
    <div class="dialog-actions">
      <button class="btn" type="button" onclick={() => { addAccOpen = false; }}>Cancel</button>
      <button class="btn btn-primary" type="submit">Add account</button>
    </div>
  </form>
</Dialog>

<Dialog open={patTarget !== null} title={patTarget ? `Set PAT for ${patTarget.login}` : ''} onclose={() => { patTarget = null; }}>
  <form onsubmit={savePat}>
    <label class="field">
      <span>Fine-grained PAT</span>
      <input class="input" type="password" required autocomplete="off" bind:value={patVal} />
    </label>
    {#if modalErr}<div class="form-error">{modalErr}</div>{/if}
    <div class="dialog-actions">
      <button class="btn" type="button" onclick={() => { patTarget = null; }}>Cancel</button>
      <button class="btn btn-primary" type="submit">Save PAT</button>
    </div>
  </form>
</Dialog>

<Dialog open={appAuthTarget !== null} title={appAuthTarget ? `Configure GitHub App for ${appAuthTarget.login}` : ''} onclose={() => { appAuthTarget = null; }}>
  <form onsubmit={saveAppAuth}>
    <div class="row">
      <label class="field">
        <span>App ID</span>
        <input class="input" type="number" min={1} required bind:value={ghAppId} />
      </label>
      <label class="field">
        <span>Installation ID</span>
        <input class="input" type="number" min={1} required bind:value={ghInstallId} />
      </label>
    </div>
    <label class="field">
      <span>Private key (.pem)</span>
      <textarea
        class="input"
        rows={6}
        bind:value={ghPem}
        required={!appAuthTarget || appAuthTarget.auth_type !== 'github_app' || !appAuthTarget.token_set}
        placeholder="-----BEGIN RSA PRIVATE KEY-----"
      ></textarea>
    </label>
    {#if modalErr}<div class="form-error">{modalErr}</div>{/if}
    <div class="dialog-actions">
      <button class="btn" type="button" onclick={() => { appAuthTarget = null; }}>Cancel</button>
      <button class="btn btn-primary" type="submit">Save GitHub App</button>
    </div>
  </form>
</Dialog>

<Dialog open={whTarget !== null} title={whTarget ? `Webhook secret for ${whTarget.login}` : ''} onclose={() => { whTarget = null; }}>
  <form onsubmit={saveWebhook}>
    <p class="sub">GitHub webhooks should target /api/webhooks/github using X-Hub-Signature-256.</p>
    <label class="field">
      <span>Webhook secret (8–500 chars)</span>
      <input class="input" type="password" minlength={8} required autocomplete="off" bind:value={whSecret} />
    </label>
    {#if modalErr}<div class="form-error">{modalErr}</div>{/if}
    <div class="dialog-actions">
      <button class="btn" type="button" onclick={() => { whTarget = null; }}>Cancel</button>
      <button class="btn btn-primary" type="submit">Save secret</button>
    </div>
  </form>
</Dialog>

<Dialog open={addAppOpen} title="Add app" onclose={() => { addAppOpen = false; }}>
  <form onsubmit={createApp}>
    <label class="field">
      <span>Repository (owner/repo)</span>
      <input class="input" type="text" required placeholder="Sancaaa/api" bind:value={appRepo} />
    </label>
    <label class="field">
      <span>Display name (optional)</span>
      <input class="input" type="text" maxlength={60} bind:value={appName} />
    </label>
    <label class="field">
      <span>Position (optional)</span>
      <input class="input" type="number" min={0} max={9999} bind:value={appPos} />
    </label>
    {#if modalErr}<div class="form-error">{modalErr}</div>{/if}
    <div class="dialog-actions">
      <button class="btn" type="button" onclick={() => { addAppOpen = false; }}>Cancel</button>
      <button class="btn btn-primary" type="submit">Add app</button>
    </div>
  </form>
</Dialog>

<Dialog open={testResult !== null} title={testResult ? `Test ${testResult.login}` : ''} onclose={() => { testResult = null; }}>
  {#if testResult}
    {#if testResult.checks.length === 0}
      <p>No app uses this account yet.</p>
    {:else}
      <table>
        <thead><tr><th>App</th><th>Repo</th><th>Result</th></tr></thead>
        <tbody>
          {#each testResult.checks as c}
            <tr>
              <td class="name">{c.name}</td>
              <td class="mono">{c.repo}</td>
              <td class={c.reachable ? 'st-ok' : 'danger'}>{c.message}</td>
            </tr>
          {/each}
        </tbody>
      </table>
    {/if}
    <div class="dialog-actions">
      <button class="btn btn-primary" type="button" onclick={() => { testResult = null; }}>Close</button>
    </div>
  {/if}
</Dialog>
