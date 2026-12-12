<script lang="ts">
  import { onMount } from 'svelte';
  import { api, ApiError, type Settings } from '../lib/api';
  import { toasts } from '../lib/toast.svelte';
  import Field from '../components/Field.svelte';
  import Icon from '../components/Icon.svelte';
  import KeyUpload from '../components/KeyUpload.svelte';
  import PasswordInput from '../components/PasswordInput.svelte';
  import ConfirmDialog from '../components/ConfirmDialog.svelte';
  import { router } from '../lib/router.svelte';
  import ApiTokens from './settings/ApiTokens.svelte';
  import BackupRestore from './settings/BackupRestore.svelte';

  type Kind = 'text' | 'number' | 'duration' | 'size' | 'select' | 'password' | 'toggle' | 'secret';
  interface Def {
    key: string;
    label: string;
    kind: Kind;
    hint?: string;
    placeholder?: string;
    options?: { value: string; label: string }[];
  }

  interface BotStatus {
    configured: boolean;
    running: boolean;
    username?: string;
    error?: string;
    users: number;
  }

  type TabId = 'general' | 'ssh' | 'processes' | 'monitoring' | 'security' | 'telegram' | 'backup';

  const tabs: { id: TabId; label: string }[] = [
    { id: 'general', label: 'General' },
    { id: 'ssh', label: 'SSH' },
    { id: 'processes', label: 'Processes' },
    { id: 'monitoring', label: 'Monitoring & Terminal' },
    { id: 'security', label: 'Security' },
    { id: 'telegram', label: 'Telegram' },
    { id: 'backup', label: 'Backup & Restore' },
  ];

  const sections: { id: string; tab: TabId; title: string; description: string; fields: Def[] }[] = [
    {
      id: 'general',
      tab: 'general',
      title: 'General',
      description: 'Inventory defaults.',
      fields: [{ key: 'default_group_name', label: 'Default server group name', kind: 'text', hint: 'Servers without a group go here.' }],
    },
    {
      id: 'ssh',
      tab: 'ssh',
      title: 'SSH defaults',
      description: 'Prefilled values for new servers and how SSHCab connects.',
      fields: [
        { key: 'default_ssh_port', label: 'Default SSH port', kind: 'number' },
        { key: 'default_ssh_username', label: 'Default SSH username', kind: 'text' },
        { key: 'default_ssh_password', label: 'Default SSH password', kind: 'password', hint: 'Prefilled in the Add Server dialog.' },
        { key: 'connect_timeout', label: 'Connection timeout', kind: 'duration', hint: '1s to 2m' },
        { key: 'keepalive_interval', label: 'Keepalive interval', kind: 'duration', hint: '0 to turn off, or 5s to 10m' },
        {
          key: 'host_key_checking',
          label: 'Host key checking',
          kind: 'select',
          options: [
            { value: 'trust-on-first-use', label: 'Trust on first use (recommended)' },
            { value: 'disabled', label: 'Disabled (accept any host key)' },
          ],
        },
        { key: 'ip_info_command', label: 'IP info command', kind: 'text', hint: 'Runs on the server; must print ipinfo.io-style JSON.' },
      ],
    },
    {
      id: 'processes',
      tab: 'processes',
      title: 'Processes',
      description: 'Defaults for new processes.',
      fields: [
        { key: 'default_concurrency', label: 'Default process concurrency', kind: 'number', hint: 'Servers processed at the same time.' },
        { key: 'max_concurrency', label: 'Maximum process concurrency', kind: 'number' },
        {
          key: 'default_on_error',
          label: 'Default on-error behavior',
          kind: 'select',
          options: [
            { value: 'continue', label: 'Continue with the remaining servers' },
            { value: 'stop', label: 'Stop the process' },
          ],
        },
        { key: 'step_timeout', label: 'Step timeout', kind: 'duration', hint: '0 for no limit, or 1s to 24h' },
        { key: 'script_inactivity_timeout', label: 'Script inactivity timeout', kind: 'duration', hint: 'Fails a run with no output for this long. 0 to turn off.' },
        { key: 'output_limit', label: 'Output limit per server', kind: 'size', hint: "64KiB to 64MiB. A template's steps share it." },
      ],
    },
    {
      id: 'transfer',
      tab: 'processes',
      title: 'File transfer',
      description: 'Limits for files downloaded from HTTP URLs.',
      fields: [
        { key: 'http_download_timeout', label: 'HTTP download timeout', kind: 'duration' },
        { key: 'http_download_max_size', label: 'HTTP download maximum size', kind: 'size' },
      ],
    },
    {
      id: 'monitoring',
      tab: 'monitoring',
      title: 'Monitoring',
      description: 'How often metrics refresh.',
      fields: [
        { key: 'monitoring_interval', label: 'Server monitoring interval', kind: 'duration', hint: '2s to 5m' },
        { key: 'dashboard_interval', label: 'Dashboard refresh interval', kind: 'duration', hint: '2s to 5m' },
      ],
    },
    {
      id: 'terminal',
      tab: 'monitoring',
      title: 'Terminal',
      description: 'Live terminal and Cluster Terminal sessions.',
      fields: [
        { key: 'terminal_idle_timeout', label: 'Terminal idle timeout', kind: 'duration', hint: '0 to turn off, or 1m to 24h' },
        { key: 'terminal_scrollback', label: 'Terminal scrollback lines', kind: 'number' },
        { key: 'cluster_max_servers', label: 'Cluster terminal max servers', kind: 'number', hint: 'Servers per Cluster Terminal session. Each one uses an SSH connection.' },
      ],
    },
    {
      id: 'security',
      tab: 'security',
      title: 'Security',
      description: 'Login sessions and failed-request blocking.',
      fields: [
        { key: 'session_lifetime', label: 'Session lifetime', kind: 'duration', hint: 'Applies to new logins.' },
        { key: 'failed_requests_limit', label: 'Failed requests limit', kind: 'number', hint: 'Failed logins allowed per window.' },
        { key: 'failed_requests_window', label: 'Failed requests window', kind: 'duration' },
        { key: 'block_duration', label: 'Block duration', kind: 'duration' },
      ],
    },
    {
      id: 'telegram',
      tab: 'telegram',
      title: 'Telegram',
      description: 'Run tasks, follow processes and get notifications in a private Telegram chat.',
      fields: [
        {
          key: 'telegram_bot_token',
          label: 'Bot token',
          kind: 'secret',
          placeholder: '123456789:AA…',
          hint: 'Create a bot with @BotFather in Telegram and paste its token. Stored like SSH passwords (not encrypted).',
        },
        {
          key: 'telegram_allowed_users',
          label: 'Allowed users',
          kind: 'text',
          placeholder: '123456789, 987654321',
          hint: 'Telegram user IDs, separated by commas. Send /start to the bot to see your ID. Nobody else can use the bot.',
        },
        {
          key: 'telegram_notify',
          label: 'Process notifications',
          kind: 'select',
          options: [
            { value: 'failed', label: 'Only processes with failures' },
            { value: 'all', label: 'Every finished process' },
            { value: 'off', label: 'Off' },
          ],
        },
        { key: 'telegram_notify_security', label: 'Security alerts', kind: 'toggle', hint: 'Panel logins and IPs blocked after failed requests.' },
        {
          key: 'telegram_panel_url',
          label: 'Panel address for links',
          kind: 'text',
          placeholder: 'https://sshcab.example.com',
          hint: 'Optional. Adds “Open in panel” buttons to messages.',
        },
      ],
    },
    {
      id: 'history',
      tab: 'general',
      title: 'History',
      description: 'Retention of process history.',
      fields: [{ key: 'history_retention_days', label: 'Process history retention (days)', kind: 'number', hint: '0 keeps history forever.' }],
    },
  ];

  const tabIds = tabs.map((t) => t.id) as string[];
  const initialTab = router.query('tab') ?? '';
  let tab = $state<TabId>(tabIds.includes(initialTab) ? (initialTab as TabId) : 'general');
  let visible = $derived(sections.filter((sec) => sec.tab === tab));

  function selectTab(t: TabId) {
    tab = t;
    router.navigate(t === 'general' ? '/settings' : `/settings?tab=${t}`, true);
  }

  function tabKey(e: KeyboardEvent, i: number) {
    if (e.key !== 'ArrowRight' && e.key !== 'ArrowLeft') return;
    const next = (i + (e.key === 'ArrowRight' ? 1 : tabs.length - 1)) % tabs.length;
    selectTab(tabs[next].id);
    document.getElementById(`settings-tab-${tabs[next].id}`)?.focus();
  }

  let original = $state<Settings | null>(null);
  let form = $state<Record<string, string | number | boolean>>({});
  let bot = $state<BotStatus | null>(null);
  let removeTokenOpen = $state(false);

  const isSecret = (k: string) => sections.some((s) => s.fields.some((d) => d.key === k && d.kind === 'secret'));
  let fields = $state<Record<string, string>>({});
  let error = $state('');
  let busy = $state(false);

  let newKey = $state('');
  let keyFile = $state('');
  let passphrase = $state('');
  let removeKeyOpen = $state(false);

  // Secret fields start empty; typing a value replaces the stored one.
  const changed = (k: string) => (isSecret(k) ? form[k] !== '' : String(form[k]) !== String(original![k]));
  let dirty = $derived(!!original && (newKey !== '' || Object.keys(form).some(changed)));

  // Fields of the private key upload, shown in the SSH tab.
  const keyFields = ['default_private_key', 'default_key_passphrase'];
  const tabOf = (key: string): TabId | undefined =>
    keyFields.includes(key) ? 'ssh' : sections.find((sec) => sec.fields.some((d) => d.key === key))?.tab;

  // Tabs with unsaved changes or errors get a marker.
  let dirtyTabs = $derived.by(() => {
    const set = new Set<TabId>();
    if (!original) return set;
    for (const sec of sections) if (sec.fields.some((d) => changed(d.key))) set.add(sec.tab);
    if (newKey) set.add('ssh');
    return set;
  });
  let errorTabs = $derived(new Set(Object.keys(fields).map(tabOf).filter((t): t is TabId => !!t)));
  let dirtyLabels = $derived(tabs.filter((t) => dirtyTabs.has(t.id)).map((t) => t.label));

  function fill(s: Settings) {
    original = s;
    const f: Record<string, string | number | boolean> = {};
    for (const sec of sections) for (const d of sec.fields) f[d.key] = d.kind === 'secret' ? '' : (s[d.key] as string | number | boolean);
    form = f;
  }

  async function loadBot() {
    try {
      bot = await api.get<BotStatus>('/telegram/status');
    } catch {
      /* shown as unknown */
    }
  }

  onMount(() => {
    api
      .get<Settings>('/settings')
      .then(fill)
      .catch((e) => (error = e instanceof Error ? e.message : 'Could not load settings'));
    loadBot();
    // The bot connects in the background after a token change.
    const t = setInterval(() => {
      if (!document.hidden && tab === 'telegram') loadBot();
    }, 4000);
    return () => clearInterval(t);
  });

  async function save(e: SubmitEvent) {
    e.preventDefault();
    if (!original) return;
    const patch: Record<string, unknown> = {};
    for (const sec of sections) {
      for (const d of sec.fields) {
        const v = form[d.key];
        if (!changed(d.key)) continue;
        patch[d.key] = d.kind === 'number' ? Number(v) : v;
      }
    }
    if (newKey) {
      patch.default_private_key = newKey;
      patch.default_key_passphrase = passphrase;
    }
    if (!Object.keys(patch).length) return;
    busy = true;
    fields = {};
    error = '';
    try {
      fill(await api.put<Settings>('/settings', patch));
      newKey = keyFile = passphrase = '';
      toasts.success('Settings saved');
      if (Object.keys(patch).some((k) => k.startsWith('telegram_'))) setTimeout(loadBot, 2500);
    } catch (err) {
      if (err instanceof ApiError) {
        fields = err.fields;
        error = err.message;
        // Show the first tab with a problem if the current one has none.
        const bad = tabs.find((t) => Object.keys(err.fields).some((k) => tabOf(k) === t.id));
        if (bad && !Object.keys(err.fields).some((k) => tabOf(k) === tab)) selectTab(bad.id);
      } else error = 'Could not save settings';
    } finally {
      busy = false;
    }
  }

  async function removeToken() {
    fill(await api.put<Settings>('/settings', { telegram_bot_token: '' }));
    toasts.success('Bot token removed; the bot is stopped');
    loadBot();
  }

  async function removeKey() {
    fill(await api.put<Settings>('/settings', { default_private_key: '' }));
    toasts.success('Default private key removed');
  }

  function reset() {
    if (original) fill(original);
    newKey = keyFile = passphrase = '';
    fields = {};
    error = '';
  }
