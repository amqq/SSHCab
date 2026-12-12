<script lang="ts">
  import type { Snippet } from 'svelte';
  import Icon from './Icon.svelte';

  let {
    open = $bindable(false),
    title,
    size = 'md',
    busy = false,
    children,
    footer,
    onclose,
  }: {
    open?: boolean;
    title: string;
    size?: 'sm' | 'md' | 'lg';
    busy?: boolean;
    children: Snippet;
    footer?: Snippet;
    onclose?: () => void;
  } = $props();

  let dialog: HTMLDialogElement | undefined = $state();
  const titleId = $props.id(); // unique: several dialogs can be open at once

  $effect(() => {
    if (!dialog) return;
    if (open && !dialog.open) dialog.showModal();
    else if (!open && dialog.open) dialog.close();
  });

  function close() {
    if (busy) return;
    open = false;
  }
</script>

<dialog
  bind:this={dialog}
  class="modal modal-{size}"
  aria-labelledby={titleId}
  oncancel={(e) => {
    e.preventDefault();
    close();
  }}
  onclose={() => {
    open = false;
    onclose?.();
  }}
>
  {#if open}
    <header class="modal-header">
      <h2 id={titleId}>{title}</h2>
      <button class="icon-btn" type="button" onclick={close} disabled={busy} aria-label="Close">
        <Icon name="x" />
      </button>
    </header>
    <div class="modal-body">
      {@render children()}
    </div>
    {#if footer}
      <footer class="modal-footer">
        {@render footer()}
      </footer>
    {/if}
  {/if}
</dialog>
