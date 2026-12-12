<script lang="ts">
  import { onMount } from 'svelte';
  import { api } from '../../lib/api';
  import { router, link } from '../../lib/router.svelte';
  import { formatDate } from '../../lib/format';
  import { toasts } from '../../lib/toast.svelte';
  import { processName, type ProcessView } from '../../lib/stream';
  import Icon from '../../components/Icon.svelte';
  import EmptyState from '../../components/EmptyState.svelte';
  import StatusBadge from '../../components/StatusBadge.svelte';
  import ConfirmDialog from '../../components/ConfirmDialog.svelte';

  let { mode }: { mode: 'active' | 'history' } = $props();

  let list = $state<ProcessView[]>([]);
  let loading = $state(true);
  let error = $state('');
  let stopOpen = $state(false);
  let selected = $state<ProcessView | null>(null);
  let checked = $state<number[]>([]);
  let deleteOpen = $state(false);
  let deleteIds = $state<number[]>([]);

  let allChecked = $derived(list.length > 0 && checked.length === list.length);

  function toggleAll() {
    checked = allChecked ? [] : list.map((p) => p.id);
  }

  function toggle(id: number) {
    checked = checked.includes(id) ? checked.filter((x) => x !== id) : [...checked, id];
  }

  function clone(e: MouseEvent, p: ProcessView) {
    e.stopPropagation();
    router.navigate(`/processes/new?clone=${p.id}`);
  }

  function askDelete(ids: number[]) {
    deleteIds = ids;
    deleteOpen = true;
  }

  async function remove() {
    const res = await api.post<{ deleted: number }>('/processes/delete', { ids: deleteIds });
    toasts.success(`${res.deleted} process${res.deleted === 1 ? '' : 'es'} deleted from history`);
    checked = checked.filter((id) => !deleteIds.includes(id));
    list = list.filter((p) => !deleteIds.includes(p.id));
  }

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
        list = await api.get<ProcessView[]>(`/processes?state=${mode}`);
        error = '';
      } catch (e) {
        error = e instanceof Error ? e.message : 'Could not load processes';
      } finally {
        loading = false;
      }
      if (!stopped && mode === 'active') timer = setTimeout(load, 2000);
    }
    load();
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  });

  function open(p: ProcessView) {
    router.navigate(`/processes/${p.id}`);
  }

  function rowKey(e: KeyboardEvent, p: ProcessView) {
    if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault();
      open(p);
    }
  }

  async function stop() {
    if (!selected) return;
    await api.post(`/processes/${selected.id}/cancel`);
    toasts.info(`Stopping ${processName(selected)}…`);
  }
</script>

