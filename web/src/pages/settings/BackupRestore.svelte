<script lang="ts">
  import { onMount } from 'svelte';
  import { api, ApiError, type BackupEstimate, type BackupJob } from '../../lib/api';
  import { formatBytes } from '../../lib/format';
  import { link } from '../../lib/router.svelte';
  import { toasts } from '../../lib/toast.svelte';
  import { uploadFile } from '../../lib/upload';
  import Field from '../../components/Field.svelte';
  import Icon from '../../components/Icon.svelte';
  import Modal from '../../components/Modal.svelte';
  import ConfirmDialog from '../../components/ConfirmDialog.svelte';
  import PasswordInput from '../../components/PasswordInput.svelte';

  const MIN_PASSWORD = 8;
  const RESTORED_FLAG = 'sshcab-restored';

  // ---- create ---------------------------------------------------------------
  let estimate = $state<BackupEstimate | null>(null);
  let estimateError = $state('');
  let includeFiles = $state(true);
  let estimated = $derived(estimate ? estimate.database + (includeFiles ? estimate.files : 0) : 0);

  let pwOpen = $state(false);
  let password = $state('');
  let password2 = $state('');
  let pwFields = $state<Record<string, string>>({});
  let pwError = $state('');
  let starting = $state(false);

  let job = $state<BackupJob | null>(null);
  let timer: ReturnType<typeof setTimeout> | undefined;

  async function loadEstimate() {
    try {
      estimate = await api.get<BackupEstimate>('/backups/estimate');
      estimateError = '';
    } catch (e) {
      estimateError = e instanceof Error ? e.message : 'Could not estimate the backup size';
    }
  }

  function openPassword() {
    password = password2 = '';
    pwFields = {};
    pwError = '';
    pwOpen = true;
  }

  async function start(e: SubmitEvent) {
    e.preventDefault();
    pwFields = {};
    pwError = '';
    if ([...password].length < MIN_PASSWORD) {
      pwFields = { password: `Use at least ${MIN_PASSWORD} characters.` };
      return;
    }
    if (password !== password2) {
      pwFields = { password2: 'The passwords do not match.' };
      return;
    }
    starting = true;
    try {
      job = await api.post<BackupJob>('/backups', { password, include_files: includeFiles });
      pwOpen = false;
      password = password2 = '';
      poll();
    } catch (err) {
      if (err instanceof ApiError) {
        pwFields = err.fields;
        pwError = Object.keys(err.fields).length ? '' : err.message;
      } else pwError = 'Could not start the backup';
    } finally {
      starting = false;
    }
  }

  async function poll() {
    clearTimeout(timer);
    try {
      const j = await api.get<BackupJob | null>('/backups/job');
      if (j && (!job || j.id === job.id)) job = j;
    } catch {
      /* try again */
    }
    if (job?.state === 'running') timer = setTimeout(poll, 600);
    else if (job?.state === 'done') toasts.success('Backup ready to download');
  }

  // ---- restore --------------------------------------------------------------
  let fileInput: HTMLInputElement | undefined = $state();
  let restoreFile = $state<File | null>(null);
  let restorePassword = $state('');
  let restoreFields = $state<Record<string, string>>({});
  let restoreError = $state('');
  let confirmOpen = $state(false);
  type Phase = 'idle' | 'uploading' | 'checking' | 'restarting';
  let phase = $state<Phase>('idle');
  let uploadPercent = $state(0);
  let restoredNotice = $state(false);

  function pickFile(e: Event) {
    restoreFile = (e.currentTarget as HTMLInputElement).files?.[0] ?? null;
    restoreFields = { ...restoreFields, file: '' };
  }

  function askRestore(e: SubmitEvent) {
    e.preventDefault();
    restoreFields = {};
    restoreError = '';
    if (!restoreFile) restoreFields.file = 'Choose a backup file.';
    if (!restorePassword) restoreFields.password = "Enter the backup's password.";
    if (Object.keys(restoreFields).length) return;
    confirmOpen = true;
  }

  // The password goes in a header, base64-encoded so any characters work.
  function b64(s: string): string {
    let bin = '';
    for (const b of new TextEncoder().encode(s)) bin += String.fromCharCode(b);
    return btoa(bin);
  }

  async function restore() {
    if (!restoreFile) return;
    phase = 'uploading';
    uploadPercent = 0;
    const res = await uploadFile('/api/backups/restore', restoreFile, (p) => {
      uploadPercent = p;
      if (p >= 100) phase = 'checking';
    }, { 'X-Backup-Password': b64(restorePassword) });
    if (res.status !== 200) {
      phase = 'idle';
      restoreFields = res.fields ?? {};
      restoreError = Object.values(restoreFields).some(Boolean) ? '' : `Restore failed: ${res.error}`;
      return;
    }
    phase = 'restarting';
    restorePassword = '';
    sessionStorage.setItem(RESTORED_FLAG, '1');
    waitForRestart();
  }

  // SSHCab restarts about a second after answering; wait until it is back.
  async function waitForRestart() {
    await new Promise((r) => setTimeout(r, 2500));
    for (let i = 0; i < 120; i++) {
      try {
        const r = await fetch('/api/health', { cache: 'no-store' });
        if (r.ok) {
          window.location.assign('/settings?tab=backup');
          return;
        }
      } catch {
        /* still restarting */
      }
      await new Promise((r) => setTimeout(r, 1000));
    }
    phase = 'idle';
    restoreError = 'SSHCab did not come back after the restore. Check its log on the host.';
  }

  onMount(() => {
    loadEstimate();
    if (sessionStorage.getItem(RESTORED_FLAG)) {
      sessionStorage.removeItem(RESTORED_FLAG);
      restoredNotice = true;
    }
    // Pick up a backup that is still being created, e.g. after leaving the page.
    api
      .get<BackupJob | null>('/backups/job')
      .then((j) => {
        if (j?.state === 'running') {
          job = j;
          poll();
        }
      })
      .catch(() => {});
    return () => clearTimeout(timer);
  });
