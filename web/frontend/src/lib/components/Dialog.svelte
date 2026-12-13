<script lang="ts">
  import type { Snippet } from 'svelte';

  interface Props {
    open: boolean;
    title: string;
    wide?: boolean;
    onclose: () => void;
    children: Snippet;
  }

  let { open, title, wide = false, onclose, children }: Props = $props();
  let dlg: HTMLDialogElement | undefined = $state();

  $effect(() => {
    if (!dlg) return;
    if (open && !dlg.open) {
      dlg.showModal();
    } else if (!open && dlg.open) {
      dlg.close();
    }
  });
</script>

<dialog
  bind:this={dlg}
  class={wide ? 'dialog dialog-wide' : 'dialog'}
  oncancel={(e) => {
    e.preventDefault();
    onclose();
  }}
>
  <h2 class="dialog-title">{title}</h2>
  {#if open}
    {@render children()}
  {/if}
</dialog>
