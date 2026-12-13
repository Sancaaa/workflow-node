<script lang="ts">
  import { Plus, Shield, Trash2 } from '@lucide/svelte';
  import { api, formatUnix } from '../api';
  import Dialog from '../components/Dialog.svelte';
  import type { AppInfo, RBACResponse, User, UserAppRole } from '../types';

  interface Props {
    meId: number;
  }

  let { meId }: Props = $props();

  let users = $state<User[]>([]);
  let roles = $state<UserAppRole[]>([]);
  let scopedUserIds = $state<number[]>([]);
  let apps = $state<AppInfo[]>([]);
  let loading = $state(true);
  let errorMsg = $state('');

  // Create user modal
  let createOpen = $state(false);
  let newUsername = $state('');
  let newPassword = $state('');
  let newRole = $state<'viewer' | 'operator' | 'admin'>('viewer');
  let modalError = $state('');
  let busy = $state(false);

  // Scoped grant form
  let grantUserId = $state<number>(0);
  let grantAppId = $state<number>(0);
  let grantScope = $state<'all' | 'staging' | 'production'>('staging');
  let grantRole = $state<'viewer' | 'operator' | 'maintainer'>('operator');
  let grantMsg = $state('');
  let grantErr = $state('');

  async function load() {
    const [uRes, rRes] = await Promise.all([
      api<{ users: User[] }>('GET', '/api/users'),
      api<RBACResponse>('GET', '/api/rbac'),
    ]);
    loading = false;
    if (!uRes.ok) {
      errorMsg = uRes.error || 'Could not load users.';
      return;
    }
    users = uRes.data.users || [];
    if (rRes.ok) {
      roles = rRes.data.roles || [];
      scopedUserIds = rRes.data.scoped_users || [];
      apps = rRes.data.apps || [];
      if (!grantUserId && users.length > 0) {
        const nonAdmin = users.find((u) => u.role !== 'admin') || users[0];
        grantUserId = nonAdmin.id;
      }
      if (!grantAppId && apps.length > 0) {
        grantAppId = apps[0].id;
      }
    }
  }

  $effect(() => {
    void load();
  });

  async function createUser(e: SubmitEvent) {
    e.preventDefault();
    busy = true;
    modalError = '';
    const r = await api('POST', '/api/users', {
      username: newUsername,
      password: newPassword,
      role: newRole,
    });
    busy = false;
    if (!r.ok) {
      modalError = r.error || 'Could not create user.';
      return;
    }
    newUsername = '';
    newPassword = '';
    createOpen = false;
    await load();
  }

  async function changeRole(u: User, role: string) {
    const r = await api('POST', `/api/users/${u.id}/role`, { role });
    if (!r.ok) {
      errorMsg = r.error || 'Could not change role.';
      return;
    }
    await load();
  }

  async function toggleDisable(u: User) {
    const action = u.disabled ? 'enable' : 'disable';
    const r = await api('POST', `/api/users/${u.id}/${action}`, {});
    if (!r.ok) {
      errorMsg = r.error || 'Could not update user state.';
      return;
    }
    await load();
  }

  async function resetTotp(u: User) {
    const r = await api('POST', `/api/users/${u.id}/totp-reset`, {});
    if (!r.ok) {
      errorMsg = r.error || 'Could not reset TOTP.';
      return;
    }
    await load();
  }

  async function saveGrant(e: SubmitEvent) {
    e.preventDefault();
    grantErr = '';
    grantMsg = '';
    const r = await api('POST', '/api/rbac/roles', {
      user_id: Number(grantUserId),
      app_id: Number(grantAppId),
      env_scope: grantScope,
      role: grantRole,
    });
    if (!r.ok) {
      grantErr = r.error || 'Could not grant role.';
      return;
    }
    grantMsg = 'Saved.';
    await load();
  }

  async function removeGrant(id: number) {
    const r = await api('POST', `/api/rbac/roles/${id}/delete`, {});
    if (!r.ok) {
      grantErr = r.error || 'Could not remove grant.';
      return;
    }
    await load();
  }

  async function restoreGlobal(userId: number) {
    const r = await api('POST', `/api/rbac/users/${userId}/reset-global`, {});
    if (!r.ok) {
      grantErr = r.error || 'Could not restore global role.';
      return;
    }
    await load();
  }
</script>

<header class="page-head">
  <div>
    <h1>Users</h1>
    <p class="desc">Manage local accounts, TOTP enrollment, and per-app / per-environment RBAC grants.</p>
  </div>
  <div class="page-actions">
    <button class="btn btn-primary" type="button" onclick={() => { modalError = ''; createOpen = true; }}>
      <Plus size={14} /> Add user
    </button>
  </div>
</header>

