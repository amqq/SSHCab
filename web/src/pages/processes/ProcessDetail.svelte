<script lang="ts">
  import { onMount } from 'svelte';
  import { api } from '../../lib/api';
  import { router, link } from '../../lib/router.svelte';
  import { formatDate, formatBytes } from '../../lib/format';
  import { toasts } from '../../lib/toast.svelte';
  import { openProcessStream, processName, type ProcessView, type TargetView } from '../../lib/stream';
  import Icon from '../../components/Icon.svelte';
  import StatusBadge from '../../components/StatusBadge.svelte';
  import EmptyState from '../../components/EmptyState.svelte';
  import ConfirmDialog from '../../components/ConfirmDialog.svelte';
  import Flowchart from '../../components/template/LazyFlowchart.svelte';
  import type { Lookup } from '../../lib/templates';

  function snapshotLookup(t: any): Lookup {
    const scripts = new Map<number, string>();
    const files = new Map<number, string>();
    for (const [id, sc] of Object.entries(t?.scripts ?? {})) scripts.set(Number(id), (sc as any).name);
    for (const [id, f] of Object.entries(t?.files ?? {})) files.set(Number(id), (f as any).name);
    return { scripts, files };
  }

  let { id }: { id: number } = $props();

  interface Group {
    hash: string;
    text: string;
    count: number;
    target_ids: number[];
  }

  let proc = $state<ProcessView | null>(null);
  let targets = $state<TargetView[]>([]);
  let groups = $state<{ outputs: Group[]; errors: Group[] }>({ outputs: [], errors: [] });
  let notFound = $state(false);
  let tab = $state(router.query('tab') ?? 'live');
  let cancelOpen = $state(false);
  let deleteOpen = $state(false);

  async function removeProcess() {
    await api.del(`/processes/${id}`);
    toasts.success('Process deleted from history');
    router.navigate('/processes/history');
  }
  let expanded = $state<string | null>(null);

  const typeLabels: Record<string, string> = {
    command: 'Command Runner',
    script: 'Script Runner',
    template: 'Template Runner',
    upload: 'File Uploader',
  };

  let groupTimer: ReturnType<typeof setTimeout> | undefined;
  let groupSeq = 0;
  function loadGroups(delay = 0) {
    clearTimeout(groupTimer);
    groupTimer = setTimeout(async () => {
      const mine = ++groupSeq;
      try {
        const g = await api.get<typeof groups>(`/processes/${id}/groups`);
        if (mine === groupSeq) groups = g; // an older, slower response must not win
      } catch {
        /* shown on next update */
      }
    }, delay);
  }

  onMount(() => {
    const stream = openProcessStream(id, null, (ev) => {
      if (ev.type === 'error') notFound = true;
      if (ev.type === 'snapshot') {
        proc = ev.process ?? null;
        targets = ev.targets ?? [];
        loadGroups();
        if (proc && proc.status !== 'running' && !router.query('tab')) tab = 'configured';
      }
      if (ev.type === 'process' && ev.process) {
        const wasRunning = proc?.status === 'running';
        proc = { ...ev.process, config: proc?.config ?? ev.process.config, targets: proc?.targets ?? ev.process.targets };
        if (wasRunning && ev.process.status !== 'running') {
          loadGroups();
          if (tab === 'live' && !router.query('tab')) tab = 'configured';
        }
      }
      if (ev.type === 'target' && ev.target) {
        const i = targets.findIndex((t) => t.id === ev.target!.id);
        if (i >= 0) targets[i] = ev.target;
        if (['succeeded', 'failed'].includes(ev.target.status)) loadGroups(400);
      }
    });
    return () => {
      stream.close();
      clearTimeout(groupTimer);
    };
  });

  let liveTargets = $derived(targets.filter((t) => t.status === 'running' || t.status === 'pending'));
  let doneTargets = $derived(targets.filter((t) => t.status !== 'running' && t.status !== 'pending'));
  let pending = $derived(targets.filter((t) => t.status === 'pending').length);

  function selectTab(t: string) {
    tab = t;
    router.navigate(`/processes/${id}?tab=${t}`, true);
  }

  function openShell(t: TargetView) {
    router.navigate(`/processes/${id}/servers/${t.id}`);
  }

  function rowKey(e: KeyboardEvent, t: TargetView) {
    if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault();
      openShell(t);
    }
  }

  async function cancel() {
    await api.post(`/processes/${id}/cancel`);
    toasts.info('Stopping the process…');
  }

  function serverName(tid: number) {
    return targets.find((t) => t.id === tid)?.server_name ?? `#${tid}`;
  }

  function duration(t: { started_at: string | null; ended_at: string | null }) {
    if (!t.started_at) return '—';
    const end = t.ended_at ? new Date(t.ended_at).getTime() : Date.now();
    const s = Math.max(0, Math.round((end - new Date(t.started_at).getTime()) / 1000));
    return s < 60 ? `${s}s` : `${Math.floor(s / 60)}m ${s % 60}s`;
  }
