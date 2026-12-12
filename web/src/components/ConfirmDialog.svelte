<script lang="ts">
  import type { Snippet } from 'svelte';
  import Modal from './Modal.svelte';

  let {
    open = $bindable(false),
    title,
    confirmLabel = 'Confirm',
    danger = false,
    onconfirm,
    children,
  }: {
    open?: boolean;
    title: string;
    confirmLabel?: string;
    danger?: boolean;
    onconfirm: () => Promise<void> | void;
    children: Snippet;
  } = $props();

  let busy = $state(false);
  let error = $state('');

  async function confirm() {
    busy = true;
    error = '';
    try {
      await onconfirm();
      busy = false;
      open = false;
    } catch (e) {
      error = e instanceof Error ? e.message : String(e);
      busy = false;
    }
  }
</script>

<Modal bind:open {title} size="sm" {busy} onclose={() => (error = '')}>
  <div class="confirm-text">{@render children()}</div>
  {#if error}<p class="form-error" role="alert">{error}</p>{/if}
  {#snippet footer()}
    <button class="btn" type="button" onclick={() => (open = false)} disabled={busy}>Cancel</button>
    <button class="btn {danger ? 'btn-danger' : 'btn-primary'}" type="button" onclick={confirm} disabled={busy}>
      {#if busy}<span class="spinner" aria-hidden="true"></span> Working…{:else}{confirmLabel}{/if}
    </button>
  {/snippet}
</Modal>