</script>

<div class="page-header">
  <div>
    <h1>Settings</h1>
    <p class="muted">Changes apply immediately. Processes already running keep the values they started with.</p>
  </div>
</div>

{#if !original}
  {#if error}<p class="form-error" role="alert">{error}</p>{:else}<div class="table-skeleton" aria-busy="true"></div>{/if}
{:else}
  <div class="tabs" role="tablist" aria-label="Settings sections">
    {#each tabs as t, i}
      <button
        id="settings-tab-{t.id}"
        role="tab"
        type="button"
        aria-selected={tab === t.id}
        aria-controls="settings-panel"
        tabindex={tab === t.id ? 0 : -1}
        class:active={tab === t.id}
        onclick={() => selectTab(t.id)}
        onkeydown={(e) => tabKey(e, i)}
      >
        {t.label}
        {#if errorTabs.has(t.id)}
          <span class="tab-dot bad" title="Has errors"></span><span class="visually-hidden">(has errors)</span>
        {:else if dirtyTabs.has(t.id)}
          <span class="tab-dot" title="Unsaved changes"></span><span class="visually-hidden">(unsaved changes)</span>
        {/if}
      </button>
    {/each}
  </div>

  <div id="settings-panel" role="tabpanel" aria-labelledby="settings-tab-{tab}" class="tab-panel settings">
    <form id="settings-form" class="settings" onsubmit={save} novalidate hidden={!visible.length}>
      {#each visible as sec (sec.id)}
        <section class="card settings-section">
          <div class="settings-head">
            <h2 class="card-title">{sec.title}</h2>
            <p class="muted">{sec.description}</p>
          </div>
          <div class="settings-fields">
            {#if sec.id === 'telegram'}
              <div class="bot-status" class:ok={bot?.running && !bot.error} class:bad={!!bot?.error} role="status">
                {#if !bot}
                  <span class="muted">Checking the bot…</span>
                {:else if !bot.configured}
                  <div>
                    <strong>Not set up.</strong>
                    <ol class="bot-steps">
                      <li>In Telegram, open <strong>@BotFather</strong>, send <code>/newbot</code> and copy the token.</li>
                      <li>Paste it below and save.</li>
                      <li>Send <code>/start</code> to your bot; it replies with your user ID. Add it to <em>Allowed users</em>.</li>
                    </ol>
                  </div>
                {:else if bot.running}
                  <div>
                    <strong>Connected</strong> as
                    <a href="https://t.me/{bot.username}" target="_blank" rel="noopener noreferrer">@{bot.username}</a>
                    · {bot.users ? `${bot.users} allowed ${bot.users === 1 ? 'user' : 'users'}` : 'no allowed users yet: add your user ID below'}
                    {#if bot.error}<div class="bad-text">{bot.error}</div>{/if}
                  </div>
                {:else if bot.error}
                  <div><strong>Not connected:</strong> {bot.error}</div>
                {:else}
                  <span class="muted">Connecting…</span>
                {/if}
              </div>
            {/if}
            {#each sec.fields as d}
              <Field
                label={d.label}
                id="set-{d.key}"
                hint={d.key === 'max_concurrency' ? `1 to ${original.ssh_max_connections} (ssh.max_connections in config.yaml)` : d.hint}
                error={fields[d.key]}
              >
                {#if d.kind === 'select'}
                  <select id="set-{d.key}" bind:value={form[d.key]}>
                    {#each d.options ?? [] as o}<option value={o.value}>{o.label}</option>{/each}
                  </select>
                {:else if d.kind === 'number'}
                  <input id="set-{d.key}" type="number" bind:value={form[d.key]} aria-invalid={!!fields[d.key]} />
                {:else if d.kind === 'password'}
                  <PasswordInput id="set-{d.key}" bind:value={form[d.key] as string} autocomplete="new-password" invalid={!!fields[d.key]} />
                {:else if d.kind === 'secret'}
                  <div class="row-wrap">
                    <PasswordInput
                      id="set-{d.key}"
                      bind:value={form[d.key] as string}
                      autocomplete="off"
                      placeholder={original[`${d.key}_set`] ? 'Stored. Type a new one to replace it' : d.placeholder}
                      invalid={!!fields[d.key]}
                    />
                    {#if original[`${d.key}_set`] && !form[d.key]}
                      <button class="btn btn-sm btn-danger-ghost" type="button" onclick={() => (removeTokenOpen = true)}>
                        <Icon name="trash" size={15} /> Remove
                      </button>
                    {/if}
                  </div>
                {:else if d.kind === 'toggle'}
                  <label class="checkbox"><input id="set-{d.key}" type="checkbox" bind:checked={form[d.key] as boolean} /> On</label>
                {:else}
                  <input
                    id="set-{d.key}"
                    type="text"
                    bind:value={form[d.key]}
                    spellcheck="false"
                    placeholder={d.placeholder ?? (d.kind === 'duration' ? 'e.g. 30s, 5m, 1h' : d.kind === 'size' ? 'e.g. 1MiB, 2GiB' : '')}
                    aria-invalid={!!fields[d.key]}
                  />
                {/if}
              </Field>
            {/each}

            {#if sec.id === 'ssh'}
              <Field
                label="Default private key"
                id="set-key"
                hint={original.default_private_key_set
                  ? `Current key: ${original.default_private_key_fingerprint || 'stored'}. Used for servers without their own key.`
                  : 'Used for servers without their own key.'}
                error={fields.default_private_key}
              >
                <div class="row-wrap">
                  <KeyUpload id="set-key" bind:value={newKey} bind:filename={keyFile} onerror={(m) => (fields = { default_private_key: m })} />
                  {#if original.default_private_key_set && !newKey}
                    <button class="btn btn-sm btn-danger-ghost" type="button" onclick={() => (removeKeyOpen = true)}>
                      <Icon name="trash" size={15} /> Remove key
                    </button>
                  {/if}
                </div>
              </Field>
              {#if newKey}
                <Field label="Key passphrase" id="set-passphrase" hint="Only needed for an encrypted key." error={fields.default_key_passphrase}>
                  <PasswordInput id="set-passphrase" bind:value={passphrase} />
                </Field>
              {/if}
            {/if}
          </div>
        </section>
      {/each}

    </form>

    {#if tab === 'security'}<ApiTokens />{/if}
    {#if tab === 'backup'}<BackupRestore />{/if}

    <div class="sticky-actions" class:visible={dirty || busy}>
      {#if error}
        <span class="form-error">{error}</span>
      {:else}
        <span class="muted">Unsaved changes{dirtyLabels.length ? ` in ${dirtyLabels.join(', ')}` : ''}.</span>
      {/if}
      <button class="btn" type="button" onclick={reset} disabled={busy}>Discard</button>
      <button class="btn btn-primary" type="submit" form="settings-form" disabled={busy || !dirty}>{busy ? 'Saving…' : 'Save settings'}</button>
    </div>
  </div>

  <ConfirmDialog bind:open={removeTokenOpen} title="Remove bot token" confirmLabel="Remove" danger onconfirm={removeToken}>
    <p>The Telegram bot stops. Messages already in the chat stay there.</p>
  </ConfirmDialog>

  <ConfirmDialog bind:open={removeKeyOpen} title="Remove default private key" confirmLabel="Remove" danger onconfirm={removeKey}>
    <p>Servers without their own key will connect with a password only.</p>
  </ConfirmDialog>
{/if}
