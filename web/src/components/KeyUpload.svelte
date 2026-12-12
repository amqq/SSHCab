<script lang="ts">
  import { readTextFile } from '../lib/format';
  import Icon from './Icon.svelte';

  // Reads a private key file as text. The key is sent to SSHCab as part of
  // the form and stored in the database (never on disk). OpenSSH, PEM and
  // PuTTY (.ppk) keys are accepted; SSHCab stores .ppk keys in OpenSSH format.
  let {
    id,
    value = $bindable(''),
    filename = $bindable(''),
    onerror,
  }: { id: string; value?: string; filename?: string; onerror?: (msg: string) => void } = $props();

  let input: HTMLInputElement | undefined = $state();

  async function pick(e: Event) {
    const f = (e.currentTarget as HTMLInputElement).files?.[0];
    if (!f) return;
    try {
      value = await readTextFile(f, 64 << 10);
      filename = f.name;
    } catch (err) {
      onerror?.(err instanceof Error ? err.message : 'Could not read the file');
    }
  }

  function clear() {
    value = '';
    filename = '';
    if (input) input.value = '';
  }
</script>

<div class="file-pick">
  <input bind:this={input} {id} type="file" class="visually-hidden" onchange={pick} />
  <button class="btn btn-sm" type="button" onclick={() => input?.click()}>
    <Icon name="upload" size={15} /> Choose key file
  </button>
  {#if filename}
    <span class="file-name">{filename}</span>
    <button class="icon-btn" type="button" aria-label="Remove selected key" onclick={clear}>
      <Icon name="x" size={14} />
    </button>
  {:else}
    <span class="muted">No file selected · OpenSSH, PEM or PuTTY .ppk</span>
  {/if}
</div>