{#if errorMsg}
  <div class="notice">{errorMsg}</div>
{/if}

{#if loading}
  <p class="sub">Loading users…</p>
{:else}
  <table>
    <thead>
      <tr><th>Username</th><th>Global role</th><th>Scope mode</th><th>TOTP</th><th>Status</th><th>Created</th><th class="col-act"></th></tr>
    </thead>
    <tbody>
      {#each users as u (u.id)}
        {@const isScoped = scopedUserIds.includes(u.id)}
        <tr>
          <td class="name">{u.username}</td>
          <td>
            {#if u.id === meId}
              {u.role}
            {:else}
              <select
                class="input input-small"
                value={u.role}
                onchange={(e) => changeRole(u, (e.currentTarget as HTMLSelectElement).value)}
              >
                <option value="viewer">viewer</option>
                <option value="operator">operator</option>
                <option value="admin">admin</option>
              </select>
            {/if}
          </td>
          <td>
            {#if u.role === 'admin'}
              <span class="sub">Full admin</span>
            {:else if isScoped}
              <span class="tag">Per-app</span>
              <button class="link-button" type="button" onclick={() => restoreGlobal(u.id)}>Reset global</button>
            {:else}
              <span class="sub">Global ({u.role})</span>
            {/if}
          </td>
          <td>{u.totp_enabled ? 'Enrolled' : 'Pending'}</td>
          <td>{u.disabled ? 'Disabled' : 'Active'}</td>
          <td class="num sub">{formatUnix(u.created_at)}</td>
          <td class="col-act">
            {#if u.id !== meId}
              <button class="btn btn-small" type="button" onclick={() => resetTotp(u)}>Reset TOTP</button>
              <button class="btn btn-small btn-danger-text" type="button" onclick={() => toggleDisable(u)}>
                {u.disabled ? 'Enable' : 'Disable'}
              </button>
            {/if}
          </td>
        </tr>
      {/each}
    </tbody>
  </table>

  <section>
    <div class="section-head">
      <div>
        <h2><Shield size={16} /> Scoped App & Environment RBAC</h2>
        <div class="sub">
          Granting at least one app role puts a non-admin user into strict scoped mode: all ungranted apps and environments return 403.
        </div>
      </div>
    </div>

    {#if apps.length > 0 && users.length > 0}
      <form class="inline-form" onsubmit={saveGrant}>
        <label class="field">
          <span>User</span>
          <select class="input input-small" bind:value={grantUserId}>
            {#each users.filter((x) => x.role !== 'admin') as u}
              <option value={u.id}>{u.username} ({u.role})</option>
            {/each}
          </select>
        </label>
        <label class="field">
          <span>App</span>
          <select class="input input-small" bind:value={grantAppId}>
            {#each apps as a}
              <option value={a.id}>{a.name} ({a.owner}/{a.repo})</option>
            {/each}
          </select>
        </label>
        <label class="field">
          <span>Environment scope</span>
          <select class="input input-small" bind:value={grantScope}>
            <option value="all">all</option>
            <option value="staging">staging</option>
            <option value="production">production</option>
          </select>
        </label>
        <label class="field">
          <span>App role</span>
          <select class="input input-small" bind:value={grantRole}>
            <option value="viewer">viewer</option>
            <option value="operator">operator</option>
            <option value="maintainer">maintainer</option>
          </select>
        </label>
        <button class="btn btn-primary btn-small" type="submit">Grant / Update</button>
      </form>
      {#if grantErr}<div class="form-error">{grantErr}</div>{/if}
      {#if grantMsg}<div class="st-ok">{grantMsg}</div>{/if}
    {/if}

    {#if roles.length === 0}
      <p class="sub">No explicit per-app grants yet.</p>
    {:else}
      <table>
        <thead>
          <tr><th>User</th><th>App</th><th>Scope</th><th>Role</th><th>Granted</th><th class="col-act"></th></tr>
        </thead>
        <tbody>
          {#each roles as r (r.id)}
            <tr>
              <td class="name">{r.username || `#${r.user_id}`}</td>
              <td>{r.app_name || `#${r.app_id}`}</td>
              <td><span class="pill">{r.env_scope}</span></td>
              <td>{r.role}</td>
              <td class="num sub">{formatUnix(r.created_at)}</td>
              <td class="col-act">
                <button class="btn btn-small btn-danger-text" type="button" onclick={() => removeGrant(r.id)}>
                  <Trash2 size={12} /> Remove
                </button>
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    {/if}
  </section>
{/if}

<Dialog open={createOpen} title="Add a user" onclose={() => { createOpen = false; }}>
  <form onsubmit={createUser}>
    <label class="field">
      <span>Username</span>
      <input class="input" type="text" required autocapitalize="none" spellcheck="false" bind:value={newUsername} />
    </label>
    <label class="field">
      <span>Initial password (10–72 characters)</span>
      <input class="input" type="password" required minlength={10} maxlength={72} bind:value={newPassword} />
    </label>
    <label class="field">
      <span>Global role</span>
      <select class="input" bind:value={newRole}>
        <option value="viewer">viewer</option>
        <option value="operator">operator</option>
        <option value="admin">admin</option>
      </select>
    </label>
    {#if modalError}<div class="form-error">{modalError}</div>{/if}
    <div class="dialog-actions">
      <button class="btn" type="button" onclick={() => { createOpen = false; }}>Cancel</button>
      <button class="btn btn-primary" type="submit" disabled={busy}>Create user</button>
    </div>
  </form>
</Dialog>
