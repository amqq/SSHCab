<script lang="ts">
  import { onMount } from 'svelte';
  import { uploadFile } from '../lib/upload';
  import { api, type Backup, type LibraryFile } from '../lib/api';
  import { formatBytes, formatDate } from '../lib/format';
  import { toasts } from '../lib/toast.svelte';
  import { processName } from '../lib/stream';
  import Icon from '../components/Icon.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import Modal from '../components/Modal.svelte';
  import ConfirmDialog from '../components/ConfirmDialog.svelte';
  import FileUsageDialog, { type FileUsage } from '../components/FileUsageDialog.svelte';

  // The file library: files uploaded to the panel and used by File
  // Uploader processes and template upload steps, listed together with the
  // encrypted backups created in Settings.
  type Row = { kind: 'file'; key: string; name: string; size: number; date: string; file: LibraryFile } | {
    kind: 'backup';
    key: string;
    name: string;
    size: number;
    date: string;
    backup: Backup;
  };

  let files = $state<LibraryFile[]>([]);
  let backups = $state<Backup[]>([]);
  let loading = $state(true);
  let error = $state('');
  let query = $state('');
  let uploading = $state<{ name: string; percent: number } | null>(null);
  let input: HTMLInputElement | undefined = $state();

  let selected = $state<LibraryFile | null>(null);
  let usageOpen = $state(false);
  let deleteOpen = $state(false);
  let blockedOpen = $state(false);
  let checking = $state(0);
  let usage = $state<FileUsage | null>(null);

  let selectedBackup = $state<Backup | null>(null);
  let deleteBackupOpen = $state(false);

  let rows = $derived<Row[]>(
    [
      ...files.map((f): Row => ({ kind: 'file', key: `f${f.id}`, name: f.name, size: f.size, date: f.created_at, file: f })),
      ...backups.map((b): Row => ({ kind: 'backup', key: `b${b.name}`, name: b.name, size: b.size, date: b.created_at, backup: b })),
    ].sort((a, b) => b.date.localeCompare(a.date)),
  );
  let filtered = $derived(rows.filter((r) => !query.trim() || r.name.toLowerCase().includes(query.trim().toLowerCase())));
  let totalSize = $derived(rows.reduce((n, r) => n + r.size, 0));
  const plural = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;

  async function load() {
    try {
      [files, backups] = await Promise.all([api.get<LibraryFile[]>('/files'), api.get<Backup[]>('/backups')]);
      error = '';
    } catch (e) {
      error = e instanceof Error ? e.message : 'Could not load the library';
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
    if (res.status === 201) {
      toasts.success(`${res.body?.name ?? file.name} uploaded`);
      load();
    } else toasts.error(`Upload failed: ${res.error}`);
  }

  function pick(e: Event) {
    const f = (e.currentTarget as HTMLInputElement).files?.[0];
    if (f) upload(f);
    if (input) input.value = '';
  }

  function showUsage(f: LibraryFile) {
    selected = f;
    usageOpen = true;
  }

  // Check where the file is used before asking for confirmation.
  async function askDelete(f: LibraryFile) {
    selected = f;
    checking = f.id;
    try {
      usage = await api.get<FileUsage>(`/files/${f.id}/usage`);
      if (usage.running.length || usage.templates.length) blockedOpen = true;
      else deleteOpen = true;
    } catch (e) {
      toasts.error(e instanceof Error ? e.message : 'Could not check where the file is used');
    } finally {
      checking = 0;
    }
  }

  async function remove() {
    if (!selected) return;
    await api.del(`/files/${selected.id}`);
    toasts.success(`${selected.name} deleted`);
    await load();
  }

  function askDeleteBackup(b: Backup) {
    selectedBackup = b;
    deleteBackupOpen = true;
  }

  async function removeBackup() {
    if (!selectedBackup) return;
    await api.del(`/backups/${encodeURIComponent(selectedBackup.name)}`);
    toasts.success(`${selectedBackup.name} deleted`);
    await load();
  }
</script>

<div class="page-header">
  <div>
    <h1>Library</h1>
    <p class="muted">Files uploaded to SSHCab for File Uploader processes and template steps, and encrypted backups.</p>
  </div>
  <div class="actions">
    <input bind:this={input} type="file" class="visually-hidden" onchange={pick} aria-label="Upload a file" />
    <button class="btn btn-primary" type="button" onclick={() => input?.click()} disabled={!!uploading}><Icon name="upload" /> Upload file</button>
  </div>
</div>

{#if uploading}
  <div class="card upload-progress lib-progress">
    <span>Uploading {uploading.name}… {uploading.percent}%</span>
    <div class="bar"><span class="bar-fill ok" style:width="{uploading.percent}%"></span></div>
  </div>
{/if}

{#if error}
  <p class="form-error" role="alert">{error}</p>
{:else if loading}
  <div class="table-skeleton" aria-busy="true"></div>
{:else if rows.length === 0}
  <EmptyState icon="file" title="The library is empty">
    <p>Upload configuration files, archives or binaries once, then send them to any number of servers.</p>
    <button class="btn btn-primary" type="button" onclick={() => input?.click()}><Icon name="upload" /> Upload file</button>
  </EmptyState>
{:else}
  <div class="toolbar">
    <div class="picker-search-row lib-search">
      <Icon name="search" size={16} />
      <input type="search" bind:value={query} placeholder="Search the library" aria-label="Search the library" />
    </div>
    <span class="muted">
      {plural(files.length, 'file', 'files')}{backups.length ? ` · ${plural(backups.length, 'backup', 'backups')}` : ''} · {formatBytes(totalSize)}
    </span>
  </div>
  <div class="table-wrap">
    <table class="table">
      <thead>
        <tr>
          <th class="col-num">#</th>
          <th>File name</th>
          <th>Size</th>
          <th class="hide-sm">Date</th>
          <th class="col-actions"><span class="visually-hidden">Actions</span></th>
        </tr>
      </thead>
      <tbody>
        {#each filtered as r, i (r.key)}
          <tr>
            <td class="col-num muted">{i + 1}</td>
            {#if r.kind === 'file'}
              {@const f = r.file}
              <td>
                <div class="cell-main lib-name">{f.name}</div>
                {#if f.missing}
                  <div class="lib-tags">
                    <span class="badge badge-bad" title="The contents are not on disk, for example after restoring a backup made without files. Upload the file again.">Missing</span>
                  </div>
                {:else}
                  <div class="cell-sub hide-sm" title="SHA-256">{f.sha256.slice(0, 16)}…</div>
                {/if}
              </td>
              <td>{formatBytes(f.size)}</td>
              <td class="hide-sm">{formatDate(f.created_at)}</td>
              <td class="col-actions">
                <div class="row-actions">
                  {#if f.missing}
                    <span class="icon-btn" aria-disabled="true" title="Not on disk"><Icon name="download" size={16} /></span>
                  {:else}
                    <a class="icon-btn" href="/api/files/{f.id}/download" download={f.name} title="Download" aria-label="Download {f.name}"><Icon name="download" size={16} /></a>
                  {/if}
                  <button class="icon-btn" type="button" title="Where used" aria-label="Where {f.name} is used" onclick={() => showUsage(f)}><Icon name="link2" size={16} /></button>
                  <button class="icon-btn danger" type="button" title="Delete" aria-label="Delete {f.name}" disabled={checking === f.id} onclick={() => askDelete(f)}><Icon name="trash" size={16} /></button>
                </div>
              </td>
            {:else}
              {@const b = r.backup}
              <td>
                <div class="cell-main lib-name">{b.name}</div>
                <div class="lib-tags">
                  <span class="badge badge-info"><Icon name="lock" size={12} /> Encrypted backup</span>
                  <span class="badge">{b.includes_files ? `Database + ${plural(b.files, 'file', 'files')}` : 'Database only'}</span>
                </div>
              </td>
              <td>{formatBytes(b.size)}</td>
              <td class="hide-sm">{formatDate(b.created_at)}</td>
              <td class="col-actions">
                <div class="row-actions">
                  <a class="icon-btn" href="/api/backups/{encodeURIComponent(b.name)}/download" download={b.name} title="Download" aria-label="Download {b.name}"><Icon name="download" size={16} /></a>
                  <button class="icon-btn danger" type="button" title="Delete" aria-label="Delete {b.name}" onclick={() => askDeleteBackup(b)}><Icon name="trash" size={16} /></button>
                </div>
              </td>
            {/if}
          </tr>
        {:else}
          <tr><td colspan="5" class="muted">Nothing matches “{query}”.</td></tr>
        {/each}
      </tbody>
    </table>
  </div>
{/if}

<FileUsageDialog bind:open={usageOpen} file={selected} />

<ConfirmDialog bind:open={deleteOpen} title="Delete file" confirmLabel="Delete" danger onconfirm={remove}>
  <p>
    Delete <strong>{selected?.name}</strong> from the library?
    {#if usage?.history.length}
      It was used by {usage.history.length} finished {usage.history.length === 1 ? 'process' : 'processes'}; their history keeps the file's name and checksum.
    {/if}
  </p>
</ConfirmDialog>

<ConfirmDialog bind:open={deleteBackupOpen} title="Delete backup" confirmLabel="Delete" danger onconfirm={removeBackup}>
  <p>Delete the backup <strong>{selectedBackup?.name}</strong>? Copies you already downloaded are not affected.</p>
</ConfirmDialog>

<Modal bind:open={blockedOpen} title="This file is in use" size="sm">
  <p><strong>{selected?.name}</strong> cannot be deleted yet:</p>
  {#if usage?.running.length}
    <p>It is being uploaded by running {usage.running.length === 1 ? 'process' : 'processes'}
      <strong>{usage.running.map((p) => processName(p)).join(', ')}</strong>. Try again when {usage.running.length === 1 ? 'it finishes' : 'they finish'}.</p>
  {/if}
  {#if usage?.templates.length}
    <p>It is used by the {usage.templates.length === 1 ? 'template' : 'templates'} <strong>{usage.templates.map((t) => t.name).join(', ')}</strong>. Remove it from {usage.templates.length === 1 ? 'that template' : 'those templates'} first.</p>
  {/if}
  {#snippet footer()}
    <button class="btn" type="button" onclick={() => (blockedOpen = false)}>Close</button>
  {/snippet}
</Modal>
