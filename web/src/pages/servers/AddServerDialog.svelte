<script lang="ts">
  import { untrack } from 'svelte';
  import { api, ApiError, type Group, type Server, type Settings } from '../../lib/api';
  import { readTextFile } from '../../lib/format';
  import Modal from '../../components/Modal.svelte';
  import Field from '../../components/Field.svelte';
  import Icon from '../../components/Icon.svelte';
  import KeyUpload from '../../components/KeyUpload.svelte';
  import PasswordInput from '../../components/PasswordInput.svelte';

  let {
    open = $bindable(false),
    groups,
    defaultGroupId,
    onadded,
  }: { open?: boolean; groups: Group[]; defaultGroupId: number; onadded: () => void } = $props();

  type Mode = 'single' | 'import';
  let mode = $state<Mode>('single');
  let busy = $state(false);
  let error = $state('');
  let fields = $state<Record<string, string>>({});
  let settings = $state<Settings | null>(null);

  // single
  let name = $state('');
  let groupId = $state(0);
  let host = $state('');
  let port = $state(22);
  let username = $state('');
  let password = $state('');
  let privateKey = $state('');
  let keyFile = $state('');
  let passphrase = $state('');

  // import
  let importText = $state('');
  let importFile = $state('');
  let formatHelp = $state('');
  let result = $state<{
    added: { line: number; name: string; host: string; port: number }[];
    failed: { line: number; text: string; reason: string }[];
  } | null>(null);
  let fileInput: HTMLInputElement | undefined = $state();

  // Reset the form each time the dialog opens. Only `open` is tracked, so
  // async results below do not reset what the admin is typing.
  $effect(() => {
    if (open) untrack(reset);
  });

  function reset() {
    mode = 'single';
    error = '';
    fields = {};
    result = null;
    name = host = privateKey = keyFile = passphrase = importText = importFile = '';
    groupId = defaultGroupId;
    // Show the last known defaults right away; apply the fresh ones only to
    // fields the admin has not changed in the meantime.
    const shown = { port: settings?.default_ssh_port ?? 22, username: settings?.default_ssh_username ?? '', password: settings?.default_ssh_password ?? '' };
    port = shown.port;
    username = shown.username;
    password = shown.password;
    api
      .get<Settings>('/settings')
      .then((s) => {
        settings = s;
        if (port === shown.port) port = s.default_ssh_port;
        if (username === shown.username) username = s.default_ssh_username;
        if (password === shown.password) password = s.default_ssh_password;
      })
      .catch(() => {});
    if (!formatHelp) {
      api
        .get<{ help: string }>('/servers/import-format')
        .then((r) => (formatHelp = r.help))
        .catch(() => {});
    }
  }

  function fail(err: unknown) {
    if (err instanceof ApiError) {
      fields = err.fields;
      error = Object.keys(err.fields).length ? '' : err.message;
    } else error = 'Something went wrong';
  }

  async function submitSingle(e: SubmitEvent) {
    e.preventDefault();
    fields = {};
    error = '';
    if (!host.trim()) {
      fields = { host: 'IP address is required' };
      return;
    }
    busy = true;
    try {
      await api.post<Server>('/servers', {
        name: name.trim(),
        group_id: groupId,
        host: host.trim(),
        port: Number(port) || 0,
        username: username.trim(),
        password,
        private_key: privateKey,
        passphrase,
      });
      busy = false;
      open = false;
      onadded();
    } catch (err) {
      busy = false;
      fail(err);
    }
  }

  // A key belongs to one mode: switching does not carry it over.
  function switchMode(m: typeof mode) {
    if (m === mode) return;
    mode = m;
    fields = {};
    error = '';
    privateKey = keyFile = passphrase = '';
  }

  async function pickImport(e: Event) {
    const f = (e.currentTarget as HTMLInputElement).files?.[0];
    if (!f) return;
    try {
      importText = await readTextFile(f, 8 << 20);
      importFile = f.name;
      fields = {};
    } catch (err) {
      fields = { file: err instanceof Error ? err.message : 'Could not read the file' };
    }
  }

  async function submitImport(e: SubmitEvent) {
    e.preventDefault();
    fields = {};
    error = '';
    if (!importText.trim()) {
      fields = { file: 'Choose a TXT file to import' };
      return;
    }
    busy = true;
    try {
      result = await api.post('/servers/import', {
        group_id: groupId,
        port: Number(port) || 0,
        username: username.trim(),
        password,
        content: importText,
        private_key: privateKey,
        passphrase: privateKey ? passphrase : '',
      });
      if (result && result.added.length) onadded();
    } catch (err) {
      fail(err);
    } finally {
      busy = false;
    }
  }
