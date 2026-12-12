<script lang="ts">
  import { onMount } from 'svelte';
  import { api, ApiError, type Group, type Server } from '../lib/api';
  import { router, link } from '../lib/router.svelte';
  import { formatDate, relativeTime } from '../lib/format';
  import { toasts } from '../lib/toast.svelte';
  import Icon from '../components/Icon.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import ConfirmDialog from '../components/ConfirmDialog.svelte';
  import CopyButton from '../components/CopyButton.svelte';
  import EditServerDialog from './servers/EditServerDialog.svelte';
  import CredentialsDialog from './servers/CredentialsDialog.svelte';
  import ServerOperations from './servers/ServerOperations.svelte';
  import ServerInfoCard from './servers/ServerInfoCard.svelte';
  import CountryFlag from '../components/CountryFlag.svelte';
  import { countryName } from '../lib/countries';
  import ServerMonitoring from './servers/ServerMonitoring.svelte';
  import LiveTerminal from './servers/LiveTerminal.svelte';
  import FileManager from './servers/FileManager.svelte';

  let { id }: { id: number } = $props();

  let server = $state<Server | null>(null);
  let groups = $state<Group[]>([]);
  let notFound = $state(false);
  let error = $state('');

  const tabs = [
    { id: 'info', label: 'Information' },
    { id: 'monitoring', label: 'Monitoring' },
    { id: 'operations', label: 'Completed operations' },
    { id: 'active', label: 'Active processes' },
    { id: 'terminal', label: 'Live terminal' },
    { id: 'files', label: 'File manager' },
  ];
  let tab = $state(router.query('tab') ?? 'info');

  let editOpen = $state(false);
  let credOpen = $state(false);
  let deleteOpen = $state(false);
  let resetOpen = $state(false);

  async function load() {
    try {
      [server, groups] = await Promise.all([api.get<Server>(`/servers/${id}`), api.get<Group[]>('/groups')]);
    } catch (e) {
      if (e instanceof ApiError && e.status === 404) notFound = true;
      else error = e instanceof Error ? e.message : 'Could not load the server';
    }
  }

  onMount(load);

  function selectTab(t: string) {
    tab = t;
    router.navigate(t === 'info' ? `/servers/${id}` : `/servers/${id}?tab=${t}`, true);
  }

  function tabKey(e: KeyboardEvent, i: number) {
    if (e.key !== 'ArrowRight' && e.key !== 'ArrowLeft') return;
    const next = (i + (e.key === 'ArrowRight' ? 1 : tabs.length - 1)) % tabs.length;
    selectTab(tabs[next].id);
    document.getElementById(`tab-${tabs[next].id}`)?.focus();
  }

  async function remove() {
    await api.del(`/servers/${id}`);
    toasts.success('Server deleted');
    router.navigate('/servers');
  }

  async function resetHostKey() {
    await api.post(`/servers/${id}/reset-host-key`);
    toasts.success('Host key reset. The next connection stores the new key.');
    await load();
  }
</script>

<a class="back-link" href="/servers" use:link><Icon name="back" size={16} /> Servers</a>

