<script lang="ts">
  import { onMount } from 'svelte';
  import { api, ApiError } from '../../lib/api';
  import { formatDate, relativeTime } from '../../lib/format';
  import { toasts } from '../../lib/toast.svelte';
  import Icon from '../../components/Icon.svelte';
  import Field from '../../components/Field.svelte';
  import CopyButton from '../../components/CopyButton.svelte';
  import ConfirmDialog from '../../components/ConfirmDialog.svelte';

  // Admin API tokens: created here (only from a panel login) and used as
  // "Authorization: Bearer <token>". The token is shown once.
  interface Token {
    id: number;
    name: string;
    prefix: string;
    created_at: string;
    expires_at: string;
    last_used_at: string | null;
    last_used_ip: string;
  }

  const durations = [
    { days: 1, label: '1 day' },
    { days: 7, label: '7 days' },
    { days: 30, label: '30 days' },
    { days: 90, label: '90 days' },
    { days: 365, label: '1 year' },
    { days: 0, label: 'Custom…' },
  ];

  let tokens = $state<Token[] | null>(null);
  let loadError = $state('');
  let name = $state('');
  let preset = $state(30);
  let customDays = $state(14);
  let busy = $state(false);
  let fields = $state<Record<string, string>>({});
  let created = $state<{ token: string; info: Token } | null>(null);
  let removing = $state<Token | null>(null);
  let removeOpen = $state(false);

  let days = $derived(preset || Number(customDays));
  let expiresOn = $derived(Number.isFinite(days) && days > 0 ? formatDate(new Date(Date.now() + days * 86400e3).toISOString()) : '');
  const now = () => Date.now();

  async function load() {
    try {
      tokens = await api.get<Token[]>('/tokens');
      loadError = '';
    } catch (e) {
      loadError = e instanceof Error ? e.message : 'Could not load the tokens';
    }
  }
  onMount(load);

  async function create(e: SubmitEvent) {
    e.preventDefault();
    fields = {};
    if (!name.trim()) {
      fields = { name: 'Give the token a name, for example where it is used' };
      return;
    }
    busy = true;
    try {
      created = await api.post<{ token: string; info: Token }>('/tokens', { name: name.trim(), days });
      name = '';
      await load();
    } catch (err) {
      if (err instanceof ApiError) {
        fields = err.fields;
        if (!Object.keys(err.fields).length) toasts.error(err.message);
      } else toasts.error('Could not create the token');
    } finally {
      busy = false;
    }
  }

  async function remove() {
    if (!removing) return;
    await api.del(`/tokens/${removing.id}`);
    toasts.success(`Token ${removing.name} deleted`);
    if (created?.info.id === removing.id) created = null;
    await load();
  }

  function status(t: Token) {
    const left = new Date(t.expires_at).getTime() - now();
    if (left <= 0) return { cls: 'badge-bad', text: 'Expired' };
    if (left < 3 * 86400e3) return { cls: 'badge-warn', text: 'Expires soon' };
    return { cls: 'badge-ok', text: 'Active' };
  }
</script>

<section class="card settings-section tokens-section" aria-labelledby="tokens-title">
  <div class="settings-head">
    <h2 class="card-title" id="tokens-title">API tokens</h2>
    <p class="muted">
      Let scripts and tools call the SSHCab API as the admin, with <code>Authorization: Bearer &lt;token&gt;</code>. A token has full admin
      access until it expires or is deleted. Tokens can only be managed here, after logging in.
    </p>
  </div>
  <div class="tokens">
    {#if created}
      <div class="token-created" role="status">
        <p><strong>Token “{created.info.name}” created.</strong> Copy it now: it is not shown again.</p>
        <div class="token-value">
          <code>{created.token}</code>
          <CopyButton value={created.token} label="Copy token" />
        </div>
        <p class="muted">Expires {formatDate(created.info.expires_at)}.</p>
        <button class="btn btn-sm" type="button" onclick={() => (created = null)}>Done</button>
      </div>
    {/if}

    <form class="token-form" onsubmit={create} novalidate>
      <Field label="Name" id="tok-name" error={fields.name} hint="Where the token is used, for example “CI deploy”.">
        <input id="tok-name" bind:value={name} maxlength="64" placeholder="CI deploy" autocomplete="off" />
      </Field>
      <Field label="Valid for" id="tok-days" error={fields.days} hint={expiresOn ? `Expires ${expiresOn}` : 'Choose how long the token works.'}>
        <div class="token-duration">
          <select id="tok-days" bind:value={preset}>
            {#each durations as d}<option value={d.days}>{d.label}</option>{/each}
          </select>
          {#if preset === 0}
            <input type="number" min="1" max="3650" bind:value={customDays} aria-label="Days" />
            <span class="muted">days</span>
          {/if}
        </div>
      </Field>
      <div class="token-submit">
        <button class="btn btn-primary" type="submit" disabled={busy}>
          {#if busy}<span class="spinner" aria-hidden="true"></span> Creating…{:else}<Icon name="key" size={15} /> Create token{/if}
        </button>
      </div>
    </form>

    {#if loadError}
      <p class="form-error">{loadError}</p>
    {:else if !tokens}
      <div class="table-skeleton token-skeleton" aria-busy="true"></div>
    {:else if tokens.length === 0}
      <p class="muted">No tokens yet.</p>
    {:else}
      <div class="table-wrap">
        <table class="table">
          <thead>
            <tr>
              <th>Name</th>
              <th class="hide-sm">Token</th>
              <th>Status</th>
              <th class="hide-sm">Expires</th>
              <th class="hide-md">Last used</th>
              <th class="col-actions"><span class="visually-hidden">Actions</span></th>
            </tr>
          </thead>
          <tbody>
            {#each tokens as t (t.id)}
              {@const st = status(t)}
              <tr>
                <td><div class="cell-main">{t.name}</div><div class="cell-sub">Created {formatDate(t.created_at)}</div></td>
                <td class="hide-sm"><code>{t.prefix}…</code></td>
                <td><span class="badge {st.cls}">{st.text}</span></td>
                <td class="hide-sm">{formatDate(t.expires_at)}</td>
                <td class="hide-md" title={t.last_used_ip ? `From ${t.last_used_ip}` : undefined}>
                  {relativeTime(t.last_used_at)}{#if t.last_used_ip}<span class="muted"> · {t.last_used_ip}</span>{/if}
                </td>
                <td class="col-actions">
                  <button class="icon-btn danger" type="button" title="Delete" aria-label="Delete token {t.name}" onclick={() => { removing = t; removeOpen = true; }}>
                    <Icon name="trash" size={16} />
                  </button>
                </td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    {/if}
  </div>
</section>

<ConfirmDialog bind:open={removeOpen} title="Delete API token" confirmLabel="Delete token" danger onconfirm={remove}>
  <p>Delete <strong>{removing?.name}</strong>? Anything using it stops working at once.</p>
</ConfirmDialog>
