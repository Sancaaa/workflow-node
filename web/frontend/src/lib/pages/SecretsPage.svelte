<script lang="ts">
  import { KeyRound, Plus, RefreshCw, ShieldAlert, Trash2 } from '@lucide/svelte';
  import { api, formatIso, formatUnix } from '../api';
  import { sseStore } from '../sse.svelte';
  import Dialog from '../components/Dialog.svelte';
  import type { AppInfo, OpenBaoConfig, OpenBaoMappingView, SecretsRow } from '../types';

  let rows = $state<SecretsRow[]>([]);
  let apps = $state<AppInfo[]>([]);
  let config = $state<OpenBaoConfig>({
    address: '',
    auth_mode: 'token',
    role_id: '',
    approle_mount: 'approle',
    namespace: '',
    creds_set_at: 0,
    creds_set: false,
    allow_protected: false,
  });
  let mappings = $state<OpenBaoMappingView[]>([]);
  let loading = $state(true);
  let errorMsg = $state('');

  // OpenBao config form
  let cfgAddress = $state('');
  let cfgMode = $state<'token' | 'approle'>('token');
  let cfgRoleId = $state('');
  let cfgMount = $state('approle');
  let cfgNamespace = $state('');
  let cfgSecretCred = $state('');
  let cfgAllowProtected = $state(false);
  let cfgPassword = $state('');
  let cfgStatus = $state('');
  let cfgErr = $state('');

  // New mapping modal
  let addOpen = $state(false);
  let mMount = $state('secret');
  let mPath = $state('apps/shared');
  let mKey = $state('');
  let mType = $state<'actions' | 'dependabot' | 'variable'>('actions');
  let mName = $state('');
  let mAppIds = $state<number[]>([]);
  let mErr = $state('');

  // Sync modal (with password step-up)
  let syncTarget = $state<OpenBaoMappingView | null>(null);
  let syncPassword = $state('');
  let syncErr = $state('');
  let syncBusy = $state(false);
  let syncResults = $state<Array<{ app_id: number; app_name: string; ok: boolean; message: string }>>([]);

  async function load() {
    const [invRes, cfgRes, mapRes, appsRes] = await Promise.all([
      api<{ apps: SecretsRow[] }>('GET', '/api/secrets'),
      api<OpenBaoConfig>('GET', '/api/openbao/config'),
      api<{ allow_protected: boolean; mappings: OpenBaoMappingView[] }>('GET', '/api/openbao/mappings'),
      api<{ apps: AppInfo[] }>('GET', '/api/settings/github'),
    ]);
    loading = false;
    if (!invRes.ok) {
      errorMsg = invRes.error || 'Could not load secret inventory.';
      return;
    }
    rows = invRes.data.apps || [];
    if (cfgRes.ok) {
      config = cfgRes.data;
      cfgAddress = cfgRes.data.address;
      cfgMode = cfgRes.data.auth_mode;
      cfgRoleId = cfgRes.data.role_id;
      cfgMount = cfgRes.data.approle_mount || 'approle';
      cfgNamespace = cfgRes.data.namespace;
      cfgAllowProtected = cfgRes.data.allow_protected;
    }
    if (mapRes.ok) {
      mappings = mapRes.data.mappings || [];
    }
    if (appsRes.ok) {
      apps = appsRes.data.apps || [];
    }
  }

  $effect(() => {
    void sseStore.updateVersion;
    void load();
  });

  async function saveConfig(e: SubmitEvent) {
    e.preventDefault();
    cfgErr = '';
    cfgStatus = '';
    const body: Record<string, unknown> = {
      address: cfgAddress,
      auth_mode: cfgMode,
      role_id: cfgRoleId,
      approle_mount: cfgMount,
      namespace: cfgNamespace,
      allow_protected: cfgAllowProtected,
      password: cfgPassword,
    };
    if (cfgMode === 'token' && cfgSecretCred.trim() !== '') {
      body.token = cfgSecretCred;
    } else if (cfgMode === 'approle' && cfgSecretCred.trim() !== '') {
      body.secret_id = cfgSecretCred;
    }
    const r = await api<OpenBaoConfig>('POST', '/api/openbao/config', body);
    cfgSecretCred = '';
    cfgPassword = '';
    if (!r.ok) {
      cfgErr = r.error || 'Could not save OpenBao settings.';
      return;
    }
    config = r.data;
    cfgStatus = 'Saved OpenBao configuration.';
    await load();
  }

  async function testOpenBao() {
    cfgErr = '';
    cfgStatus = '';
    const r = await api('POST', '/api/openbao/test', {});
    if (!r.ok) {
      cfgErr = r.error || 'OpenBao check failed.';
      return;
    }
    cfgStatus = 'OpenBao connection & auth succeeded.';
  }

  function toggleAppSelection(id: number) {
    if (mAppIds.includes(id)) {
      mAppIds = mAppIds.filter((x) => x !== id);
    } else {
      mAppIds = [...mAppIds, id];
    }
  }

  async function createMapping(e: SubmitEvent) {
    e.preventDefault();
    mErr = '';
    const r = await api('POST', '/api/openbao/mappings', {
      mount: mMount,
      path: mPath,
      key: mKey,
      target_type: mType,
      target_name: mName || mKey,
      app_ids: mAppIds,
    });
    if (!r.ok) {
      mErr = r.error || 'Could not create mapping.';
      return;
    }
    mKey = '';
    mName = '';
    mAppIds = [];
    addOpen = false;
    await load();
  }

  async function deleteMapping(id: number) {
    const r = await api('POST', `/api/openbao/mappings/${id}/delete`, {});
    if (!r.ok) {
      errorMsg = r.error || 'Could not remove mapping.';
      return;
    }
    await load();
  }

  async function runSync(e: SubmitEvent) {
    e.preventDefault();
    if (!syncTarget) return;
    syncBusy = true;
    syncErr = '';
    syncResults = [];
    const r = await api<{
      version: number;
      results: Array<{ app_id: number; app_name: string; ok: boolean; message: string }>;
    }>('POST', `/api/openbao/mappings/${syncTarget.id}/sync`, {
      password: syncPassword,
    });
    syncBusy = false;
    syncPassword = '';
    if (!r.ok) {
      syncErr = r.error || 'Sync failed.';
      return;
    }
    syncResults = r.data.results || [];
    await load();
  }

  function driftClass(d: string): string {
    switch (d) {
      case 'synced': return 'st-ok';
      case 'openbao_newer':
      case 'changed_on_github': return 'warn';
      case 'missing':
      case 'error': return 'danger';
      default: return 'sub';
    }
  }

  function driftLabel(d: string): string {
    switch (d) {
      case 'synced': return 'Synced';
      case 'openbao_newer': return 'OpenBao newer';
      case 'changed_on_github': return 'Changed on GitHub';
      case 'missing': return 'Missing';
      case 'error': return 'Error';
      default: return d;
    }
  }

  const groupedInventoryErrors = $derived.by(() => {
    const map = new Map<string, string[]>();
    for (const r of rows) {
      if (r.state !== 'error' || !r.message) continue;
      const list = map.get(r.message) || [];
      list.push(r.name);
      map.set(r.message, list);
    }
    return [...map.entries()].map(([message, appNames]) => ({ message, appNames }));
  });