{#if notFound}
  <EmptyState icon="server" title="Server not found">
    <p>It may have been deleted.</p>
  </EmptyState>
{:else if error}
  <p class="form-error" role="alert">{error}</p>
{:else if !server}
  <div class="table-skeleton" aria-busy="true"></div>
{:else}
  <div class="page-header">
    <div>
      <h1>{server.name}</h1>
      <p class="muted head-ip"><code>{server.host}:{server.port}</code><CopyButton value={server.host} label="Copy IP address" /> · {server.group_name}</p>
    </div>
    <div class="actions">
      <a class="btn" href="/processes/new?server={id}" use:link><Icon name="process" /> Run process</a>
      <button class="btn" type="button" onclick={() => (credOpen = true)}><Icon name="key" /> Connection details</button>
      <button class="btn" type="button" onclick={() => (editOpen = true)}><Icon name="edit" /> Edit</button>
      <button class="btn btn-danger-ghost" type="button" onclick={() => (deleteOpen = true)}><Icon name="trash" /> Delete</button>
    </div>
  </div>

  <div class="tabs" role="tablist" aria-label="Server sections">
    {#each tabs as t, i}
      <button
        id="tab-{t.id}"
        role="tab"
        type="button"
        aria-selected={tab === t.id}
        aria-controls="panel-{t.id}"
        tabindex={tab === t.id ? 0 : -1}
        class:active={tab === t.id}
        onclick={() => selectTab(t.id)}
        onkeydown={(e) => tabKey(e, i)}
      >
        {t.label}
      </button>
    {/each}
  </div>

  <div id="panel-{tab}" role="tabpanel" aria-labelledby="tab-{tab}" class="tab-panel">
    {#if tab === 'info'}
      <ServerInfoCard {server} onupdate={(s) => (server = s)} />
      <div class="detail-grid">
        <div class="card">
          <h2 class="card-title">Inventory</h2>
          <dl class="kv">
            <dt>Name</dt><dd>{server.name}</dd>
            <dt>Hostname</dt><dd>{server.hostname || '—'}</dd>
            <dt>Group</dt><dd>{server.group_name}</dd>
            <dt>Datacenter / ISP</dt><dd>{server.datacenter}</dd>
            <dt>Location</dt>
            <dd>
              {#if server.country === 'NA' && server.city === 'NA'}NA{:else}
                <CountryFlag country={server.country} /> {countryName(server.country)}{#if server.city && server.city !== 'NA'}, {server.city}{/if}
              {/if}
            </dd>
            <dt>Added</dt><dd>{formatDate(server.created_at)}</dd>
            <dt>Last updated</dt><dd>{formatDate(server.updated_at)}</dd>
          </dl>
        </div>
        <div class="card">
          <h2 class="card-title">Connection</h2>
          <dl class="kv">
            <dt>IP address</dt><dd><code>{server.host}</code> <CopyButton value={server.host} label="Copy IP address" /></dd>
            <dt>SSH port</dt><dd>{server.port}</dd>
            <dt>SSH username</dt><dd>{server.username}</dd>
            <dt>Password</dt><dd>{server.has_password ? 'Stored' : 'None'}</dd>
            <dt>Private key</dt>
            <dd>
              {#if server.has_private_key}
                <code class="wrap">{server.key_fingerprint || 'Stored'}</code>
              {:else}
                <span class="muted">Default key from Settings (if set)</span>
              {/if}
            </dd>
            <dt>Last successful connection</dt>
            <dd title={formatDate(server.last_connected_at)}>{relativeTime(server.last_connected_at)}</dd>
          </dl>
        </div>
        <div class="card">
          <h2 class="card-title">Host key</h2>
          {#if server.host_key_fingerprint}
            <p><code class="wrap">{server.host_key_fingerprint}</code></p>
            <p class="field-hint">Stored on the first connection. SSHCab refuses to connect if the server presents a different key.</p>
            <button class="btn btn-sm" type="button" onclick={() => (resetOpen = true)}><Icon name="refresh" size={15} /> Reset host key</button>
          {:else}
            <p class="muted">No host key stored. The key is saved on the next successful connection.</p>
          {/if}
        </div>
      </div>
    {:else if tab === 'operations'}
      <ServerOperations serverId={id} mode="done" />
    {:else if tab === 'active'}
      <ServerOperations serverId={id} mode="active" />
    {:else if tab === 'monitoring'}
      <ServerMonitoring serverId={id} />
    {:else if tab === 'terminal'}
      <LiveTerminal serverId={id} serverName={server.name} />
    {:else if tab === 'files'}
      <FileManager serverId={id} />
    {/if}
  </div>

  <EditServerDialog
    bind:open={editOpen}
    {server}
    {groups}
    onsaved={(s) => {
      server = s;
      toasts.success('Server updated');
    }}
  />
  <CredentialsDialog bind:open={credOpen} {server} />
  <ConfirmDialog bind:open={deleteOpen} title="Delete server" confirmLabel="Delete" danger onconfirm={remove}>
    <p>Delete <strong>{server.name}</strong> ({server.host})? Nothing is changed on the server itself.</p>
  </ConfirmDialog>
  <ConfirmDialog bind:open={resetOpen} title="Reset host key" confirmLabel="Reset host key" onconfirm={resetHostKey}>
    <p>
      Forget the stored host key of <strong>{server.name}</strong>? The next connection accepts whatever key the server presents.
      Only do this if you know why the key changed (for example after reinstalling the server).
    </p>
  </ConfirmDialog>
{/if}