</script>

{#if restoredNotice}
  <div class="notice backup-notice" role="status">
    <Icon name="check" size={16} /> The backup was restored and SSHCab restarted with the restored data.
  </div>
{/if}

<section class="card settings-section" aria-labelledby="backup-create-title">
  <div class="settings-head">
    <h2 class="card-title" id="backup-create-title">Create a backup</h2>
    <p class="muted">
      One encrypted archive with the database: servers, groups, scripts, templates, process history, settings and API tokens. It can also
      include the library files used by processes and templates.
    </p>
  </div>
  <div class="backup-body">
    {#if job?.state === 'running'}
      <div class="backup-progress" role="status" aria-live="polite">
        <div class="backup-progress-head">
          <span class="spinner" aria-hidden="true"></span>
          <strong>Preparing the encrypted backup…</strong>
          <span class="muted">{job.stage} · {job.percent}%</span>
        </div>
        <div class="bar bar-lg" role="progressbar" aria-valuemin="0" aria-valuemax="100" aria-valuenow={job.percent} aria-label="Backup progress">
          <span class="bar-fill ok" style:width="{job.percent}%"></span>
        </div>
        <p class="muted">You can leave this page; the backup continues and appears in the Library.</p>
      </div>
    {:else if job?.state === 'done' && job.backup}
      <div class="backup-ready" role="status">
        <p><Icon name="check" size={16} /> <strong>Backup ready.</strong></p>
        <p class="muted">
          {job.backup.name} · {formatBytes(job.backup.size)} ·
          {job.backup.includes_files ? `database and ${job.backup.files} ${job.backup.files === 1 ? 'file' : 'files'}` : 'database only'}
        </p>
        <div class="row-wrap">
          <a class="btn btn-primary" href="/api/backups/{encodeURIComponent(job.backup.name)}/download" download={job.backup.name}>
            <Icon name="download" /> Download
          </a>
          <a class="btn" href="/library" use:link>Open the Library</a>
          <button class="btn" type="button" onclick={() => { job = null; loadEstimate(); }}>Done</button>
        </div>
      </div>
    {:else}
      {#if job?.state === 'failed'}
        <p class="form-error" role="alert">The backup failed: {job.error}</p>
      {/if}
      <label class="checkbox backup-include">
        <input type="checkbox" bind:checked={includeFiles} />
        Include library files
        {#if estimate}<span class="muted">({estimate.file_count} {estimate.file_count === 1 ? 'file' : 'files'}, {formatBytes(estimate.files)})</span>{/if}
      </label>
      <p class="muted backup-hint">Without them, library entries are restored without their contents and must be uploaded again.</p>

      <dl class="kv backup-estimate">
        {#if estimate}
          <dt>Database</dt><dd>{formatBytes(estimate.database)}</dd>
          <dt>Library files</dt><dd>{includeFiles ? formatBytes(estimate.files) : 'Not included'}</dd>
          <dt>Estimated size</dt><dd><strong>up to {formatBytes(estimated)}</strong> <span class="muted">(compression usually makes it smaller)</span></dd>
        {:else if estimateError}
          <dt>Estimated size</dt><dd class="bad-text">{estimateError}</dd>
        {:else}
          <dt>Estimated size</dt><dd class="muted">Calculating…</dd>
        {/if}
      </dl>
      <div>
        <button class="btn btn-primary" type="button" onclick={openPassword}><Icon name="lock" /> Create backup…</button>
      </div>
    {/if}
  </div>
</section>

<section class="card settings-section" aria-labelledby="backup-restore-title">
  <div class="settings-head">
    <h2 class="card-title" id="backup-restore-title">Restore a backup</h2>
    <p class="muted">Upload a backup created by SSHCab and enter its password.</p>
  </div>
  <form class="backup-body" onsubmit={askRestore} novalidate>
    <div class="danger-note">
      <strong>Restoring replaces all current data</strong> with the backup's: servers, groups, scripts, templates, process history, settings
      and API tokens. A backup with files also replaces the library files. SSHCab restarts to finish. Your login from
      <code>config.yaml</code> does not change. Create a backup first if you may need the current data.
    </div>
    {#if phase === 'idle'}
      <Field label="Backup file" id="restore-file" error={restoreFields.file} hint="A .sshcab-backup file.">
        <div class="row-wrap">
          <input bind:this={fileInput} id="restore-file" type="file" accept=".sshcab-backup" class="visually-hidden" onchange={pickFile} />
          <button class="btn" type="button" onclick={() => fileInput?.click()}><Icon name="upload" /> Choose file</button>
          <span class="muted lib-name">{restoreFile ? `${restoreFile.name} · ${formatBytes(restoreFile.size)}` : 'No file chosen'}</span>
        </div>
      </Field>
      <Field label="Backup password" id="restore-password" error={restoreFields.password}>
        <PasswordInput id="restore-password" bind:value={restorePassword} autocomplete="off" invalid={!!restoreFields.password} />
      </Field>
      {#if restoreError}<p class="form-error" role="alert">{restoreError}</p>{/if}
      <div>
        <button class="btn btn-danger" type="submit"><Icon name="refresh" /> Restore…</button>
      </div>
    {:else}
      <div class="backup-progress" role="status" aria-live="polite">
        <div class="backup-progress-head">
          <span class="spinner" aria-hidden="true"></span>
          {#if phase === 'uploading'}
            <strong>Uploading the backup…</strong> <span class="muted">{uploadPercent}%</span>
          {:else if phase === 'checking'}
            <strong>Decrypting and checking the backup…</strong>
          {:else}
            <strong>Restored. SSHCab is restarting…</strong> <span class="muted">The page reloads when it is back.</span>
          {/if}
        </div>
        {#if phase === 'uploading'}
          <div class="bar bar-lg"><span class="bar-fill ok" style:width="{uploadPercent}%"></span></div>
        {/if}
      </div>
    {/if}
  </form>
</section>

<Modal bind:open={pwOpen} title="Protect the backup with a password" size="sm" busy={starting}>
  <form id="backup-pw-form" onsubmit={start} novalidate>
    <p class="muted">
      The backup contains every stored SSH password and key. SSHCab does not keep this password: without it the backup cannot be restored.
    </p>
    <Field label="Password" id="backup-pw" error={pwFields.password} hint="At least {MIN_PASSWORD} characters.">
      <PasswordInput id="backup-pw" bind:value={password} autocomplete="new-password" invalid={!!pwFields.password} />
    </Field>
    <Field label="Confirm password" id="backup-pw2" error={pwFields.password2}>
      <PasswordInput id="backup-pw2" bind:value={password2} autocomplete="new-password" invalid={!!pwFields.password2} />
    </Field>
    <p class="muted">
      {includeFiles ? 'Database and library files' : 'Database only'}{estimate ? `, up to ${formatBytes(estimated)}` : ''}.
    </p>
    {#if pwError}<p class="form-error" role="alert">{pwError}</p>{/if}
  </form>
  {#snippet footer()}
    <button class="btn" type="button" onclick={() => (pwOpen = false)} disabled={starting}>Cancel</button>
    <button class="btn btn-primary" type="submit" form="backup-pw-form" disabled={starting}>
      {starting ? 'Starting…' : 'Create backup'}
    </button>
  {/snippet}
</Modal>

<ConfirmDialog bind:open={confirmOpen} title="Replace all data?" confirmLabel="Restore and restart" danger onconfirm={() => void restore()}>
  <p>
    All current data is replaced with the contents of <strong>{restoreFile?.name}</strong>. Processes cannot run during the restore, and
    SSHCab restarts when it is done.
  </p>
  <p class="muted">The replaced data is kept on the host in <code>backups_dir/.previous</code> until the next restore.</p>
</ConfirmDialog>

<p class="muted backup-footnote">
  Backups are listed in the <a href="/library" use:link>Library</a>, where they can be downloaded again or deleted.
</p>