</script>

<header class="page-head">
  <div>
    <h1>Secrets</h1>
    <p class="desc">OpenBao sync mappings and GitHub secret inventory.</p>
  </div>
  <div class="page-actions">
    <button class="btn btn-small" type="button" onclick={() => load()}>
      <RefreshCw size={14} /> Refresh
    </button>
  </div>
</header>

{#if errorMsg}
  <div class="notice">{errorMsg}</div>
{/if}

{#if loading}
  <p class="sub">Loading secrets &amp; OpenBao mappings…</p>
{:else}
  <section>
    <div class="section-head">
      <div>
        <h2><KeyRound size={16} /> OpenBao Connection</h2>
        <div class="sub">
          {config.creds_set ? `Credentials stored · updated ${formatUnix(config.creds_set_at)}` : 'No credentials configured yet'}
        </div>
      </div>
      <button class="btn btn-small" type="button" onclick={testOpenBao}>Test Connection</button>
    </div>

    <form onsubmit={saveConfig}>
      <div class="row three">
        <label class="field">
          <span>OpenBao address</span>
          <input class="input" type="url" placeholder="https://bao.internal:8200" bind:value={cfgAddress} />
        </label>
        <label class="field">
          <span>Auth mode</span>
          <select class="input" bind:value={cfgMode}>
            <option value="token">Read-only Token</option>
            <option value="approle">AppRole (role_id + secret_id)</option>
          </select>
        </label>
        <label class="field">
          <span>Namespace (optional)</span>
          <input class="input" type="text" placeholder="admin" bind:value={cfgNamespace} />
        </label>
      </div>

      {#if cfgMode === 'approle'}
        <div class="row">
          <label class="field">
            <span>Role ID</span>
            <input class="input mono" type="text" bind:value={cfgRoleId} />
          </label>
          <label class="field">
            <span>AppRole mount</span>
            <input class="input mono" type="text" bind:value={cfgMount} />
          </label>
        </div>
      {/if}

      <div class="row row-end">
        <label class="field">
          <span>{cfgMode === 'approle' ? 'New Secret ID (write-only)' : 'New Token (write-only)'}</span>
          <input class="input" type="password" autocomplete="off" placeholder="Leave blank to keep existing" bind:value={cfgSecretCred} />
        </label>
        <label class="field">
          <span>Admin password</span>
          <input class="input" type="password" autocomplete="current-password" placeholder="Required for credential or guard changes" bind:value={cfgPassword} />
        </label>
      </div>

      <label class="check">
        <input type="checkbox" bind:checked={cfgAllowProtected} />
        <span><ShieldAlert size={14} /> Allow syncing protected names (KEYSTORE, SIGNING, SIGN_KEY, GPG, PRIVATE_KEY)</span>
      </label>

      {#if cfgErr}<div class="form-error">{cfgErr}</div>{/if}
      {#if cfgStatus}<div class="st-ok">{cfgStatus}</div>{/if}

      <div class="field">
        <button class="btn btn-primary btn-small" type="submit">Save OpenBao Config</button>
      </div>
    </form>
  </section>

  <section>
    <div class="section-head">
      <div>
        <h2>OpenBao → GitHub Mappings</h2>
        <div class="sub">Metadata-only drift inspection and password-confirmed one-way push.</div>
      </div>
      <button class="btn btn-primary btn-small" type="button" onclick={() => { mErr = ''; addOpen = true; }}>
        <Plus size={14} /> Add mapping
      </button>
    </div>

    {#if mappings.length === 0}
      <p class="sub">No OpenBao mappings configured yet.</p>
    {:else}
      <table>
        <thead>
          <tr><th>OpenBao KV v2</th><th>Target</th><th>Version</th><th>Apps &amp; Drift</th><th class="col-act"></th></tr>
        </thead>
        <tbody>
          {#each mappings as m (m.id)}
            <tr>
              <td class="mono">
                {m.mount}/data/{m.path}#{m.key}
                {#if m.protected}<span class="tag tag-warn">protected</span>{/if}
              </td>
              <td>
                <span class="pill">{m.target_type}</span>
                <span class="mono name">{m.target_name}</span>
              </td>
              <td class="num">
                {#if m.openbao_error}
                  <span class="danger" title={m.openbao_error}>Error</span>
                {:else if m.openbao_version > 0}
                  v{m.openbao_version}
                {:else}
                  —
                {/if}
              </td>
              <td>
                {#each m.targets as t}
                  <div>
                    <strong>{t.app_name}</strong> ({t.owner}/{t.repo}):
                    <span class={driftClass(t.drift)}>{driftLabel(t.drift)}</span>
                    {#if t.last_synced_version > 0}
                      <span class="sub"> · synced v{t.last_synced_version} by {t.synced_by}</span>
                    {/if}
                  </div>
                {/each}
              </td>
              <td class="col-act">
                <button
                  class="btn btn-small btn-primary"
                  type="button"
                  onclick={() => {
                    syncPassword = '';
                    syncErr = '';
                    syncResults = [];
                    syncTarget = m;
                  }}
                >
                  Sync…
                </button>
                <button
                  class="btn btn-small btn-danger-text"
                  type="button"
                  aria-label={`Delete mapping ${m.target_name}`}
                  title="Delete mapping"
                  onclick={() => deleteMapping(m.id)}
                >
                  <Trash2 size={12} />
                </button>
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
        <h2>Repository Actions Secrets Inventory</h2>
        <div class="sub">Secret names and age across managed apps.</div>
      </div>
    </div>
    {#if groupedInventoryErrors.length > 0}
      <div class="notice">
        <div>
          <strong>Unable to read repository secrets:</strong>
          <ul class="notice-list">
            {#each groupedInventoryErrors as ge}
              <li>{ge.message} ({ge.appNames.join(', ')})</li>
            {/each}
          </ul>
        </div>
      </div>
    {/if}
    {#each rows as app (app.id)}
      {#if app.state !== 'error'}
        <h3>{app.name} <span class="sub">({app.owner}/{app.repo})</span></h3>
        {#if app.secrets.length === 0}
          <p class="sub">No Actions secrets.</p>
        {:else}
          <table>
            <thead><tr><th>Name</th><th>Last updated</th><th>Age</th></tr></thead>
            <tbody>
              {#each app.secrets as sec}
                <tr class={sec.old ? 'secret-old' : ''}>
                  <td class="mono name">{sec.name}</td>
                  <td class="num">{formatIso(sec.updated_at)}</td>
                  <td>{#if sec.old}<span class="warn">Older than 180d</span>{:else}OK{/if}</td>
                </tr>
              {/each}
            </tbody>
          </table>
        {/if}
      {/if}
    {/each}
  </section>
{/if}

<Dialog open={addOpen} title="Add OpenBao mapping" wide={true} onclose={() => { addOpen = false; }}>
  <form onsubmit={createMapping}>
    <div class="row three">
      <label class="field">
        <span>KV v2 mount</span>
        <input class="input mono" type="text" required bind:value={mMount} />
      </label>
      <label class="field">
        <span>Secret path</span>
        <input class="input mono" type="text" required bind:value={mPath} />
      </label>
      <label class="field">
        <span>Secret key</span>
        <input class="input mono" type="text" required bind:value={mKey} />
      </label>
    </div>
    <div class="row">
      <label class="field">
        <span>GitHub target type</span>
        <select class="input" bind:value={mType}>
          <option value="actions">Actions Secret</option>
          <option value="dependabot">Dependabot Secret</option>
          <option value="variable">Actions Variable</option>
        </select>
      </label>
      <label class="field">
        <span>GitHub target name</span>
        <input class="input mono" type="text" required placeholder="DATABASE_URL" bind:value={mName} />
      </label>
    </div>

    <div class="field">
      <span>Target apps</span>
      {#each apps as a}
        <label class="check">
          <input type="checkbox" checked={mAppIds.includes(a.id)} onchange={() => toggleAppSelection(a.id)} />
          <span>{a.name} ({a.owner}/{a.repo})</span>
        </label>
      {/each}
    </div>

    {#if mErr}<div class="form-error">{mErr}</div>{/if}
    <div class="dialog-actions">
      <button class="btn" type="button" onclick={() => { addOpen = false; }}>Cancel</button>
      <button class="btn btn-primary" type="submit">Create mapping</button>
    </div>
  </form>
</Dialog>

<Dialog
  open={syncTarget !== null}
  title={syncTarget ? `Sync ${syncTarget.target_name} from OpenBao` : ''}
  wide={true}
  onclose={() => { syncTarget = null; }}
>
  {#if syncTarget}
    <form onsubmit={runSync}>
      <p class="sub">
        Reads <span class="mono">{syncTarget.mount}/data/{syncTarget.path}#{syncTarget.key}</span> into memory, seals with each target repository's Curve25519 key, pushes to GitHub, and discards the secret buffer immediately.
      </p>
      <label class="field">
        <span>Confirm admin password</span>
        <input class="input" type="password" required autocomplete="current-password" bind:value={syncPassword} />
      </label>

      {#if syncResults.length > 0}
        <table>
          <thead><tr><th>App</th><th>Result</th></tr></thead>
          <tbody>
            {#each syncResults as res}
              <tr>
                <td class="name">{res.app_name}</td>
                <td class={res.ok ? 'st-ok' : 'danger'}>{res.message}</td>
              </tr>
            {/each}
          </tbody>
        </table>
      {/if}

      {#if syncErr}<div class="form-error">{syncErr}</div>{/if}
      <div class="dialog-actions">
        <button class="btn" type="button" onclick={() => { syncTarget = null; }}>Close</button>
        <button class="btn btn-primary" type="submit" disabled={syncBusy}>
          {syncBusy ? 'Syncing…' : 'Sync now'}
        </button>
      </div>
    </form>
  {/if}
</Dialog>
