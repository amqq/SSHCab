<script lang="ts">
  import { onMount } from 'svelte';
  import { api, type ScriptListItem } from '../lib/api';
  import { formatDate } from '../lib/format';
  import { toasts } from '../lib/toast.svelte';
  import Icon from '../components/Icon.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import ConfirmDialog from '../components/ConfirmDialog.svelte';
  import ScriptDialog from './scripts/ScriptDialog.svelte';

  let list = $state<ScriptListItem[]>([]);
  let loading = $state(true);
  let error = $state('');
  let dialogOpen = $state(false);
  let editId = $state(0);
  let deleteOpen = $state(false);
  let selected = $state<ScriptListItem | null>(null);

  async function load() {
    try {
      list = await api.get<ScriptListItem[]>('/scripts');
      error = '';
    } catch (e) {
      error = e instanceof Error ? e.message : 'Could not load scripts';
    } finally {
      loading = false;
    }
  }
  onMount(load);

  function edit(s: ScriptListItem) {
    editId = s.id;
    dialogOpen = true;
  }

  function onRowKey(e: KeyboardEvent, s: ScriptListItem) {
    if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault();
      edit(s);
    }
  }

  async function remove() {
    if (!selected) return;
    await api.del(`/scripts/${selected.id}`);
    toasts.success(`Script ${selected.name} deleted`);
    await load();
  }
</script>

<div class="page-header">
  <div>
    <h1>Scripts</h1>
    <p class="muted">Reusable Bash scripts with pre-install and post-install commands and predefined inputs.</p>
  </div>
  <div class="actions">
    <button class="btn btn-primary" type="button" onclick={() => { editId = 0; dialogOpen = true; }}><Icon name="plus" /> Add script</button>
  </div>
</div>

{#if error}
  <p class="form-error" role="alert">{error}</p>
{:else if loading}
  <div class="table-skeleton" aria-busy="true"></div>
{:else if list.length === 0}
  <EmptyState icon="script" title="No scripts yet">
    <p>Save a script once, then run it on any number of servers from Processes.</p>
    <button class="btn btn-primary" type="button" onclick={() => { editId = 0; dialogOpen = true; }}><Icon name="plus" /> Add script</button>
  </EmptyState>
{:else}
  <div class="table-wrap">
    <table class="table table-clickable">
      <thead>
        <tr>
          <th class="col-num">#</th>
          <th>Name</th>
          <th class="hide-sm">Created</th>
          <th class="hide-sm">Last modified</th>
          <th class="hide-md">Last used</th>
          <th class="col-actions"><span class="visually-hidden">Actions</span></th>
        </tr>
      </thead>
      <tbody>
        {#each list as s, i (s.id)}
          <tr tabindex="0" onclick={() => edit(s)} onkeydown={(e) => onRowKey(e, s)} aria-label="Edit {s.name}">
            <td class="col-num muted">{i + 1}</td>
            <td>
              <div class="cell-main">{s.name}</div>
              <div class="cell-sub">{s.source_type === 'body' ? 'Script body' : 'Single command'}{s.inputs ? ` · ${s.inputs} input${s.inputs === 1 ? '' : 's'}` : ''}</div>
            </td>
            <td class="hide-sm">{formatDate(s.created_at)}</td>
            <td class="hide-sm">{formatDate(s.updated_at)}</td>
            <td class="hide-md">{formatDate(s.last_used_at)}</td>
            <td class="col-actions">
              <div class="row-actions">
                <button class="icon-btn" type="button" aria-label="Edit {s.name}" title="Edit" onclick={(e) => { e.stopPropagation(); edit(s); }}><Icon name="edit" size={16} /></button>
                <button class="icon-btn danger" type="button" aria-label="Delete {s.name}" title="Delete" onclick={(e) => { e.stopPropagation(); selected = s; deleteOpen = true; }}><Icon name="trash" size={16} /></button>
              </div>
            </td>
          </tr>
        {/each}
      </tbody>
    </table>
  </div>
{/if}

<ScriptDialog bind:open={dialogOpen} scriptId={editId} onsaved={(s) => { toasts.success(`Script ${s.name} saved`); load(); }} />
<ConfirmDialog bind:open={deleteOpen} title="Delete script" confirmLabel="Delete" danger onconfirm={remove}>
  <p>Delete the script <strong>{selected?.name}</strong>? Processes that already ran it keep their copy in history.</p>
</ConfirmDialog>