</script>

<Modal bind:open title="Add server" size="md" {busy}>
  {#if !result}
    <div class="segmented" role="tablist" aria-label="Add mode">
      <button role="tab" type="button" aria-selected={mode === 'single'} class:active={mode === 'single'} disabled={busy} onclick={() => switchMode('single')}>
        Single server
      </button>
      <button role="tab" type="button" aria-selected={mode === 'import'} class:active={mode === 'import'} disabled={busy} onclick={() => switchMode('import')}>
        Import TXT
      </button>
    </div>
  {/if}

  {#if mode === 'single'}
    <form id="add-server-form" onsubmit={submitSingle} novalidate>
      <div class="grid-2">
        <Field label="Server name" id="srv-name" hint="Optional. Defaults to the hostname." error={fields.name}>
          <input id="srv-name" bind:value={name} maxlength="128" />
        </Field>
        <Field label="Server group" id="srv-group" error={fields.group_id}>
          <select id="srv-group" bind:value={groupId}>
            {#each groups as g}<option value={g.id}>{g.name}</option>{/each}
          </select>
        </Field>
      </div>
      <div class="grid-2 grid-host">
        <Field label="IP address" id="srv-host" required error={fields.host}>
          <input id="srv-host" bind:value={host} placeholder="203.0.113.10" spellcheck="false" aria-invalid={!!fields.host} />
        </Field>
        <Field label="SSH port" id="srv-port" error={fields.port}>
          <input id="srv-port" type="number" min="1" max="65535" bind:value={port} aria-invalid={!!fields.port} />
        </Field>
      </div>
      <div class="grid-2">
        <Field label="SSH username" id="srv-user" required error={fields.username}>
          <input id="srv-user" bind:value={username} autocomplete="off" spellcheck="false" aria-invalid={!!fields.username} />
        </Field>
        <Field label="SSH password" id="srv-pass" error={fields.password}>
          <PasswordInput id="srv-pass" bind:value={password} autocomplete="new-password" invalid={!!fields.password} />
        </Field>
      </div>
      <Field
        label="Private key"
        id="srv-key"
        hint={settings?.default_private_key_set ? 'Optional. Without a key, the default key from Settings is used.' : 'Optional.'}
        error={fields.private_key}
      >
        <KeyUpload id="srv-key" bind:value={privateKey} bind:filename={keyFile} onerror={(m) => (fields = { private_key: m })} />
      </Field>
      {#if privateKey}
        <Field label="Key passphrase" id="srv-passphrase" hint="Only needed for an encrypted key." error={fields.passphrase}>
          <PasswordInput id="srv-passphrase" bind:value={passphrase} invalid={!!fields.passphrase} />
        </Field>
      {/if}
      <p class="field-hint">SSHCab connects to the server, reads its hostname and location, and adds it only if the connection succeeds.</p>
      {#if error}<p class="form-error" role="alert">{error}</p>{/if}
    </form>
  {:else if !result}
    <form id="import-form" onsubmit={submitImport} novalidate>
      <Field label="Server group" id="imp-group" error={fields.group_id}>
        <select id="imp-group" bind:value={groupId}>
          {#each groups as g}<option value={g.id}>{g.name}</option>{/each}
        </select>
      </Field>
      <div class="grid-3">
        <Field label="Default SSH port" id="imp-port" error={fields.port}>
          <input id="imp-port" type="number" min="1" max="65535" bind:value={port} />
        </Field>
        <Field label="Default username" id="imp-user" error={fields.username}>
          <input id="imp-user" bind:value={username} spellcheck="false" />
        </Field>
        <Field label="Default password" id="imp-pass" error={fields.password}>
          <PasswordInput id="imp-pass" bind:value={password} autocomplete="new-password" />
        </Field>
      </div>
      <Field
        label="Private key"
        id="imp-key"
        hint={settings?.default_private_key_set
          ? 'Optional. Used for every server in the file; without it, the default key from Settings is used.'
          : 'Optional. Used for every server in the file, together with each line’s password if it has one.'}
        error={fields.private_key}
      >
        <KeyUpload id="imp-key" bind:value={privateKey} bind:filename={keyFile} onerror={(m) => (fields = { private_key: m })} />
      </Field>
      {#if privateKey}
        <Field label="Key passphrase" id="imp-passphrase" hint="Only needed for an encrypted key." error={fields.passphrase}>
          <PasswordInput id="imp-passphrase" bind:value={passphrase} invalid={!!fields.passphrase} />
        </Field>
      {/if}
      <Field label="TXT file" id="imp-file" required error={fields.file}>
        <div class="file-pick">
          <input bind:this={fileInput} id="imp-file" type="file" accept=".txt,text/plain" class="visually-hidden" onchange={pickImport} />
          <button class="btn btn-sm" type="button" onclick={() => fileInput?.click()}><Icon name="upload" size={15} /> Choose file</button>
          <span class={importFile ? 'file-name' : 'muted'}>{importFile || 'No file selected'}</span>
        </div>
      </Field>
      <div class="format-help">
        <strong>File format</strong>
        <pre>{formatHelp}</pre>
        <pre class="example"># host,port,username,password,name
10.0.0.5
10.0.0.6,2222
10.0.0.7,,deploy,,web-3
10.0.0.8,22,root,"pa,ss""word",db-1</pre>
      </div>
      {#if error}<p class="form-error" role="alert">{error}</p>{/if}
    </form>
  {:else}
    <div class="import-result">
      <p>
        <strong>{result.added.length}</strong> added, <strong>{result.failed.length}</strong> failed.
      </p>
      {#if result.added.length}
        <h3 class="small-title ok-text">Added</h3>
        <ul class="result-list">
          {#each result.added as a}
            <li><span class="line">Line {a.line}</span> {a.name} <span class="muted">({a.host}:{a.port})</span></li>
          {/each}
        </ul>
      {/if}
      {#if result.failed.length}
        <h3 class="small-title bad-text">Failed</h3>
        <ul class="result-list">
          {#each result.failed as f}
            <li>
              <span class="line">{f.line ? `Line ${f.line}` : 'File'}</span>
              {#if f.text}<code>{f.text}</code>{/if}
              <span class="reason">{f.reason}</span>
            </li>
          {/each}
        </ul>
      {/if}
    </div>
  {/if}

  {#snippet footer()}
    {#if result}
      <button class="btn" type="button" onclick={() => (result = null)}>Import another file</button>
      <button class="btn btn-primary" type="button" onclick={() => (open = false)}>Done</button>
    {:else}
      <button class="btn" type="button" onclick={() => (open = false)} disabled={busy}>Cancel</button>
      {#if mode === 'single'}
        <button class="btn btn-primary" type="submit" form="add-server-form" disabled={busy}>
          {busy ? 'Connecting…' : 'Add server'}
        </button>
      {:else}
        <button class="btn btn-primary" type="submit" form="import-form" disabled={busy}>
          {busy ? 'Connecting to servers…' : 'Import'}
        </button>
      {/if}
    {/if}
  {/snippet}
</Modal>
