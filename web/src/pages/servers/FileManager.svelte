<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { uploadFile } from '../../lib/upload';
  import { api, ApiError } from '../../lib/api';
  import { router } from '../../lib/router.svelte';
  import { formatBytes, formatDate } from '../../lib/format';
  import { toasts } from '../../lib/toast.svelte';
  import Icon from '../../components/Icon.svelte';
  import Modal from '../../components/Modal.svelte';
  import ConfirmDialog from '../../components/ConfirmDialog.svelte';

  // Browse the server over SFTP: upload, download, new folder, rename and
  // delete. Uploads go straight to the server; they are not added to the
  // Library.
  let { serverId }: { serverId: number } = $props();

  interface Entry {
    name: string;
    path: string;
    type: 'dir' | 'file' | 'link' | 'other';
    link_dir?: boolean;
    size: number;
    mode: string;
    modified: string;
  }

  let path = $state('');
  let home = $state('');
  let entries = $state<Entry[]>([]);
  let loading = $state(true);
  let error = $state('');
  let pathInput = $state('');
  let dragOver = $state(false);

  let uploads = $state<{ name: string; percent: number; status: 'waiting' | 'uploading' | 'done' | 'failed' | 'skipped'; error?: string }[]>([]);
  let uploadBusy = $state(false);
  let fileInput: HTMLInputElement | undefined = $state();

  let replaceOpen = $state(false);
  let replaceName = $state('');
  let replaceResolve: ((v: 'replace' | 'skip') => void) | null = null;

  let mkdirOpen = $state(false);
  let renameOpen = $state(false);
  let deleteOpen = $state(false);
  let nameInput = $state('');
  let nameError = $state('');
  let target = $state<Entry | null>(null);
  let busy = $state(false);

  let crumbs = $derived.by(() => {
    const parts = path.split('/').filter(Boolean);
    return [{ label: '/', path: '/' }, ...parts.map((p, i) => ({ label: p, path: '/' + parts.slice(0, i + 1).join('/') }))];
  });

  // Only the newest listing is shown, and nothing happens after the tab
  // was left (a slow listing or upload would otherwise change the URL).
  let seq = 0;
  let alive = true;
  onDestroy(() => (alive = false));

  async function open(p: string) {
    const mine = ++seq;
    loading = true;
    error = '';
    try {
      const res = await api.get<{ path: string; home: string; entries: Entry[] }>(
        `/servers/${serverId}/fs/list?path=${encodeURIComponent(p)}`,
      );
      if (!alive || mine !== seq) return;
      path = res.path;
      home = res.home;
      entries = res.entries;
      pathInput = res.path;
      if (router.path === `/servers/${serverId}` && router.query('tab') === 'files') {
        router.navigate(`/servers/${serverId}?tab=files&path=${encodeURIComponent(res.path)}`, true);
      }
    } catch (e) {
      if (!alive || mine !== seq) return;
      error = e instanceof Error ? e.message : 'Could not open the folder';
      pathInput = path || p;
    } finally {
      if (mine === seq) loading = false;
    }
  }

  onMount(() => {
    open(router.query('path') ?? '');
  });

  function up() {
    if (path && path !== '/') open(path.replace(/\/[^/]+$/, '') || '/');
  }

  function activate(e: Entry) {
    if (loading) return; // a folder is already opening
    if (e.type === 'dir' || e.link_dir) open(e.path);
  }

  function rowKey(ev: KeyboardEvent, e: Entry) {
    if (ev.key === 'Enter') activate(e);
  }

  function downloadUrl(e: Entry) {
    return `/api/servers/${serverId}/fs/download?path=${encodeURIComponent(e.path)}`;
  }

  // ---- uploads --------------------------------------------------------------

  function send(file: File, dir: string, overwrite: boolean, i: number) {
    const q = new URLSearchParams({ dir, name: file.name, overwrite: overwrite ? '1' : '0' });
    return uploadFile(`/api/servers/${serverId}/fs/upload?${q}`, file, (p) => (uploads[i].percent = p));
  }

  function askReplace(name: string): Promise<'replace' | 'skip'> {
    replaceName = name;
    replaceOpen = true;
    return new Promise((r) => (replaceResolve = r));
  }

  function answerReplace(v: 'replace' | 'skip') {
    replaceOpen = false;
    replaceResolve?.(v);
    replaceResolve = null;
  }

  async function uploadFiles(list: FileList | File[]) {
    const files = [...list];
    if (!files.length || uploadBusy) return;
    const dir = path;
    uploadBusy = true;
    uploads = files.map((f) => ({ name: f.name, percent: 0, status: 'waiting' as const }));
    let ok = 0;
    for (let i = 0; i < files.length; i++) {
      uploads[i].status = 'uploading';
      let res = await send(files[i], dir, false, i);
      if (res.status === 409) {
        if ((await askReplace(files[i].name)) === 'skip') {
          uploads[i].status = 'skipped';
          continue;
        }
        uploads[i].percent = 0;
        res = await send(files[i], dir, true, i);
      }
      if (res.status === 201) {
        uploads[i].status = 'done';
        uploads[i].percent = 100;
        ok++;
      } else {
        uploads[i].status = 'failed';
        uploads[i].error = res.error ?? `failed (${res.status})`;
      }
    }
    uploadBusy = false;
    if (ok) toasts.success(`${ok} ${ok === 1 ? 'file' : 'files'} uploaded to ${dir}`);
    if (uploads.every((u) => u.status === 'done')) setTimeout(() => (uploads = uploadBusy ? uploads : []), 3000);
    if (alive && path === dir) open(dir);
  }

  function pick(e: Event) {
    const input = e.currentTarget as HTMLInputElement;
    if (input.files) uploadFiles(input.files);
    input.value = '';
  }

  function drop(e: DragEvent) {
    e.preventDefault();
    dragOver = false;
    if (e.dataTransfer?.files.length) uploadFiles(e.dataTransfer.files);
  }

  // ---- folder, rename, delete -------------------------------------------------

  function validName(n: string): string {
    const v = n.trim();
    if (!v || v === '.' || v === '..') return 'Enter a name';
    if (v.includes('/')) return 'The name cannot contain /';
    return '';
  }

  async function act(fn: () => Promise<unknown>, done: string) {
    busy = true;
    nameError = '';
    try {
      await fn();
      toasts.success(done);
      mkdirOpen = renameOpen = false;
      await open(path);
    } catch (e) {
      nameError = e instanceof ApiError ? e.message : 'Something went wrong';
    } finally {
      busy = false;
    }
  }

  function join(name: string) {
    return (path === '/' ? '' : path) + '/' + name.trim();
  }

  function mkdir(e: SubmitEvent) {
    e.preventDefault();
    nameError = validName(nameInput);
    if (nameError) return;
    act(() => api.post(`/servers/${serverId}/fs/mkdir`, { path: join(nameInput) }), `Folder ${nameInput.trim()} created`);
  }

  function rename(e: SubmitEvent) {
    e.preventDefault();
    if (!target) return;
    nameError = validName(nameInput);
    if (nameError) return;
    const t = target;
    act(() => api.post(`/servers/${serverId}/fs/rename`, { from: t.path, to: join(nameInput) }), `Renamed to ${nameInput.trim()}`);
  }

  async function remove() {
    if (!target) return;
    await api.post(`/servers/${serverId}/fs/delete`, { path: target.path });
    toasts.success(`${target.name} deleted`);
    await open(path);
  }
