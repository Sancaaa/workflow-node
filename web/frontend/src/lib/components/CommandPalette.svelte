<script lang="ts">
  import { Command } from '@lucide/svelte';
  import Dialog from './Dialog.svelte';
  import type { AppInfo } from '../types';

  export interface PaletteTarget {
    page:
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
    appId?: number | null;
    canvas?: boolean;
  }

  interface Props {
    open: boolean;
    isAdmin: boolean;
    apps: AppInfo[];
    onclose: () => void;
    onselect: (target: PaletteTarget) => void;
  }

  interface CommandItem {
    id: string;
    label: string;
    hint: string;
    target: PaletteTarget;
  }

  let { open, isAdmin, apps, onclose, onselect }: Props = $props();

  let query = $state('');
  let activeIndex = $state(0);
  let searchEl: HTMLInputElement | undefined = $state();

  $effect(() => {
    if (open) {
      query = '';
      activeIndex = 0;
      setTimeout(() => {
        searchEl?.focus();
      }, 0);
    }
  });

  const allItems = $derived.by(() => {
    const items: CommandItem[] = [
      { id: 'nav-apps', label: 'Apps Overview', hint: '#/apps', target: { page: 'apps' } },
      { id: 'nav-inbox', label: 'Failure Inbox & Logs', hint: '#/inbox', target: { page: 'inbox' } },
      { id: 'nav-matrix', label: 'Environment Matrix & Rollback', hint: '#/matrix', target: { page: 'matrix' } },
      { id: 'nav-security', label: 'Security Summaries', hint: '#/security', target: { page: 'security' } },
      { id: 'nav-compliance', label: 'Pipelines Compliance', hint: '#/compliance', target: { page: 'compliance' } },
      { id: 'nav-history', label: 'Audit History', hint: '#/history', target: { page: 'history' } },
      { id: 'nav-profile', label: 'My Profile & Sessions', hint: '#/profile', target: { page: 'profile' } },
    ];
    if (isAdmin) {
      items.push(
        { id: 'nav-templates', label: 'Workflow Templates & Bulk PR', hint: '#/templates', target: { page: 'templates' } },
        { id: 'nav-secrets', label: 'OpenBao Secrets Sync', hint: '#/secrets', target: { page: 'secrets' } },
        { id: 'nav-users', label: 'Users & Scoped RBAC', hint: '#/users', target: { page: 'users' } },
        { id: 'nav-settings', label: 'Settings & Config-as-Code', hint: '#/settings', target: { page: 'settings' } },
      );
    }
    for (const app of apps) {
      items.push({
        id: `app-${app.id}`,
        label: `App: ${app.name}`,
        hint: `${app.owner}/${app.repo}`,
        target: { page: 'apps', appId: app.id, canvas: false },
      });
      items.push({
        id: `canvas-${app.id}`,
        label: `Canvas: ${app.name}`,
        hint: `${app.owner}/${app.repo} workflow designer`,
        target: { page: 'apps', appId: app.id, canvas: true },
      });
    }
    return items;
  });

  const filtered = $derived.by(() => {
    const q = query.trim().toLowerCase();
    if (!q) return allItems.slice(0, 14);
    return allItems.filter(
      (item) => item.label.toLowerCase().includes(q) || item.hint.toLowerCase().includes(q),
    );
  });

  function choose(item: CommandItem) {
    onclose();
    onselect(item.target);
  }

  function handleKeydown(e: KeyboardEvent) {
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      if (filtered.length > 0) {
        activeIndex = (activeIndex + 1) % filtered.length;
      }
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      if (filtered.length > 0) {
        activeIndex = (activeIndex - 1 + filtered.length) % filtered.length;
      }
    } else if (e.key === 'Enter') {
      e.preventDefault();
      const target = filtered[activeIndex];
      if (target) choose(target);
    }
  }
</script>

<Dialog {open} title="Command Palette" onclose={onclose}>
  <div class="sub">
    <Command size={13} /> Jump to pages, apps, or workflow canvases (Esc to close)
  </div>
  <label class="field">
    <span>Search commands or repositories</span>
    <input
      bind:this={searchEl}
      class="input"
      type="text"
      bind:value={query}
      onkeydown={handleKeydown}
      oninput={() => { activeIndex = 0; }}
      placeholder="Type e.g. inbox, matrix, settings, api…"
    />
  </label>

  <div class="palette-list" role="listbox" aria-label="Command results">
    {#if filtered.length === 0}
      <p class="sub">No matching commands.</p>
    {:else}
      {#each filtered as item, idx (item.id)}
        <button
          type="button"
          class={idx === activeIndex ? 'palette-item active' : 'palette-item'}
          onclick={() => choose(item)}
        >
          <span class="name">{item.label}</span>
          <span class="sub mono">{item.hint}</span>
        </button>
      {/each}
    {/if}
  </div>
</Dialog>
