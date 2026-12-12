<script lang="ts">
  import { onMount } from 'svelte';
  import { api } from '../../lib/api';
  import { router, link } from '../../lib/router.svelte';
  import { formatDate } from '../../lib/format';
  import { processName, type TargetView } from '../../lib/stream';
  import EmptyState from '../../components/EmptyState.svelte';
  import StatusBadge from '../../components/StatusBadge.svelte';
  import LiveOutput from '../../components/LiveOutput.svelte';

  // Completed operations (mode "done") or active processes (mode "active")
  // of one server.
  let { serverId, mode }: { serverId: number; mode: 'done' | 'active' } = $props();

  type Op = TargetView & { process_name: string; process_type: string };
  let ops = $state<Op[]>([]);
  let loading = $state(true);
  let error = $state('');

  const typeLabels: Record<string, string> = {
    command: 'Command Runner',
    script: 'Script Runner',
    template: 'Template Runner',
    upload: 'File Uploader',
  };

  onMount(() => {
    let timer: ReturnType<typeof setTimeout> | undefined;
    let stopped = false;
    async function load() {
      try {
        const next = await api.get<Op[]>(`/servers/${serverId}/${mode === 'done' ? 'operations' : 'active'}`);
        // Keep existing live views mounted: only replace when the set changes.
        if (next.map((o) => o.id).join() !== ops.map((o) => o.id).join() || mode === 'done') ops = next;
        error = '';
      } catch (e) {
        error = e instanceof Error ? e.message : 'Could not load operations';
      } finally {
        loading = false;
      }
      if (!stopped && mode === 'active') timer = setTimeout(load, 3000);
    }
    load();
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  });

  function rowKey(e: KeyboardEvent, o: Op) {
    if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault();
      router.navigate(`/processes/${o.process_id}/servers/${o.id}`);
    }
  }
</script>

{#if error}
  <p class="form-error">{error}</p>
{:else if loading}
  <div class="table-skeleton" aria-busy="true"></div>
{:else if ops.length === 0}
  <EmptyState icon="process" title={mode === 'done' ? 'No completed operations' : 'Nothing is running on this server'}>
    <p>{mode === 'done' ? 'Processes that ran on this server appear here.' : 'Running processes that include this server appear here.'}</p>
    <a class="btn" href="/processes/new?server={serverId}" use:link>Run a process on this server</a>
  </EmptyState>
{:else if mode === 'done'}
  <div class="table-wrap">
    <table class="table table-clickable">
      <thead>
        <tr><th>Operation</th><th>Status</th><th class="hide-sm">Finished</th><th>Error</th></tr>
      </thead>
      <tbody>
        {#each ops as o (o.id)}
          <tr tabindex="0" onclick={() => router.navigate(`/processes/${o.process_id}/servers/${o.id}`)} onkeydown={(e) => rowKey(e, o)} aria-label="Output of {processName(o)}">
            <td><div class="cell-main">{processName(o)}</div><div class="cell-sub">{typeLabels[o.process_type] ?? o.process_type}</div></td>
            <td><StatusBadge status={o.status} /></td>
            <td class="hide-sm">{formatDate(o.ended_at)}</td>
            <td class="error-cell">{o.error}</td>
          </tr>
        {/each}
      </tbody>
    </table>
  </div>
{:else}
  <div class="active-ops">
    {#each ops as o (o.id)}
      <section class="card">
        <div class="active-op-head">
          <div>
            <strong>{processName(o)}</strong>
            <span class="muted"> · {typeLabels[o.process_type]} · started {formatDate(o.started_at)}</span>
          </div>
          <a class="btn btn-sm" href="/processes/{o.process_id}" use:link>Open process</a>
        </div>
        <LiveOutput processId={o.process_id} targetId={o.id} height="300px" />
      </section>
    {/each}
    <p class="field-hint">Read-only: you can watch the output but not type into these shells.</p>
  </div>
{/if}