</script>

<div class="fm">
  <div class="fm-bar">
    <button class="icon-btn" type="button" title="Up one folder" aria-label="Up one folder" onclick={up} disabled={!path || path === '/'}><Icon name="up" /></button>
    <button class="icon-btn" type="button" title="Home folder" aria-label="Home folder" onclick={() => open('')}><Icon name="server" /></button>
    <form
      class="fm-path"
      onsubmit={(e) => {
        e.preventDefault();
        open(pathInput);
      }}
    >
      <input bind:value={pathInput} aria-label="Path" spellcheck="false" class="code" placeholder="/path/to/folder or ~" />
    </form>
    <button class="icon-btn" class:spinning={loading} type="button" title="Refresh" aria-label="Refresh" onclick={() => open(path)} disabled={loading}><Icon name="refresh" /></button>
    <input bind:this={fileInput} type="file" multiple class="visually-hidden" onchange={pick} aria-label="Upload files" />
    <button class="btn btn-sm" type="button" onclick={() => { nameInput = ''; nameError = ''; mkdirOpen = true; }} disabled={!path}><Icon name="folder" size={15} /> New folder</button>
    <button class="btn btn-sm btn-primary" type="button" onclick={() => fileInput?.click()} disabled={!path || uploadBusy}><Icon name="upload" size={15} /> Upload</button>
  </div>

  <nav class="fm-crumbs" aria-label="Folder path">
    {#each crumbs as c, i}
      {#if i > 1}<span class="muted">/</span>{/if}
      <button type="button" class="fm-crumb" onclick={() => open(c.path)} aria-current={c.path === path ? 'location' : undefined}>{c.label}</button>
    {/each}
    {#if home && path !== home}<button type="button" class="fm-crumb muted" onclick={() => open(home)}>· home</button>{/if}
  </nav>

  {#if uploads.length}
    <div class="fm-uploads">
      {#each uploads as u}
        <div class="fm-upload status-{u.status}">
          <span class="fm-upload-name">{u.name}</span>
          {#if u.status === 'uploading'}
            <div class="bar"><span class="bar-fill ok" style:width="{u.percent}%"></span></div>
            <span class="muted">{u.percent}%</span>
          {:else if u.status === 'failed'}
            <span class="bad-text">{u.error}</span>
          {:else}
            <span class="muted">{u.status === 'done' ? 'Uploaded' : u.status === 'skipped' ? 'Skipped' : 'Waiting'}</span>
          {/if}
        </div>
      {/each}
    </div>
  {/if}

  <div
    class="table-wrap fm-list"
    class:drag={dragOver}
    class:fm-loading={loading && entries.length > 0}
    aria-busy={loading}
    role="region"
    aria-label="Folder contents. Drop files here to upload them."
    ondragover={(e) => { e.preventDefault(); dragOver = true; }}
    ondragleave={() => (dragOver = false)}
    ondrop={drop}
  >
    {#if loading && entries.length}<div class="fm-progress" aria-hidden="true"><span></span></div>{/if}
    {#if error}
      <p class="form-error fm-error">{error}</p>
    {:else if loading && !entries.length}
      <div class="table-skeleton" aria-busy="true"></div>
    {:else}
      <table class="table table-clickable">
        <thead>
          <tr>
            <th>Name</th>
            <th class="col-size">Size</th>
            <th class="hide-sm">Modified</th>
            <th class="hide-md">Permissions</th>
            <th class="col-actions"><span class="visually-hidden">Actions</span></th>
          </tr>
        </thead>
        <tbody>
          {#each entries as e (e.path)}
            <tr tabindex="0" onclick={() => activate(e)} onkeydown={(ev) => rowKey(ev, e)} class:fm-dir={e.type === 'dir' || e.link_dir}>
              <td>
                <span class="fm-name">
                  <Icon name={e.type === 'dir' || e.link_dir ? 'folder' : e.type === 'link' ? 'link2' : 'file'} size={16} />
                  <span>{e.name}</span>
                </span>
              </td>
              <td class="col-size">{e.type === 'dir' ? '—' : formatBytes(e.size)}</td>
              <td class="hide-sm">{formatDate(e.modified)}</td>
              <td class="hide-md"><code>{e.mode}</code></td>
              <td class="col-actions">
                <div class="row-actions">
                  {#if e.type === 'file' || (e.type === 'link' && !e.link_dir)}
                    <a class="icon-btn" href={downloadUrl(e)} download={e.name} title="Download" aria-label="Download {e.name}" onclick={(ev) => ev.stopPropagation()}><Icon name="download" size={16} /></a>
                  {/if}
                  <button class="icon-btn" type="button" title="Rename" aria-label="Rename {e.name}" onclick={(ev) => { ev.stopPropagation(); target = e; nameInput = e.name; nameError = ''; renameOpen = true; }}><Icon name="edit" size={16} /></button>
                  <button class="icon-btn danger" type="button" title="Delete" aria-label="Delete {e.name}" onclick={(ev) => { ev.stopPropagation(); target = e; deleteOpen = true; }}><Icon name="trash" size={16} /></button>
                </div>
              </td>
            </tr>
          {:else}
            <tr><td colspan="5" class="muted fm-empty">This folder is empty. Drop files here or use Upload.</td></tr>
          {/each}
        </tbody>
      </table>
    {/if}
  </div>
  <p class="field-hint">Uploads go directly to the server; they are not added to the Library. Files are transferred over SFTP with the server's SSH user.</p>
</div>

<Modal bind:open={replaceOpen} title="Replace file?" size="sm" onclose={() => replaceResolve && answerReplace('skip')}>
  <p><strong>{replaceName}</strong> already exists in <code>{path}</code>. Replace it?</p>
  {#snippet footer()}
    <button class="btn" type="button" onclick={() => answerReplace('skip')}>Skip</button>
    <button class="btn btn-danger" type="button" onclick={() => answerReplace('replace')}>Replace</button>
  {/snippet}
</Modal>

<Modal bind:open={mkdirOpen} title="New folder" size="sm" {busy}>
  <form id="fm-mkdir" onsubmit={mkdir} novalidate>
    <div class="field">
      <label for="fm-mkdir-name">Folder name</label>
      <!-- svelte-ignore a11y_autofocus -->
      <input id="fm-mkdir-name" bind:value={nameInput} autofocus spellcheck="false" />
      <p class="field-hint">Created in <code>{path}</code></p>
    </div>
    {#if nameError}<p class="form-error">{nameError}</p>{/if}
  </form>
  {#snippet footer()}
    <button class="btn" type="button" onclick={() => (mkdirOpen = false)} disabled={busy}>Cancel</button>
    <button class="btn btn-primary" type="submit" form="fm-mkdir" disabled={busy}>{#if busy}<span class="spinner" aria-hidden="true"></span> Creating…{:else}Create{/if}</button>
  {/snippet}
</Modal>

<Modal bind:open={renameOpen} title="Rename" size="sm" {busy}>
  <form id="fm-rename" onsubmit={rename} novalidate>
    <div class="field">
      <label for="fm-rename-name">New name</label>
      <!-- svelte-ignore a11y_autofocus -->
      <input id="fm-rename-name" bind:value={nameInput} autofocus spellcheck="false" />
    </div>
    {#if nameError}<p class="form-error">{nameError}</p>{/if}
  </form>
  {#snippet footer()}
    <button class="btn" type="button" onclick={() => (renameOpen = false)} disabled={busy}>Cancel</button>
    <button class="btn btn-primary" type="submit" form="fm-rename" disabled={busy}>{#if busy}<span class="spinner" aria-hidden="true"></span> Renaming…{:else}Rename{/if}</button>
  {/snippet}
</Modal>

<ConfirmDialog bind:open={deleteOpen} title={target?.type === 'dir' ? 'Delete folder' : 'Delete file'} confirmLabel="Delete" danger onconfirm={remove}>
  <p>
    Delete <code>{target?.path}</code> on the server?
    {#if target?.type === 'dir'}<strong>The folder and everything inside it</strong> will be removed.{/if}
    This cannot be undone.
  </p>
</ConfirmDialog>
