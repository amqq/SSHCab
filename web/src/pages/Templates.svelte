<script lang="ts">
  import { onMount } from 'svelte';
  import { api } from '../lib/api';
  import { router, link, match } from '../lib/router.svelte';
  import { formatDate } from '../lib/format';
  import { toasts } from '../lib/toast.svelte';
  import type { TemplateListItem } from '../lib/templates';
  import Icon from '../components/Icon.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import ConfirmDialog from '../components/ConfirmDialog.svelte';
  import TemplateEditor from './templates/TemplateEditor.svelte';

  let editing = $derived(router.path === '/templates/new' ? { id: '0' } : match('/templates/:id', router.path));

  let list = $state<TemplateListItem[]>([]);
  let loading = $state(true);
  let error = $state('');
  let deleteOpen = $state(false);
  let selected = $state<TemplateListItem | null>(null);

  async function load() {
    try {
      list = await api.get<TemplateListItem[]>('/templates');
      error = '';
    } catch (e) {
      error = e instanceof Error ? e.message : 'Could not load templates';
    } finally {
      loading = false;
    }
  }
  onMount(load);

  function open(t: TemplateListItem) {
    router.navigate(`/templates/${t.id}`);
  }

  function rowKey(e: KeyboardEvent, t: TemplateListItem) {
    if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault();
      open(t);
    }
  }

  async function remove() {
    if (!selected) return;
    await api.del(`/templates/${selected.id}`);
    toasts.success(`Template ${selected.name} deleted`);
    await load();
  }
</script>

{#if editing}
  {#key editing.id}<TemplateEditor id={Number(editing.id)} />{/key}
{:else}
  <div class="page-header">
    <div>
      <h1>Templates</h1>
      <p class="muted">Workflows of commands, scripts, file uploads and conditions.</p>
    </div>
    <div class="actions">
      <a class="btn btn-primary" href="/templates/new" use:link><Icon name="plus" /> Add template</a>
    </div>
  </div>

  {#if error}
    <p class="form-error" role="alert">{error}</p>
  {:else if loading}
    <div class="table-skeleton" aria-busy="true"></div>
  {:else if list.length === 0}
    <EmptyState icon="template" title="No templates yet">
      <p>Combine commands, scripts and uploads, and branch on the output of earlier steps.</p>
      <a class="btn btn-primary" href="/templates/new" use:link><Icon name="plus" /> Add template</a>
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
          {#each list as t, i (t.id)}
            <tr tabindex="0" onclick={() => open(t)} onkeydown={(e) => rowKey(e, t)} aria-label="Open {t.name}">
              <td class="col-num muted">{i + 1}</td>
              <td>
                <div class="cell-main">{t.name}</div>
                <div class="cell-sub">{t.step_count} {t.step_count === 1 ? 'step' : 'steps'}{t.description ? ` · ${t.description}` : ''}</div>
              </td>
              <td class="hide-sm">{formatDate(t.created_at)}</td>
              <td class="hide-sm">{formatDate(t.updated_at)}</td>
              <td class="hide-md">{formatDate(t.last_used_at)}</td>
              <td class="col-actions">
                <div class="row-actions">
                  <button class="icon-btn" type="button" title="Edit" aria-label="Edit {t.name}" onclick={(e) => { e.stopPropagation(); open(t); }}><Icon name="edit" size={16} /></button>
                  <button class="icon-btn danger" type="button" title="Delete" aria-label="Delete {t.name}" onclick={(e) => { e.stopPropagation(); selected = t; deleteOpen = true; }}><Icon name="trash" size={16} /></button>
                </div>
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}

  <ConfirmDialog bind:open={deleteOpen} title="Delete template" confirmLabel="Delete" danger onconfirm={remove}>
    <p>Delete the template <strong>{selected?.name}</strong>? Processes that already ran it keep their copy in history.</p>
  </ConfirmDialog>
{/if}