{#if mode === 'history' && list.length > 0}
  <div class="toolbar">
    {#if checked.length}
      <span><strong>{checked.length}</strong> selected</span>
      <button class="btn btn-sm btn-danger-ghost" type="button" onclick={() => askDelete(checked)}><Icon name="trash" size={15} /> Delete selected</button>
      <button class="btn btn-sm" type="button" onclick={() => (checked = [])}>Clear selection</button>
    {:else}
      <span class="muted">Select processes to delete several at once.</span>
    {/if}
  </div>
{/if}

{#if error}
  <p class="form-error" role="alert">{error}</p>
{:else if loading}
  <div class="table-skeleton" aria-busy="true"></div>
{:else if list.length === 0}
  <EmptyState icon="process" title={mode === 'active' ? 'No active processes' : 'No process history yet'}>
    <p>{mode === 'active' ? 'Processes appear here while they run.' : 'Finished and cancelled processes appear here.'}</p>
    <a class="btn btn-primary" href="/processes/new" use:link>New process</a>
  </EmptyState>
{:else}
  <div class="table-wrap">
    <table class="table table-clickable">
      <thead>
        <tr>
          {#if mode === 'history'}
            <th class="col-check"><input type="checkbox" aria-label="Select all" checked={allChecked} indeterminate={checked.length > 0 && !allChecked} onchange={toggleAll} /></th>
          {/if}
          <th class="col-num">#</th>
          <th>Process</th>
          <th>Target</th>
          <th class="hide-sm">Start time</th>
          {#if mode === 'active'}
            <th>Progress</th>
          {:else}
            <th class="hide-sm">End time</th>
          {/if}
          <th class="hide-sm">Errors</th>
          {#if mode === 'active'}
            <th class="col-actions"><span class="visually-hidden">Actions</span></th>
          {:else}
            <th>Status</th>
            <th class="col-actions"><span class="visually-hidden">Actions</span></th>
          {/if}
        </tr>
      </thead>
      <tbody>
        {#each list as p, i (p.id)}
          <tr tabindex="0" onclick={() => open(p)} onkeydown={(e) => rowKey(e, p)} aria-label="Open {processName(p)}" class:row-checked={checked.includes(p.id)}>
            {#if mode === 'history'}
              <td class="col-check">
                <input type="checkbox" aria-label="Select {processName(p)}" checked={checked.includes(p.id)} onclick={(e) => e.stopPropagation()} onchange={() => toggle(p.id)} />
              </td>
            {/if}
            <td class="col-num muted">{i + 1}</td>
            <td>
              <div class="cell-main">{processName(p)}</div>
              <div class="cell-sub">{typeLabels[p.type] ?? p.type} · {p.total} {p.total === 1 ? 'server' : 'servers'}</div>
            </td>
            <td>{p.target_label}</td>
            <td class="hide-sm">{formatDate(p.started_at)}</td>
            {#if mode === 'active'}
              <td class="col-progress">
                <div class="progress-cell">
                  <div class="bar"><span class="bar-fill {p.failed ? 'warn' : 'ok'}" style:width="{p.percent}%"></span></div>
                  <span class="muted">{p.percent}%</span>
                </div>
              </td>
            {:else}
              <td class="hide-sm">{formatDate(p.ended_at)}</td>
            {/if}
            <td class="hide-sm"><StatusBadge status={p.has_errors ? 'errors' : 'clean'} /></td>
            {#if mode === 'active'}
              <td class="col-actions">
                <button class="btn btn-sm btn-danger-ghost" type="button" onclick={(e) => { e.stopPropagation(); selected = p; stopOpen = true; }}>
                  <Icon name="x" size={15} /> Stop
                </button>
              </td>
            {:else}
              <td><StatusBadge status={p.status} /></td>
              <td class="col-actions">
                <div class="row-actions">
                  <button class="icon-btn" type="button" title="Clone" aria-label="Clone {processName(p)}" onclick={(e) => clone(e, p)}><Icon name="clone" size={16} /></button>
                  <button class="icon-btn danger" type="button" title="Delete" aria-label="Delete {processName(p)}" onclick={(e) => { e.stopPropagation(); askDelete([p.id]); }}><Icon name="trash" size={16} /></button>
                </div>
              </td>
            {/if}
          </tr>
        {/each}
      </tbody>
    </table>
  </div>
{/if}

<ConfirmDialog bind:open={deleteOpen} title="Delete from history" confirmLabel="Delete" danger onconfirm={remove}>
  <p>
    {#if deleteIds.length === 1}
      Delete <strong>{processName(list.find((p) => p.id === deleteIds[0]) ?? { id: deleteIds[0], name: '' })}</strong> and its output from history?
    {:else}
      Delete <strong>{deleteIds.length} processes</strong> and their output from history?
    {/if}
    Files in the file library are kept.
  </p>
</ConfirmDialog>

<ConfirmDialog bind:open={stopOpen} title="Stop process" confirmLabel="Stop process" danger onconfirm={stop}>
  <p>Stop <strong>{selected ? processName(selected) : ''}</strong>? Commands still running are terminated on the servers and the process ends as cancelled. Servers that already finished keep their results.</p>
</ConfirmDialog>
