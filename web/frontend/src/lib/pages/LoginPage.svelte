<script lang="ts">
  import { Lock, Copy, Check } from '@lucide/svelte';
  import { api } from '../api';

  interface Props {
    initialNotice?: string;
    onloggedin: () => void;
  }

  let { initialNotice = '', onloggedin }: Props = $props();

  let step = $state<'password' | 'otp' | 'enroll'>('password');
  let username = $state('');
  let password = $state('');
  let code = $state('');
  let enrollSecret = $state('');
  let enrollUri = $state('');
  let errorMsg = $state('');
  let busy = $state(false);
  let copied = $state(false);

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    busy = true;
    errorMsg = '';

    const payload: Record<string, string> = { username, password };
    if (step !== 'password') {
      payload.code = code.trim();
    }

    const r = await api<{
      totp_setup?: boolean;
      totp_required?: boolean;
      secret?: string;
      otpauth?: string;
      error?: string;
    }>('POST', '/api/login', payload);
    busy = false;

    if (!r.ok) {
      errorMsg = r.error || 'Login failed.';
      return;
    }

    if (r.data.totp_setup) {
      step = 'enroll';
      enrollSecret = r.data.secret || '';
      enrollUri = r.data.otpauth || '';
      code = '';
      return;
    }
    if (r.data.totp_required) {
      step = 'otp';
      code = '';
      return;
    }

    password = '';
    code = '';
    onloggedin();
  }

  function backToPassword() {
    step = 'password';
    code = '';
    enrollSecret = '';
    enrollUri = '';
    errorMsg = '';
  }

  async function copySecret() {
    if (!enrollSecret) return;
    try {
      await navigator.clipboard.writeText(enrollSecret);
      copied = true;
      setTimeout(() => {
        copied = false;
      }, 1500);
    } catch {
      copied = false;
    }
  }
</script>

<div class={step === 'enroll' ? 'login login-wide' : 'login'}>
  <div class="org">
    <img class="org-logo" src="/workflow-node-mark.svg" alt="" />
    <div class="org-text">
      <div>workflow-node</div>
      <div class="org-version sub">Sign in</div>
    </div>
  </div>

  {#if initialNotice}
    <div class="notice">{initialNotice}</div>
  {/if}

  <form onsubmit={submit}>
    {#if step === 'password'}
      <label class="field">
        <span>Username</span>
        <input
          class="input"
          type="text"
          autocomplete="username"
          autocapitalize="none"
          spellcheck="false"
          required
          bind:value={username}
        />
      </label>
      <label class="field">
        <span>Password</span>
        <input
          class="input"
          type="password"
          autocomplete="current-password"
          required
          bind:value={password}
        />
      </label>
    {:else if step === 'enroll'}
      <p class="sub">
        Two-factor authentication is required. Add this Base32 key to your authenticator app, then enter the 6-digit code.
      </p>
      <div class="code-block">
        <pre>{enrollSecret}</pre>
        <button class="btn btn-small" type="button" onclick={copySecret}>
          {#if copied}
            <Check size={14} /> Copied
          {:else}
            <Copy size={14} /> Copy key
          {/if}
        </button>
      </div>
      {#if enrollUri}
        <p class="sub mono">{enrollUri}</p>
      {/if}
      <label class="field">
        <span>6-digit verification code</span>
        <input
          class="input mono"
          type="text"
          inputmode="numeric"
          autocomplete="one-time-code"
          pattern={"[0-9]{6}"}
          maxlength={6}
          required
          bind:value={code}
        />
      </label>
    {:else}
      <p class="sub">Verifying login for <strong>{username}</strong>. Enter your 6-digit authenticator code.</p>
      <label class="field">
        <span><Lock size={14} /> One-time code</span>
        <input
          class="input mono"
          type="text"
          inputmode="numeric"
          autocomplete="one-time-code"
          pattern={"[0-9]{6}"}
          maxlength={6}
          required
          bind:value={code}
        />
      </label>
    {/if}

    {#if errorMsg}
      <div class="form-error" role="alert">{errorMsg}</div>
    {/if}

    <button class="btn btn-primary" type="submit" disabled={busy}>
      {busy ? 'Checking…' : step === 'password' ? 'Continue' : 'Sign in'}
    </button>

    {#if step !== 'password'}
      <div class="field">
        <button class="link-button" type="button" onclick={backToPassword}>Use another account</button>
      </div>
    {/if}
  </form>
</div>
