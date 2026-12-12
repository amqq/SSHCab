<script lang="ts">
  import { onMount } from 'svelte';
  import { api, type Server } from '../../lib/api';
  import { formatBytes, formatDate, relativeTime } from '../../lib/format';
  import Icon from '../../components/Icon.svelte';
  import CopyButton from '../../components/CopyButton.svelte';

  // The Server Info box: facts collected over SSH when the server was added
  // or on Refresh. Servers added before this existed are collected the first
  // time the box is shown.
  let { server, onupdate }: { server: Server; onupdate: (s: Server) => void } = $props();

  let busy = $state(false);
  let error = $state('');
  let info = $derived(server.system_info);

  async function refresh() {
    busy = true;
    error = '';
    try {
      onupdate(await api.post<Server>(`/servers/${server.id}/system-info`));
    } catch (e) {
      error = e instanceof Error ? e.message : 'Could not read the server information';
    } finally {
      busy = false;
    }
  }

  onMount(() => {
    if (!server.system_info) refresh();
  });

  function uptime(s: number): string {
    const d = Math.floor(s / 86400);
    const h = Math.floor((s % 86400) / 3600);
    const m = Math.floor((s % 3600) / 60);
    return d ? `${d}d ${h}h ${m}m` : h ? `${h}h ${m}m` : `${m}m`;
  }

  let byInterface = $derived.by(() => {
    const groups = new Map<string, { family: string; address: string; prefix?: number; scope?: string }[]>();
    for (const a of info?.addresses ?? []) {
      const k = a.interface || 'Interface not reported';
      groups.set(k, [...(groups.get(k) ?? []), a]);
    }
    return [...groups.entries()];
  });
</script>

<div class="card server-info">
  <div class="card-title-row">
    <h2 class="card-title">Server info</h2>
    <span class="muted">{info ? `collected ${relativeTime(server.system_info_at)}` : ''}</span>
    <button class="btn btn-sm" type="button" onclick={refresh} disabled={busy}>
      <Icon name="refresh" size={14} /> {busy ? 'Collecting…' : 'Refresh'}
    </button>
  </div>
  {#if error}<p class="form-error">{error}</p>{/if}
  {#if !info}
    {#if busy}<p class="muted">Reading system information over SSH…</p>{:else if !error}<p class="muted">No information collected yet.</p>{/if}
  {:else}
    <div class="info-grid">
      <dl class="kv">
        <dt>Operating system</dt><dd>{info.os || '—'}</dd>
        <dt>Kernel</dt><dd>{[info.kernel_name, info.kernel].filter(Boolean).join(' ') || '—'}</dd>
        <dt>Architecture</dt><dd>{info.arch || '—'}</dd>
        <dt>Virtualization</dt><dd>{info.virtualization || '—'}</dd>
        <dt>Hostname</dt><dd>{info.hostname || '—'}{#if info.fqdn}<span class="muted">&nbsp;({info.fqdn})</span>{/if}</dd>
        <dt>Timezone</dt><dd>{info.timezone || '—'}</dd>
        <dt>Uptime</dt><dd>{info.uptime_seconds ? uptime(info.uptime_seconds) : '—'}</dd>
        <dt>Last boot</dt><dd>{info.booted_at && !info.booted_at.startsWith('0001') ? formatDate(info.booted_at) : '—'}</dd>
        <dt>SSH server</dt><dd>{info.ssh_server || '—'}</dd>
      </dl>
      <dl class="kv">
        <dt>CPU</dt><dd>{info.cpu_model || '—'}</dd>
        <dt>Cores</dt><dd>{info.cpu_cores || '—'}{info.cpu_sockets > 1 ? ` on ${info.cpu_sockets} sockets` : ''}</dd>
        <dt>Memory</dt><dd>{info.memory_total ? formatBytes(info.memory_total) : '—'}</dd>
        <dt>Swap</dt><dd>{info.swap_total ? formatBytes(info.swap_total) : 'None'}</dd>
        <dt>Disk capacity</dt>
        <dd>{info.disk_total ? `${formatBytes(info.disk_total)} (${formatBytes(info.disk_used)} used)` : '—'}</dd>
        {#each info.disks as d}
          <dt class="sub-dt"><code>{d.mount}</code></dt><dd class="muted">{formatBytes(d.total)} · {d.device}</dd>
        {/each}
      </dl>
    </div>
    <h3 class="small-title">IP addresses</h3>
    {#if byInterface.length === 0}
      <p class="muted">No addresses reported.</p>
    {:else}
      <div class="ip-list">
        {#each byInterface as [iface, addrs]}
          <div class="ip-iface">
            <span class="ip-iface-name" class:muted={iface === 'Interface not reported'}>{iface}</span>
            <ul>
              {#each addrs as a}
                <li>
                  <code>{a.address}{a.prefix ? `/${a.prefix}` : ''}</code>
                  <span class="badge">{a.family === 'ipv6' ? 'IPv6' : 'IPv4'}</span>
                  {#if a.scope && a.scope !== 'global'}<span class="muted">{a.scope}</span>{/if}
                  <CopyButton value={a.address} label="Copy {a.address}" />
                </li>
              {/each}
            </ul>
          </div>
        {/each}
      </div>
    {/if}
  {/if}
</div>
