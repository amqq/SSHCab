<script lang="ts" module>
  export interface UseProcess {
    id: number;
    name: string;
    type: string;
    status: string;
    started_at: string;
    ended_at: string | null;
  }
  export interface FileUsage {
    running: UseProcess[];
    history: UseProcess[];
    templates: { id: number; name: string }[];
  }
</script>

<script lang="ts">
  import { api, type LibraryFile } from '../lib/api';
  import { link } from '../lib/router.svelte';
  import { formatDate } from '../lib/format';
  import { processName } from '../lib/stream';
  import Modal from './Modal.svelte';
  import StatusBadge from './StatusBadge.svelte';

  // Shows where a library file is used: running processes, process
  // history and templates.
  let { open = $bindable(false), file }: { open?: boolean; file: LibraryFile | null } = $props();

  let usage = $state<FileUsage | null>(null);
  let error = $state('');

  $effect(() => {
    if (!open || !file) return;
    const id = file.id;
    usage = null;
    error = '';
    api
      .get<FileUsage>(`/files/${id}/usage`)
      .then((u) => {
        if (open && file?.id === id) usage = u; // ignore answers for a file that is no longer shown
      })
      .catch((e) => {
        if (open && file?.id === id) error = e.message;
      });
  });

  let empty = $derived(!!usage && !usage.running.length && !usage.history.length && !usage.templates.length);
</script>

<Modal bind:open title="Where {file?.name ?? 'the file'} is used" size="md">
  {#if error}
    <p class="form-error">{error}</p>
  {:else if !usage}
    <p class="muted">Loading…</p>
  {:else if empty}
    <p class="muted">This file is not used by any process or template.</p>
  {:else}
    <section class="usage-section">
      <h3 class="small-title">Running processes ({usage.running.length})</h3>
      {#if usage.running.length}
        <ul class="usage-list">
          {#each usage.running as p (p.id)}
            <li>
              <a href="/processes/{p.id}" use:link onclick={() => (open = false)}>{processName(p)}</a>
              <StatusBadge status={p.status} />
              <span class="muted">started {formatDate(p.started_at)}</span>
            </li>
          {/each}
        </ul>
      {:else}<p class="muted">None</p>{/if}
    </section>
    <section class="usage-section">
      <h3 class="small-title">Templates ({usage.templates.length})</h3>
      {#if usage.templates.length}
        <ul class="usage-list">
          {#each usage.templates as t (t.id)}
            <li><a href="/templates/{t.id}" use:link onclick={() => (open = false)}>{t.name}</a></li>
          {/each}
        </ul>
      {:else}<p class="muted">None</p>{/if}
    </section>
    <section class="usage-section">
      <h3 class="small-title">Process history ({usage.history.length})</h3>
      {#if usage.history.length}
        <ul class="usage-list">
          {#each usage.history as p (p.id)}
            <li>
              <a href="/processes/{p.id}" use:link onclick={() => (open = false)}>{processName(p)}</a>
              <StatusBadge status={p.status} />
              <span class="muted">{formatDate(p.ended_at ?? p.started_at)}</span>
            </li>
          {/each}
        </ul>
      {:else}<p class="muted">None</p>{/if}
    </section>
  {/if}
  {#snippet footer()}
    <button class="btn" type="button" onclick={() => (open = false)}>Close</button>
  {/snippet}
</Modal>
