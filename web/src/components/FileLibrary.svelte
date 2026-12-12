<script lang="ts">
  import { onMount } from 'svelte';
  import { uploadFile } from '../lib/upload';
  import { api } from '../lib/api';
  import { formatBytes, formatDate } from '../lib/format';
  import { toasts } from '../lib/toast.svelte';
  import Icon from './Icon.svelte';
  import ConfirmDialog from './ConfirmDialog.svelte';
  import type { LibraryFile } from '../lib/api';

  // The file library: upload, select and delete files used by File Uploader
  // processes. Uploads are streamed to storage.files_dir on the SSHCab host.
  let {
    selectedId = $bindable(0),
    onselect,
  }: { selectedId?: number; onselect?: (f: LibraryFile) => void } = $props();

  let filesList = $state<LibraryFile[]>([]);
  let loading = $state(true);
  let uploading = $state<{ name: string; percent: number } | null>(null);
  let input: HTMLInputElement | undefined = $state();
  let deleting = $state<LibraryFile | null>(null);
  let deleteOpen = $state(false);

  async function load() {
    try {
      filesList = await api.get<LibraryFile[]>('/files');
    } catch (e) {
      toasts.error(e instanceof Error ? e.message : 'Could not load files');
    } finally {
      loading = false;
    }
  }
  onMount(load);

  async function upload(file: File) {
    uploading = { name: file.name, percent: 0 };
    const res = await uploadFile<LibraryFile>(`/api/files?name=${encodeURIComponent(file.name)}`, file, (p) => {
      if (uploading) uploading.percent = p;
    });
    uploading = null;
    if (res.body) {
      toasts.success(`${res.body.name} uploaded`);
      await load();
      select(res.body);
    } else {
      toasts.error(`Upload failed: ${res.error}`);
    }
  }

  function pick(e: Event) {
    const f = (e.currentTarget as HTMLInputElement).files?.[0];
    if (f) upload(f);
    if (input) input.value = '';
  }

  function select(f: LibraryFile) {
    selectedId = f.id;
    onselect?.(f);
  }

  async function remove() {
    if (!deleting) return;
    await api.del(`/files/${deleting.id}`);
    if (selectedId === deleting.id) selectedId = 0;
    toasts.success(`${deleting.name} deleted`);
    await load();
  }
</script>

<div class="library">
  <div class="library-head">
    <span class="muted">{filesList.length} {filesList.length === 1 ? 'file' : 'files'} in the library</span>
    <input bind:this={input} type="file" class="visually-hidden" onchange={pick} aria-label="Upload a file" />
    <button class="btn btn-sm" type="button" onclick={() => input?.click()} disabled={!!uploading}>
      <Icon name="upload" size={15} /> Upload file
    </button>
  </div>
  {#if uploading}
    <div class="upload-progress">
      <span>Uploading {uploading.name}… {uploading.percent}%</span>
      <div class="bar"><span class="bar-fill ok" style:width="{uploading.percent}%"></span></div>
    </div>
  {/if}
  {#if loading}
    <p class="muted">Loading…</p>
  {:else if filesList.length === 0}
    <p class="muted library-empty">No files yet. Upload a file from your computer.</p>
  {:else}
    <ul class="library-list" role="listbox" aria-label="Library files">
      {#each filesList as f (f.id)}
        <li role="option" aria-selected={selectedId === f.id} class:selected={selectedId === f.id}>
          <button type="button" class="library-item" onclick={() => select(f)}>
            <Icon name={selectedId === f.id ? 'check' : 'file'} size={16} />
            <span class="library-name">{f.name}</span>
            <span class="muted">{formatBytes(f.size)}</span>
            <span class="muted hide-sm">{formatDate(f.created_at)}</span>
          </button>
          <button class="icon-btn danger" type="button" aria-label="Delete {f.name}" onclick={() => { deleting = f; deleteOpen = true; }}>
            <Icon name="trash" size={15} />
          </button>
        </li>
      {/each}
    </ul>
  {/if}
</div>

<ConfirmDialog bind:open={deleteOpen} title="Delete file" confirmLabel="Delete" danger onconfirm={remove}>
  <p>Delete <strong>{deleting?.name}</strong> from the library? Process history keeps its name and checksum.</p>
</ConfirmDialog>
