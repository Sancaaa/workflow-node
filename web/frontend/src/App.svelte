<script lang="ts">
  import {
    AlertTriangle,
    CheckSquare,
    GitBranch,
    History,
    KeyRound,
    Layers,
    LayoutGrid,
    LogOut,
    Menu,
    Search,
    Settings,
    Shield,
    User as UserIcon,
    Users,
  } from '@lucide/svelte';
  import { api, formatUptime, safeDashboardUrl } from './lib/api';
  import { sseStore } from './lib/sse.svelte';
  import CommandPalette from './lib/components/CommandPalette.svelte';
  import LoginPage from './lib/pages/LoginPage.svelte';
  import OverviewPage from './lib/pages/OverviewPage.svelte';
  import AppDetailPage from './lib/pages/AppDetailPage.svelte';
  import WorkflowCanvasPage from './lib/pages/WorkflowCanvasPage.svelte';
  import InboxPage from './lib/pages/InboxPage.svelte';
  import MatrixPage from './lib/pages/MatrixPage.svelte';
  import TemplatesPage from './lib/pages/TemplatesPage.svelte';
  import SecurityPage from './lib/pages/SecurityPage.svelte';
  import CompliancePage from './lib/pages/CompliancePage.svelte';
  import SecretsPage from './lib/pages/SecretsPage.svelte';
  import HistoryPage from './lib/pages/HistoryPage.svelte';
  import UsersPage from './lib/pages/UsersPage.svelte';
  import ProfilePage from './lib/pages/ProfilePage.svelte';
  import SettingsPage from './lib/pages/SettingsPage.svelte';
  import type { AppInfo, DashboardLinks, GithubAlert, MeResponse } from './lib/types';

  type PageId =
    | 'apps'
    | 'inbox'
    | 'matrix'
    | 'templates'
    | 'security'
    | 'compliance'
    | 'secrets'
    | 'history'
    | 'users'
    | 'settings'
    | 'profile';

  const OTHER_DASHBOARDS: Array<[string, string, string]> = [
    ['headnode_url', 'Headnode', '/headnode-mark.svg'],
    ['infra_url', 'Infra-node', '/infra-node-sole.svg'],
    ['orchestra_url', 'Orchestra-node', '/orchestra-node-sole.svg'],
  ];

  let me = $state<MeResponse | null>(null);
  let authChecked = $state(false);
  let loginNotice = $state('');
  let alerts = $state<GithubAlert[]>([]);

  let currentPage = $state<PageId>('apps');
  let selectedAppId = $state<number | null>(null);
  let canvasMode = $state(false);
  let paletteOpen = $state(false);
  let drawerOpen = $state(false);
  let paletteApps = $state<AppInfo[]>([]);

  function parseRoute(): { page: PageId; appId: number | null; canvas: boolean } {
    const raw = window.location.hash.replace(/^#\/?/, '');
    if (raw) {
      const [id, arg, sub] = raw.split('/');
      if (id === 'apps' && arg && /^\d+$/.test(arg)) {
        return { page: 'apps', appId: Number(arg), canvas: sub === 'canvas' };
      }
      const valid: PageId[] = ['apps', 'inbox', 'matrix', 'templates', 'security', 'compliance', 'secrets', 'history', 'users', 'settings', 'profile'];
      if (valid.includes(id as PageId)) {
        return { page: id as PageId, appId: null, canvas: false };
      }
    }
    const path = window.location.pathname.replace(/^\/+/, '');
    if (path.startsWith('apps/')) {
      const [, arg, sub] = path.split('/');
      if (arg && /^\d+$/.test(arg)) return { page: 'apps', appId: Number(arg), canvas: sub === 'canvas' };
    }
    return { page: 'apps', appId: null, canvas: false };
  }

  function syncRouteFromWindow() {
    const parsed = parseRoute();
    currentPage = parsed.page;
    selectedAppId = parsed.appId;
    canvasMode = parsed.canvas;
  }

  function navigate(page: PageId, appId: number | null = null, canvas = false) {
    drawerOpen = false;
    currentPage = page;
    selectedAppId = appId;
    canvasMode = canvas;
    if (appId && canvas) {
      window.location.hash = `#/${page}/${appId}/canvas`;
    } else if (appId) {
      window.location.hash = `#/${page}/${appId}`;
    } else {
      window.location.hash = `#/${page}`;
    }
  }

  async function loadMe() {
    const r = await api<MeResponse>('GET', '/api/me');
    authChecked = true;
    if (!r.ok) {
      me = null;
      sseStore.disconnect();
      return;
    }
    me = r.data;
    sseStore.connect();
    const appsRes = await api<{ apps: AppInfo[] }>('GET', '/api/apps');
    if (appsRes.ok) {
      paletteApps = appsRes.data.apps || [];
    }
    if (r.data.role === 'admin') {
      const ar = await api<{ alerts: GithubAlert[] }>('GET', '/api/github/alerts');
      if (ar.ok) alerts = ar.data.alerts || [];
    } else {
      alerts = [];
    }
  }

  async function logout() {
    await api('POST', '/api/logout', {});
    sseStore.disconnect();
    me = null;
    drawerOpen = false;
    paletteApps = [];
    alerts = [];
    loginNotice = '';
    navigate('apps');
  }

  function handleLoggedOut(notice: string) {
    sseStore.disconnect();
    me = null;
    drawerOpen = false;
    paletteApps = [];
    alerts = [];
    loginNotice = notice;
    navigate('apps');
  }

  function updateLinks(links: DashboardLinks) {
    if (!me) return;
    me = { ...me, links };
  }

  $effect(() => {
    syncRouteFromWindow();
    const onHash = () => {
      drawerOpen = false;
      syncRouteFromWindow();
    };
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        if (me) paletteOpen = !paletteOpen;
      } else if (e.key === 'Escape' && drawerOpen) {
        drawerOpen = false;
      }
    };
    window.addEventListener('hashchange', onHash);
    window.addEventListener('keydown', onKey);
    void loadMe();
    return () => {
      window.removeEventListener('hashchange', onHash);
      window.removeEventListener('keydown', onKey);
      sseStore.disconnect();
    };
  });

  const isAdmin = $derived(me?.role === 'admin');
  const isCanvasRoute = $derived(currentPage === 'apps' && selectedAppId !== null && canvasMode);
  const knownSelectedApp = $derived(
    selectedAppId !== null ? (paletteApps.find((a) => a.id === selectedAppId) ?? null) : null,
  );
