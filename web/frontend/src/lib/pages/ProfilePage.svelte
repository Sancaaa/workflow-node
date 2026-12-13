<script lang="ts">
  import { api, formatUnix } from '../api';
  import Dialog from '../components/Dialog.svelte';
  import type { MeResponse, SessionInfo } from '../types';

  interface Props {
    me: MeResponse;
    onloggedout: (notice: string) => void;
  }

  let { me, onloggedout }: Props = $props();

  let sessions = $state<SessionInfo[]>([]);
  let statusMsg = $state('');

  let pwOpen = $state(false);
  let curPw = $state('');
  let nextPw = $state('');
  let againPw = $state('');
  let pwErr = $state('');
  let pwBusy = $state(false);

  let totpOpen = $state(false);
  let totpPw = $state('');
  let totpCode = $state('');
  let totpErr = $state('');
  let totpBusy = $state(false);

  async function loadSessions() {
    const r = await api<{ sessions: SessionInfo[] }>('GET', '/api/me/sessions');
    if (r.ok) {
      sessions = r.data.sessions || [];
    }
  }

  $effect(() => {
    void loadSessions();
  });

  async function submitPassword(e: SubmitEvent) {
    e.preventDefault();
    pwErr = '';
    if (nextPw !== againPw) {
      pwErr = 'The two new passwords do not match.';
      return;
    }
    pwBusy = true;
    const r = await api('POST', '/api/me/password', { current: curPw, new: nextPw });
    pwBusy = false;
    if (!r.ok) {
      pwErr = r.error || 'Could not change password.';
      return;
    }
    curPw = '';
    nextPw = '';
    againPw = '';
    pwOpen = false;
    statusMsg = 'Password changed and other sessions signed out.';
    await loadSessions();
  }

  async function submitTotpReset(e: SubmitEvent) {
    e.preventDefault();
    totpErr = '';
    totpBusy = true;
    const r = await api('POST', '/api/me/totp/reset', { password: totpPw, code: totpCode });
    totpBusy = false;
    if (!r.ok) {
      totpErr = r.error || 'Could not reset authenticator.';
      return;
    }
    onloggedout('Your authenticator was reset. Log in again to enroll a new one.');
  }

  async function revokeOthers() {
    const r = await api<{ ended: number }>('POST', '/api/me/sessions/revoke-others', {});
    if (r.ok) {
      statusMsg = `Ended ${r.data.ended} other session(s).`;
      await loadSessions();
    }
  }
</script>

<header class="page-head">
  <div>
    <h1>Profile</h1>
  </div>
</header>

{#if statusMsg}
  <div class="notice">{statusMsg}</div>
{/if}

<dl class="facts">
  <dt>Username</dt>
  <dd class="name">{me.username}</dd>
  <dt>Role</dt>
  <dd>{me.role}</dd>
  <dt>Password</dt>
  <dd>
    <button class="btn btn-small" type="button" onclick={() => { pwErr = ''; pwOpen = true; }}>
      Change password…
    </button>
  </dd>
  <dt>Two-factor auth</dt>
  <dd>
    {me.totp_enabled ? 'Enabled (TOTP)' : 'Not set'}
    {#if me.totp_enabled}
      <button class="btn btn-small" type="button" onclick={() => { totpErr = ''; totpOpen = true; }}>
        Reset authenticator…
      </button>
    {/if}
  </dd>
</dl>

<div class="section-head">
  <div>
    <h2>Sessions</h2>
    <div class="sub">Active login sessions for your account.</div>
  </div>
  <button class="btn btn-small" type="button" onclick={revokeOthers}>Sign out other sessions</button>
</div>

{#if sessions.length === 0}
  <p class="sub">No active sessions.</p>
{:else}
  <table>
    <thead>
      <tr><th>Signed in</th><th>Last used</th><th>From</th><th>Browser</th></tr>
    </thead>
    <tbody>
      {#each sessions as s (s.id)}
        <tr>
          <td class="num">
            {formatUnix(s.created_at)}
            {#if s.current}<span class="tag">this one</span>{/if}
          </td>
          <td class="num">{formatUnix(s.last_used_at)}</td>
          <td>{s.ip}</td>
          <td class="wrap sub">{s.user_agent.slice(0, 80)}</td>
        </tr>
      {/each}
    </tbody>
  </table>
{/if}

<Dialog open={pwOpen} title="Change your password" onclose={() => { pwOpen = false; }}>
  <form onsubmit={submitPassword}>
    <label class="field">
      <span>Current password</span>
      <input class="input" type="password" required autocomplete="current-password" bind:value={curPw} />
    </label>
    <label class="field">
      <span>New password (at least 10 characters)</span>
      <input class="input" type="password" required minlength={10} autocomplete="new-password" bind:value={nextPw} />
    </label>
    <label class="field">
      <span>Repeat new password</span>
      <input class="input" type="password" required autocomplete="new-password" bind:value={againPw} />
    </label>
    {#if pwErr}<div class="form-error">{pwErr}</div>{/if}
    <div class="dialog-actions">
      <button class="btn" type="button" onclick={() => { pwOpen = false; }}>Cancel</button>
      <button class="btn btn-primary" type="submit" disabled={pwBusy}>Save password</button>
    </div>
  </form>
</Dialog>

<Dialog open={totpOpen} title="Reset your authenticator" onclose={() => { totpOpen = false; }}>
  <form onsubmit={submitTotpReset}>
    <p class="sub">This signs you out everywhere so you can enroll a new authenticator on your next login.</p>
    <label class="field">
      <span>Current password</span>
      <input class="input" type="password" required autocomplete="current-password" bind:value={totpPw} />
    </label>
    <label class="field">
      <span>Current 6-digit code</span>
      <input class="input mono" type="text" inputmode="numeric" pattern={"[0-9]{6}"} maxlength={6} required bind:value={totpCode} />
    </label>
    {#if totpErr}<div class="form-error">{totpErr}</div>{/if}
    <div class="dialog-actions">
      <button class="btn" type="button" onclick={() => { totpOpen = false; }}>Cancel</button>
      <button class="btn btn-danger" type="submit" disabled={totpBusy}>Reset authenticator</button>
    </div>
  </form>
</Dialog>