</script>

<a class="back-link" href={proc?.status === 'running' || !proc ? '/processes' : '/processes/history'} use:link>
  <Icon name="back" size={16} /> Processes
</a>

{#if notFound}
  <EmptyState icon="process" title="Process not found" />
{:else if !proc}
  <div class="table-skeleton" aria-busy="true"></div>
{:else}
  <div class="page-header">
    <div>
      <h1>{processName(proc)}</h1>
      <p class="muted">{typeLabels[proc.type]} · {proc.target_label} · started {formatDate(proc.started_at)}</p>
    </div>
    <div class="actions">
      <StatusBadge status={proc.status} />
      <a class="btn" href="/processes/new?clone={proc.id}" use:link><Icon name="clone" /> Clone</a>
      {#if proc.status === 'running'}
        <button class="btn btn-danger-ghost" type="button" onclick={() => (cancelOpen = true)}><Icon name="x" /> Cancel process</button>
      {:else}
        <button class="btn btn-danger-ghost" type="button" onclick={() => (deleteOpen = true)}><Icon name="trash" /> Delete</button>
      {/if}
    </div>
  </div>

  <div class="card progress-card">
    <div class="progress-head">
      <strong>{proc.percent}%</strong>
      <span class="muted">{proc.done} of {proc.total} servers finished</span>
    </div>
    <div class="bar bar-lg">
      <span class="bar-fill {proc.failed ? 'warn' : 'ok'}" style:width="{proc.percent}%"></span>
    </div>
    <div class="counts">
      <span><span class="dot ok"></span>{proc.succeeded} succeeded</span>
      <span><span class="dot bad"></span>{proc.failed} failed</span>
      <span><span class="dot info"></span>{proc.running} running</span>
      <span><span class="dot muted"></span>{pending} pending</span>
      {#if proc.skipped}<span><span class="dot muted"></span>{proc.skipped} skipped</span>{/if}
    </div>
    {#if proc.error}<p class="process-error">{proc.error}</p>{/if}
  </div>

  <div class="tabs" role="tablist" aria-label="Process sections">
    {#each [['info', 'Process information'], ['live', 'Live status'], ['configured', `Configured (${doneTargets.length})`]] as [t, label]}
      <button role="tab" type="button" aria-selected={tab === t} class:active={tab === t} onclick={() => selectTab(t)}>{label}</button>
    {/each}
  </div>

  {#snippet uniqueGroups()}
    <div class="detail-grid">
      <div class="card">
        <h2 class="card-title">Unique errors <span class="muted">({groups.errors.length})</span></h2>
        {#if groups.errors.length === 0}
          <p class="muted">No errors{proc?.status === 'running' ? ' so far' : ''}.</p>
        {/if}
        {#each groups.errors as g (g.hash)}
          <div class="group">
            <button type="button" class="group-head" onclick={() => (expanded = expanded === g.hash ? null : g.hash)} aria-expanded={expanded === g.hash}>
              <span class="badge badge-bad">{g.count} {g.count === 1 ? 'server' : 'servers'}</span>
              <span class="muted">{expanded === g.hash ? 'Hide servers' : 'Show servers'}</span>
            </button>
            <pre class="code-block stderr">{g.text}</pre>
            {#if expanded === g.hash}
              <div class="group-servers">
                {#each g.target_ids as tid}<a href="/processes/{id}/servers/{tid}" use:link>{serverName(tid)}</a>{/each}
              </div>
            {/if}
          </div>
        {/each}
      </div>
      <div class="card">
        <h2 class="card-title">Unique output <span class="muted">({groups.outputs.length})</span></h2>
        {#if groups.outputs.length === 0}
          <p class="muted">No successful output{proc?.status === 'running' ? ' yet' : ''}.</p>
        {/if}
        {#each groups.outputs as g (g.hash)}
          <div class="group">
            <button type="button" class="group-head" onclick={() => (expanded = expanded === g.hash ? null : g.hash)} aria-expanded={expanded === g.hash}>
              <span class="badge badge-ok">{g.count} {g.count === 1 ? 'server' : 'servers'}</span>
              <span class="muted">{expanded === g.hash ? 'Hide servers' : 'Show servers'}</span>
            </button>
            <pre class="code-block">{g.text || '(no output)'}</pre>
            {#if expanded === g.hash}
              <div class="group-servers">
                {#each g.target_ids as tid}<a href="/processes/{id}/servers/{tid}" use:link>{serverName(tid)}</a>{/each}
              </div>
            {/if}
          </div>
        {/each}
      </div>
    </div>
  {/snippet}

  {#if tab === 'info'}
    {@const cfg = proc.config ?? {}}
    <div class="detail-grid">
      <div class="card">
        <h2 class="card-title">Setup</h2>
        <dl class="kv">
          <dt>Type</dt><dd>{typeLabels[proc.type]}</dd>
          <dt>Servers</dt><dd>{proc.total}</dd>
          {#if proc.targets?.groups?.length}<dt>Groups</dt><dd>{proc.targets.groups.map((g) => g.name).join(', ')}</dd>{/if}
          {#if proc.targets?.servers?.length}<dt>Selected servers</dt><dd>{proc.targets.servers.map((s) => s.name).join(', ')}</dd>{/if}
          <dt>Concurrency</dt><dd>{proc.concurrency}</dd>
          <dt>If a server fails</dt><dd>{proc.on_error === 'stop' ? 'Stop the process' : 'Continue with the remaining servers'}</dd>
          <dt>Step timeout</dt><dd>{cfg.step_timeout ? `${Math.round(cfg.step_timeout / 1e9)}s` : 'None'}</dd>
          <dt>Started</dt><dd>{formatDate(proc.started_at)}</dd>
          <dt>Ended</dt><dd>{proc.ended_at ? formatDate(proc.ended_at) : '—'}</dd>
          <dt>Status</dt><dd><StatusBadge status={proc.status} /></dd>
        </dl>
      </div>
      <div class="card">
        <h2 class="card-title">{proc.type === 'command' ? 'Commands' : proc.type === 'script' ? 'Script' : proc.type === 'template' ? 'Template' : 'File'}</h2>
        {#if cfg.command}
          <pre class="code-block">{cfg.command.commands}</pre>
        {:else if cfg.script}
          <dl class="kv">
            <dt>Name</dt><dd>{cfg.script.name}</dd>
            <dt>Source</dt><dd>{cfg.script.source_type === 'body' ? 'Script body' : 'Single command'}</dd>
            <dt>Inputs</dt><dd>{cfg.script.inputs?.length ?? 0}</dd>
          </dl>
          {#if cfg.script.pre_install?.length}<h3 class="small-title">Pre-install</h3><pre class="code-block">{cfg.script.pre_install.join('\n')}</pre>{/if}
          <h3 class="small-title">Installation</h3>
          <pre class="code-block">{cfg.script.source_type === 'body' ? cfg.script.body : cfg.script.install_command}</pre>
          {#if cfg.script.post_install?.length}<h3 class="small-title">Post-install</h3><pre class="code-block">{cfg.script.post_install.join('\n')}</pre>{/if}
        {:else if cfg.template}
          <p><strong>{cfg.template.name}</strong> <span class="muted">(copy taken when the process started)</span></p>
          <Flowchart steps={cfg.template.steps} lookup={snapshotLookup(cfg.template)} height="420px" />
        {:else if cfg.upload}
          <dl class="kv">
            <dt>Source</dt><dd>{cfg.upload.source === 'url' ? cfg.upload.url : cfg.upload.source_name}</dd>
            {#if cfg.upload.size}<dt>Size</dt><dd>{formatBytes(cfg.upload.size)}</dd>{/if}
            {#if cfg.upload.sha256}<dt>SHA-256</dt><dd><code class="wrap">{cfg.upload.sha256}</code></dd>{/if}
            <dt>Destination</dt><dd><code>{cfg.upload.dest_dir}/{cfg.upload.file_name}</code></dd>
            <dt>Create directory</dt><dd>{cfg.upload.create_dir ? 'Yes' : 'No'}</dd>
            <dt>Replace existing</dt><dd>{cfg.upload.overwrite ? 'Yes' : 'No'}</dd>
          </dl>
        {/if}
      </div>
    </div>
  {:else if tab === 'live'}
    {#if liveTargets.length === 0}
      <p class="muted live-empty">{proc.status === 'running' ? 'Waiting for servers…' : 'No servers are running. See the Configured tab for results.'}</p>
    {:else}
      <div class="table-wrap">
        <table class="table table-clickable">
          <thead>
            <tr><th>Server</th><th>Status</th><th>Latest output</th><th class="hide-sm">Time</th></tr>
          </thead>
          <tbody>
            {#each liveTargets as t (t.id)}
              <tr tabindex="0" onclick={() => openShell(t)} onkeydown={(e) => rowKey(e, t)} aria-label="Open the shell of {t.server_name}">
                <td><div class="cell-main">{t.server_name}</div><div class="cell-sub">{t.host}</div></td>
                <td><StatusBadge status={t.status} /></td>
                <td class="last-line">
                  {#if t.bytes_total}
                    <div class="progress-cell">
                      <div class="bar"><span class="bar-fill ok" style:width="{(t.bytes_done / t.bytes_total) * 100}%"></span></div>
                      <span class="muted">{formatBytes(t.bytes_done)} / {formatBytes(t.bytes_total)}</span>
                    </div>
                  {:else}
                    <code>{t.last_line ?? ''}</code>
                  {/if}
                </td>
                <td class="hide-sm">{duration(t)}</td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    {/if}
    <h2 class="section-title">Results so far</h2>
    {@render uniqueGroups()}
  {:else}
    {@render uniqueGroups()}
    <h2 class="section-title">Servers</h2>
    {#if doneTargets.length === 0}
      <p class="muted">No server has finished yet.</p>
    {:else}
      <div class="table-wrap">
        <table class="table table-clickable">
          <thead>
            <tr><th>Server</th><th>Status</th><th class="hide-sm">Exit code</th><th>Error</th><th class="hide-sm">Duration</th></tr>
          </thead>
          <tbody>
            {#each doneTargets as t (t.id)}
              <tr tabindex="0" onclick={() => openShell(t)} onkeydown={(e) => rowKey(e, t)} aria-label="View the full output of {t.server_name}">
                <td><div class="cell-main">{t.server_name}</div><div class="cell-sub">{t.host}</div></td>
                <td><StatusBadge status={t.status} /></td>
                <td class="hide-sm">{t.exit_code ?? '—'}</td>
                <td class="error-cell">{t.error}</td>
                <td class="hide-sm">{duration(t)}</td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    {/if}
  {/if}

  <ConfirmDialog bind:open={deleteOpen} title="Delete from history" confirmLabel="Delete" danger onconfirm={removeProcess}>
    <p>Delete <strong>{processName(proc)}</strong> and its output from history? Files in the file library are kept.</p>
  </ConfirmDialog>
  <ConfirmDialog bind:open={cancelOpen} title="Cancel process" confirmLabel="Cancel process" danger onconfirm={cancel}>
    <p>Cancel <strong>{processName(proc)}</strong>? Commands still running are terminated on the servers and the process is saved in history as cancelled.</p>
  </ConfirmDialog>
{/if}