</script>

{#if !authChecked}
  <main class="main logged-out-main">
    <div class="content"><p class="sub">Loading workflow-node…</p></div>
  </main>
{:else if !me}
  <main class="main logged-out-main">
    <div class="content">
      <LoginPage
        initialNotice={loginNotice}
        onloggedin={() => {
          loginNotice = '';
          navigate('apps');
          void loadMe();
        }}
      />
    </div>
  </main>
{:else}
  <div class={isCanvasRoute ? 'app canvas-mode' : 'app'}>
    <header class="mobile-bar">
      <div class="mobile-bar-left">
        <button
          class="icon-button"
          type="button"
          aria-label="Toggle navigation"
          onclick={() => { drawerOpen = !drawerOpen; }}
        >
          <Menu size={18} />
        </button>
        <img class="nav-logo" src="/workflow-node-mark.svg" alt="" />
        <span>workflow-node</span>
      </div>
      <button
        class="btn btn-small"
        type="button"
        aria-label="Quick Jump"
        onclick={() => { paletteOpen = true; }}
      >
        <Search size={14} /> Jump
      </button>
    </header>

    {#if drawerOpen}
      <div
        class="sidebar-backdrop"
        role="presentation"
        onclick={() => { drawerOpen = false; }}
      ></div>
    {/if}

    <aside class={drawerOpen ? 'sidebar open' : 'sidebar'}>
      <div class="org">
        <img class="org-logo" src="/workflow-node-mark.svg" alt="" />
        <div class="org-text">
          <div>workflow-node</div>
          <div class="org-version sub">
            {me.server_version} · {formatUptime(me.server_started_at)}
          </div>
        </div>
      </div>

      <div class="sidebar-search-wrap">
        <button class="sidebar-search" type="button" onclick={() => { drawerOpen = false; paletteOpen = true; }}>
          <span class="sidebar-search-left">
            <Search size={14} /> Quick Jump
          </span>
          <kbd class="kbd-chip">Ctrl+K</kbd>
        </button>
      </div>

      <nav class="nav" aria-label="Primary navigation">
        <div class="nav-label">Operate</div>
        <button class={currentPage === 'apps' ? 'nav-btn active' : 'nav-btn'} type="button" onclick={() => navigate('apps')}>
          <LayoutGrid size={16} /> Apps
        </button>
        <button class={currentPage === 'inbox' ? 'nav-btn active' : 'nav-btn'} type="button" onclick={() => navigate('inbox')}>
          <AlertTriangle size={16} /> Failure Inbox
        </button>
        <button class={currentPage === 'matrix' ? 'nav-btn active' : 'nav-btn'} type="button" onclick={() => navigate('matrix')}>
          <GitBranch size={16} /> Env Matrix
        </button>

        <div class="nav-label">Govern</div>
        <button class={currentPage === 'security' ? 'nav-btn active' : 'nav-btn'} type="button" onclick={() => navigate('security')}>
          <Shield size={16} /> Security
        </button>
        <button class={currentPage === 'compliance' ? 'nav-btn active' : 'nav-btn'} type="button" onclick={() => navigate('compliance')}>
          <CheckSquare size={16} /> Compliance
        </button>
        <button class={currentPage === 'history' ? 'nav-btn active' : 'nav-btn'} type="button" onclick={() => navigate('history')}>
          <History size={16} /> History
        </button>

        {#if isAdmin}
          <div class="nav-label">Automate</div>
          <button class={currentPage === 'templates' ? 'nav-btn active' : 'nav-btn'} type="button" onclick={() => navigate('templates')}>
            <Layers size={16} /> Templates
          </button>
          <button class={currentPage === 'secrets' ? 'nav-btn active' : 'nav-btn'} type="button" onclick={() => navigate('secrets')}>
            <KeyRound size={16} /> Secrets
          </button>

          <div class="nav-label">Admin</div>
          <button class={currentPage === 'users' ? 'nav-btn active' : 'nav-btn'} type="button" onclick={() => navigate('users')}>
            <Users size={16} /> Users
          </button>
          <button class={currentPage === 'settings' ? 'nav-btn active' : 'nav-btn'} type="button" onclick={() => navigate('settings')}>
            <Settings size={16} /> Settings
          </button>
        {/if}

        {#if Object.values(me.links || {}).some((v) => safeDashboardUrl(v))}
          <div class="nav-label">Dashboards</div>
          {#each OTHER_DASHBOARDS as [key, label, iconPath]}
            {@const target = safeDashboardUrl(me.links?.[key])}
            {#if target}
              <a href={target} target="_blank" rel="noopener noreferrer">
                <img class="nav-logo" src={iconPath} alt="" /> {label}
              </a>
            {/if}
          {/each}
        {/if}
      </nav>

      <div class="sidebar-foot">
        <div class="sidebar-foot-row">
          <button
            class={currentPage === 'profile' ? 'nav-btn active' : 'nav-btn'}
            type="button"
            onclick={() => navigate('profile')}
            title="Profile & sessions"
          >
            <UserIcon size={16} />
            <span class="user-name">{me.username}</span>
            <span class="role-pill">{me.role}</span>
          </button>
          <button
            class="icon-button"
            type="button"
            aria-label="Log out"
            title="Log out"
            onclick={logout}
          >
            <LogOut size={16} />
          </button>
        </div>
      </div>
    </aside>

    <main class="main">
      <div class="content">
        {#if alerts.length > 0}
          <div class="banner">
            {#each alerts as al (al.login)}
              <div class="notice">
                <span>
                  GitHub token for <strong>{al.login}</strong> {al.expired ? 'expired' : 'expires soon'} ({al.expires}).
                </span>
                <button class="btn btn-small" type="button" onclick={() => navigate('settings')}>Settings</button>
              </div>
            {/each}
          </div>
        {/if}

        {#if currentPage === 'apps' && selectedAppId !== null && canvasMode}
          <WorkflowCanvasPage
            appId={selectedAppId}
            knownApp={knownSelectedApp}
            {isAdmin}
            userRole={me.role}
            onback={() => navigate('apps', selectedAppId, false)}
            ontogglesidebar={() => { drawerOpen = !drawerOpen; }}
          />
        {:else if currentPage === 'apps' && selectedAppId !== null}
          <AppDetailPage
            appId={selectedAppId}
            knownApp={knownSelectedApp}
            {isAdmin}
            onback={() => navigate('apps')}
            onopencanvas={() => navigate('apps', selectedAppId, true)}
          />
        {:else if currentPage === 'apps'}
          <OverviewPage
            {isAdmin}
            onopenapp={(id) => navigate('apps', id)}
            ongotosettings={() => navigate('settings')}
          />
        {:else if currentPage === 'inbox'}
          <InboxPage />
        {:else if currentPage === 'matrix'}
          <MatrixPage />
        {:else if currentPage === 'templates' && isAdmin}
          <TemplatesPage />
        {:else if currentPage === 'security'}
          <SecurityPage />
        {:else if currentPage === 'compliance'}
          <CompliancePage />
        {:else if currentPage === 'secrets' && isAdmin}
          <SecretsPage />
        {:else if currentPage === 'history'}
          <HistoryPage />
        {:else if currentPage === 'users' && isAdmin}
          <UsersPage meId={me.id} />
        {:else if currentPage === 'settings' && isAdmin}
          <SettingsPage links={me.links || {}} onlinksaved={updateLinks} />
        {:else if currentPage === 'profile'}
          <ProfilePage {me} onloggedout={handleLoggedOut} />
        {:else}
          <div class="empty">
            <h2>Admin access required</h2>
            <p class="sub">Your account does not have permission to view this section.</p>
            <button class="btn btn-primary" type="button" onclick={() => navigate('apps')}>Back to Apps</button>
          </div>
        {/if}
      </div>
    </main>
  </div>

  <CommandPalette
    open={paletteOpen}
    {isAdmin}
    apps={paletteApps}
    onclose={() => { paletteOpen = false; }}
    onselect={(t) => navigate(t.page, t.appId ?? null, Boolean(t.canvas))}
  />
{/if}
