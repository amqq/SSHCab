<script lang="ts">
  import { onMount } from 'svelte';
  import { formatBytes, formatRate, percent } from '../../lib/format';
  import Icon from '../../components/Icon.svelte';
  import LineChart from '../../components/LineChart.svelte';

  // Live resource metrics. SSHCab polls the server over one SSH connection
  // only while this tab is open.
  let { serverId }: { serverId: number } = $props();

  interface Disk {
    mount: string;
    device: string;
    total: number;
    used: number;
    percent: number;
  }
  interface Sample {
    at: string;
    cpu_percent: number;
    cpus: number;
    memory_total: number;
    memory_used: number;
    memory_percent: number;
    swap_total: number;
    swap_used: number;
    load1: number;
    load5: number;
    load15: number;
    processes: number;
    uptime_seconds: number;
    net_rx_bps: number;
    net_tx_bps: number;
    disks: Disk[];
  }

  const HISTORY = 60;
  let samples = $state<Sample[]>([]);
  let status = $state<'connecting' | 'live' | 'error'>('connecting');
  let error = $state('');
  let last = $derived(samples[samples.length - 1]);

  let ws: WebSocket | null = null;
  let retry: ReturnType<typeof setTimeout> | undefined;
  let stopped = false;

  function connect() {
    // Retry (button or timer) replaces the current socket instead of adding one.
    clearTimeout(retry);
    const old = ws;
    ws = null;
    old?.close();
    status = 'connecting';
    error = '';
    const proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
    const sock = new WebSocket(`${proto}//${location.host}/api/servers/${serverId}/monitor`);
    ws = sock;
    sock.onmessage = (m) => {
      let ev;
      try {
        ev = JSON.parse(m.data);
      } catch {
        return;
      }
      if (ev.type === 'sample') {
        status = 'live';
        samples = [...samples.slice(-(HISTORY - 1)), ev.sample];
      } else if (ev.type === 'error') {
        status = 'error';
        error = ev.message;
      }
    };
    sock.onclose = () => {
      if (stopped || ws !== sock) return;
      if (status !== 'error') {
        status = 'error';
        error = 'Disconnected';
      }
      // Lost connections recover on their own; configuration errors need a click.
      if (error.startsWith('Lost') || error === 'Disconnected') retry = setTimeout(connect, 5000);
    };
  }

  onMount(() => {
    connect();
    return () => {
      stopped = true;
      clearTimeout(retry);
      ws?.close();
    };
  });

  function uptime(s: number): string {
    const d = Math.floor(s / 86400);
    const h = Math.floor((s % 86400) / 3600);
    const m = Math.floor((s % 3600) / 60);
    return d ? `${d}d ${h}h` : h ? `${h}h ${m}m` : `${m}m`;
  }
  function level(p: number) {
    return p >= 90 ? 'bad' : p >= 70 ? 'warn' : 'ok';
  }
</script>

<div class="monitor-bar">
  {#if status === 'live'}
    <span class="badge badge-ok"><span class="pulse"></span> Live</span>
  {:else if status === 'connecting'}
    <span class="badge badge-info">Connecting…</span>
  {:else}
    <span class="badge badge-bad">Not updating</span>
    <span class="bad-text">{error}</span>
    <button class="btn btn-sm" type="button" onclick={connect}><Icon name="refresh" size={14} /> Retry</button>
  {/if}
  <span class="muted">Polled over SSH while this tab is open. The interval is set in Settings, under Monitoring.</span>
</div>

{#if !last}
  {#if status !== 'error'}<div class="table-skeleton" aria-busy="true"></div>{/if}
{:else}
  <section class="cards" aria-label="Current values">
    <div class="card metric">
      <div class="metric-head"><Icon name="cpu" /> CPU</div>
      <div class="metric-value">{percent(last.cpu_percent)}</div>
      <div class="bar"><span class="bar-fill {level(last.cpu_percent)}" style:width="{last.cpu_percent}%"></span></div>
      <div class="metric-sub">{last.cpus} cores · load {last.load1.toFixed(2)} / {last.load5.toFixed(2)} / {last.load15.toFixed(2)}</div>
    </div>
    <div class="card metric">
      <div class="metric-head"><Icon name="memory" /> Memory</div>
      <div class="metric-value">{percent(last.memory_percent)}</div>
      <div class="bar"><span class="bar-fill {level(last.memory_percent)}" style:width="{last.memory_percent}%"></span></div>
      <div class="metric-sub">
        {formatBytes(last.memory_used)} of {formatBytes(last.memory_total)}{last.swap_total ? ` · swap ${formatBytes(last.swap_used)} of ${formatBytes(last.swap_total)}` : ''}
      </div>
    </div>
    <div class="card metric">
      <div class="metric-head"><Icon name="network" /> Network</div>
      <div class="metric-pair">
        <div><span class="muted">Download</span><strong>{formatRate(last.net_rx_bps)}</strong></div>
        <div><span class="muted">Upload</span><strong>{formatRate(last.net_tx_bps)}</strong></div>
      </div>
    </div>
    <div class="card metric">
      <div class="metric-head"><Icon name="server" /> System</div>
      <div class="metric-value">{uptime(last.uptime_seconds)}</div>
      <div class="metric-sub">uptime · {last.processes} processes</div>
    </div>
  </section>

  <div class="detail-grid monitor-charts">
    <div class="card">
      <h2 class="card-title">CPU and memory</h2>
      <LineChart
        label="CPU and memory usage over time"
        max={100}
        format={(v) => percent(v)}
        series={[
          { name: 'CPU', values: samples.map((s) => s.cpu_percent), color: 'var(--primary)' },
          { name: 'Memory', values: samples.map((s) => s.memory_percent), color: 'var(--warn)' },
        ]}
      />
    </div>
    <div class="card">
      <h2 class="card-title">Network</h2>
      <LineChart
        label="Network traffic over time"
        format={(v) => formatRate(v)}
        series={[
          { name: 'Download', values: samples.map((s) => s.net_rx_bps), color: 'var(--ok)' },
          { name: 'Upload', values: samples.map((s) => s.net_tx_bps), color: 'var(--primary)' },
        ]}
      />
    </div>
  </div>

  <div class="card">
    <h2 class="card-title">Disks</h2>
    {#if last.disks.length === 0}
      <p class="muted">No disks reported.</p>
    {:else}
      <table class="table disk-table">
        <thead><tr><th>Mount</th><th class="hide-sm">Device</th><th>Used</th><th class="col-disk">Usage</th></tr></thead>
        <tbody>
          {#each last.disks as d (d.device + d.mount)}
            <tr>
              <td><code>{d.mount}</code></td>
              <td class="hide-sm muted">{d.device}</td>
              <td>{formatBytes(d.used)} of {formatBytes(d.total)}</td>
              <td>
                <div class="progress-cell">
                  <div class="bar"><span class="bar-fill {level(d.percent)}" style:width="{d.percent}%"></span></div>
                  <span class="muted">{percent(d.percent)}</span>
                </div>
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    {/if}
  </div>
{/if}
