<script lang="ts">
  import Dialog from './Dialog.svelte';
  import { api } from '../api';
  import type { AppInfo, ButtonView } from '../types';

  interface Props {
    app: AppInfo;
    button: ButtonView | null;
    onclose: () => void;
    onstarted: () => void;
  }

  let { app, button, onclose, onstarted }: Props = $props();

  let values = $state<Record<string, string>>({});
  let confirmText = $state('');
  let overrideReason = $state('');
  let gateProblems = $state<string[]>([]);
  let freezeBlocked = $state(false);
  let errorMsg = $state('');
  let busy = $state(false);

  $effect(() => {
    if (!button) return;
    const next: Record<string, string> = {};
    for (const inp of button.inputs) {
      if (inp.ask) next[inp.name] = '';
    }
    values = next;
    confirmText = '';
    overrideReason = '';
    gateProblems = [];
    freezeBlocked = false;
    errorMsg = '';
  });

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    if (!button) return;
    busy = true;
    errorMsg = '';
    const payload: Record<string, unknown> = {
      values,
      confirm: confirmText,
    };
    if (gateProblems.length > 0 && overrideReason.trim() !== '') {
      payload.override_reason = overrideReason;
    }
    const r = await api<{ error?: string; gate?: string[]; freeze?: boolean }>(
      'POST',
      `/api/buttons/${button.id}/run`,
      payload,
    );
    busy = false;
    if (r.status === 409 && Array.isArray(r.data.gate)) {
      gateProblems = r.data.gate;
      freezeBlocked = Boolean(r.data.freeze);
      errorMsg = r.data.error || 'Deployment guard refused this press.';
      return;
    }
    if (!r.ok) {
      errorMsg = r.error || 'Could not start workflow.';
      return;
    }
    onstarted();
    onclose();
  }
</script>

<Dialog
  open={button !== null}
  title={button ? `Run ${button.label}` : ''}
  wide={true}
  {onclose}
>
  {#if button}
    <form onsubmit={submit}>
      <dl class="facts">
        <dt>App</dt>
        <dd>{app.name} ({app.owner}/{app.repo})</dd>
        <dt>Workflow</dt>
        <dd class="mono">{button.workflow} @ {button.ref}</dd>
        {#if button.env_scope}
          <dt>Scope</dt>
          <dd><span class="pill">{button.env_scope}</span></dd>
        {/if}
      </dl>

      {#each button.inputs as inp}
        {#if inp.ask}
          <label class="field">
            <span>{inp.label || inp.name}</span>
            <input
              class="input"
              type="text"
              required
              bind:value={values[inp.name]}
              placeholder={inp.pattern || ''}
            />
            {#if inp.pattern}
              <span class="hint">Matches: {inp.pattern}</span>
            {/if}
          </label>
        {:else}
          <div class="field">
            <span class="sub">Fixed input {inp.name} = <span class="mono">{inp.value}</span></span>
          </div>
        {/if}
      {/each}

      {#if button.strong_confirm}
        <label class="field">
          <span>Type <span class="mono">{app.name}</span> to confirm</span>
          <input class="input" type="text" required bind:value={confirmText} />
        </label>
      {/if}

      {#if gateProblems.length > 0}
        <div class="gate-box">
          <strong class="danger">{freezeBlocked ? 'Global Deployment Freeze / Security Guard' : 'Security Gate Refused'}</strong>
          <ul class="gate-list">
            {#each gateProblems as p}
              <li>{p}</li>
            {/each}
          </ul>
          <label class="field">
            <span>Admin break-glass override reason (10–500 chars)</span>
            <textarea
              class="input"
              rows={2}
              bind:value={overrideReason}
              placeholder="Explain why this deploy must proceed..."
            ></textarea>
          </label>
        </div>
      {/if}

      {#if errorMsg}
        <div class="form-error" role="alert">{errorMsg}</div>
      {/if}

      <div class="dialog-actions">
        <button class="btn" type="button" onclick={onclose}>Cancel</button>
        <button
          class={button.strong_confirm || gateProblems.length > 0 ? 'btn btn-danger' : 'btn btn-primary'}
          type="submit"
          disabled={busy}
        >
          {busy ? 'Starting…' : gateProblems.length > 0 ? 'Override & Start' : 'Start workflow'}
        </button>
      </div>
    </form>
  {/if}
</Dialog>
