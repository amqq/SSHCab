<script lang="ts">
  import { onMount } from 'svelte';
  import { api } from '../lib/api';
  import { link } from '../lib/router.svelte';
  import { formatBytes, formatRate, percent } from '../lib/format';
  import Icon from '../components/Icon.svelte';

  interface Dashboard {
    servers: number;
    groups: number;
    processes: number;
    templates: number;
    scripts: number;
    host: {
      cpu_percent: number;
      memory_percent: number;
      memory_used: number;
      memory_total: number;
      net_up_bps: number;
      net_down_bps: number;
      sampled_at: string;
    };
    ssh_connections: number;
    ssh_max_connections: number;
    refresh_seconds: number;
  }

  let data = $state<Dashboard | null>(null);
  let error = $state('');

  onMount(() => {
    let timer: ReturnType<typeof setTimeout> | undefined;
    let stopped = false;

    async function load() {
      try {
        data = await api.get<Dashboard>('/dashboard');
        error = '';
      } catch (e) {
        error = e instanceof Error ? e.message : 'Could not load the dashboard';
      }
      if (!stopped) {
        const every = Math.max(2, data?.refresh_seconds ?? 5) * 1000;
        timer = setTimeout(load, document.hidden ? every * 3 : every);
      }
    }
    load();
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  });

  function level(p: number) {
    return p >= 90 ? 'bad' : p >= 70 ? 'warn' : 'ok';
  }
</script>

<div class="page-header">
  <div>
    <h1>Dashboard</h1>
    <p class="muted">Overview of your inventory and the SSHCab host.</p>
  </div>
</div>

{#if error && !data}
  <p class="form-error" role="alert">{error}</p>
{:else if error}
  <p class="warn-text" role="status">Not updating: {error}. Showing the last values.</p>
{/if}

<section class="cards" aria-label="Summary">
  <a class="card stat" href="/servers" use:link>
    <span class="stat-icon"><Icon name="server" /></span>
    <span class="stat-label">Servers</span>
    <span class="stat-value">{data?.servers ?? '–'}</span>
    <span class="stat-sub">{data ? `${data.groups} ${data.groups === 1 ? 'group' : 'groups'}` : ' '}</span>
  </a>
  <a class="card stat" href="/processes" use:link>
    <span class="stat-icon"><Icon name="process" /></span>
    <span class="stat-label">Processes</span>
    <span class="stat-value">{data?.processes ?? '–'}</span>
    <span class="stat-sub">Total</span>
  </a>
  <a class="card stat" href="/templates" use:link>
    <span class="stat-icon"><Icon name="template" /></span>
    <span class="stat-label">Templates</span>
    <span class="stat-value">{data?.templates ?? '–'}</span>
    <span class="stat-sub">Saved</span>
  </a>
  <a class="card stat" href="/scripts" use:link>
    <span class="stat-icon"><Icon name="script" /></span>
    <span class="stat-label">Scripts</span>
    <span class="stat-value">{data?.scripts ?? '–'}</span>
    <span class="stat-sub">Saved</span>
  </a>
</section>

<h2 class="section-title">SSHCab host</h2>
<section class="cards" aria-label="SSHCab host metrics">
  <div class="card metric">
    <div class="metric-head"><Icon name="cpu" /> CPU</div>
    <div class="metric-value">{data ? percent(data.host.cpu_percent) : '–'}</div>
    <div class="bar"><span class="bar-fill {level(data?.host.cpu_percent ?? 0)}" style:width="{Math.min(100, data?.host.cpu_percent ?? 0)}%"></span></div>
  </div>
  <div class="card metric">
    <div class="metric-head"><Icon name="memory" /> Memory</div>
    <div class="metric-value">{data ? percent(data.host.memory_percent) : '–'}</div>
    <div class="bar"><span class="bar-fill {level(data?.host.memory_percent ?? 0)}" style:width="{Math.min(100, data?.host.memory_percent ?? 0)}%"></span></div>
    <div class="metric-sub">{data ? `${formatBytes(data.host.memory_used)} of ${formatBytes(data.host.memory_total)}` : ' '}</div>
  </div>
  <div class="card metric">
    <div class="metric-head"><Icon name="network" /> Network</div>
    <div class="metric-pair">
      <div><span class="muted">Upload</span><strong>{data ? formatRate(data.host.net_up_bps) : '–'}</strong></div>
      <div><span class="muted">Download</span><strong>{data ? formatRate(data.host.net_down_bps) : '–'}</strong></div>
    </div>
  </div>
  <div class="card metric">
    <div class="metric-head"><Icon name="link" /> Active connections</div>
    <div class="metric-value">
      {data ? data.ssh_connections : '–'}<span class="metric-of"> / {data?.ssh_max_connections ?? '–'}</span>
    </div>
    <div class="bar">
      <span
        class="bar-fill {level(data ? (data.ssh_connections / data.ssh_max_connections) * 100 : 0)}"
        style:width="{data ? Math.min(100, (data.ssh_connections / data.ssh_max_connections) * 100) : 0}%"
      ></span>
    </div>
    <div class="metric-sub">Open SSH connections</div>
  </div>
</section>
