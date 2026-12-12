<script lang="ts">
  import { onMount } from 'svelte';
  import { SvelteMap } from 'svelte/reactivity';
  import { api, ApiError, type LibraryFile, type ScriptListItem } from '../../lib/api';
  import { router, link } from '../../lib/router.svelte';
  import { toasts } from '../../lib/toast.svelte';
  import { walk, type Step, type Template } from '../../lib/templates';
  import Icon from '../../components/Icon.svelte';
  import Field from '../../components/Field.svelte';
  import EmptyState from '../../components/EmptyState.svelte';
  import ConfirmDialog from '../../components/ConfirmDialog.svelte';
  import StepList from '../../components/template/StepList.svelte';
  import Flowchart from '../../components/template/LazyFlowchart.svelte';
  import { setEditor, type EditorState } from '../../components/template/context';

  // Edits a template (id = 0 creates one).
  let { id }: { id: number } = $props();

  let name = $state('');
  let description = $state('');
  let steps = $state<Step[]>([]);
  let loading = $state(true);
  let notFound = $state(false);
  let busy = $state(false);
  let error = $state('');
  let fields = $state<Record<string, string>>({});
  let saved = $state('');
  let deleteOpen = $state(false);

  const ed: EditorState = $state({
    scripts: [],
    files: [],
    selected: '',
    errors: {},
    lookup: { scripts: new SvelteMap(), files: new SvelteMap() },
  });
  setEditor(ed);

  let current = $derived(JSON.stringify({ name, description, steps }));
  let dirty = $derived(!loading && current !== saved);

  onMount(async () => {
    try {
      const [scripts, files] = await Promise.all([api.get<ScriptListItem[]>('/scripts'), api.get<LibraryFile[]>('/files')]);
      ed.scripts = scripts;
      ed.files = files;
      scripts.forEach((s) => ed.lookup.scripts.set(s.id, s.name));
      files.forEach((f) => ed.lookup.files.set(f.id, f.name));
      if (id) {
        const t = await api.get<Template>(`/templates/${id}`);
        name = t.name;
        description = t.description;
        steps = t.steps;
      }
    } catch (e) {
      if (e instanceof ApiError && e.status === 404) notFound = true;
      else error = e instanceof Error ? e.message : 'Could not load the template';
    } finally {
      saved = JSON.stringify({ name, description, steps });
      loading = false;
    }
  });

  // Warn before leaving with unsaved changes.
  $effect(() => {
    const handler = (e: BeforeUnloadEvent) => {
      if (dirty) e.preventDefault();
    };
    window.addEventListener('beforeunload', handler);
    return () => window.removeEventListener('beforeunload', handler);
  });

  async function save() {
    busy = true;
    error = '';
    fields = {};
    ed.errors = {};
    const body = { name: name.trim(), description: description.trim(), steps };
    try {
      const t = id ? await api.put<Template>(`/templates/${id}`, body) : await api.post<Template>('/templates', body);
      name = t.name;
      description = t.description;
      steps = t.steps;
      saved = JSON.stringify({ name, description, steps });
      toasts.success(`Template ${t.name} saved`);
      if (!id) router.navigate(`/templates/${t.id}`, true);
    } catch (e) {
      if (e instanceof ApiError) {
        error = e.message;
        fields = e.fields;
        const stepIds = new Set<string>();
        walk(steps, (s) => stepIds.add(s.id));
        ed.errors = Object.fromEntries(Object.entries(e.fields).filter(([k]) => stepIds.has(k)));
        // Open the first step with a problem.
        const first = Object.keys(ed.errors)[0];
        if (first) ed.selected = first;
      } else error = 'Could not save the template';
    } finally {
      busy = false;
    }
  }

  async function remove() {
    await api.del(`/templates/${id}`);
    saved = current;
    toasts.success('Template deleted');
    router.navigate('/templates');
  }

  let stepErrors = $derived(Object.keys(ed.errors).length);
</script>

<a class="back-link" href="/templates" use:link><Icon name="back" size={16} /> Templates</a>

{#if notFound}
  <EmptyState icon="template" title="Template not found" />
{:else if loading}
  <div class="table-skeleton" aria-busy="true"></div>
{:else}
  <div class="page-header">
    <div>
      <h1>{id ? name || 'Template' : 'New template'}</h1>
      <p class="muted">Steps run top to bottom on each server. A failing step stops the template on that server.</p>
    </div>
    <div class="actions">
      {#if id}
        <a class="btn" href="/processes/new?template={id}" use:link><Icon name="process" /> Run</a>
        <button class="btn btn-danger-ghost" type="button" onclick={() => (deleteOpen = true)}><Icon name="trash" /> Delete</button>
      {/if}
      <button class="btn btn-primary" type="button" onclick={save} disabled={busy || (!dirty && !!id)}>
        {busy ? 'Saving…' : id ? (dirty ? 'Save changes' : 'Saved') : 'Create template'}
      </button>
    </div>
  </div>

  {#if error}
    <p class="form-error" role="alert">{error}{stepErrors ? ` (${stepErrors} step${stepErrors === 1 ? '' : 's'} highlighted)` : ''}{fields.steps ? `: ${fields.steps}` : ''}</p>
  {/if}

  <div class="card tpl-meta">
    <div class="grid-2">
      <Field label="Template name" id="tpl-name" required error={fields.name}>
        <input id="tpl-name" bind:value={name} maxlength="128" placeholder="Install nginx" />
      </Field>
      <Field label="Description" id="tpl-desc" hint="Optional" error={fields.description}>
        <input id="tpl-desc" bind:value={description} maxlength="1000" />
      </Field>
    </div>
  </div>

  <div class="tpl-editor">
    <section class="card tpl-outline" aria-label="Steps">
      <h2 class="card-title">Steps</h2>
      {#if steps.length === 0}
        <p class="muted">Start with a step. A common first step reads system information, e.g. <code>cat /etc/os-release</code>, so later conditions can branch on it.</p>
      {/if}
      <StepList bind:steps allSteps={steps} />
    </section>
    <section class="card tpl-chart" aria-label="Flowchart">
      <h2 class="card-title">Flowchart <span class="muted">· click a step to edit it</span></h2>
      <Flowchart {steps} lookup={ed.lookup} selectedId={ed.selected} onselect={(sid) => (ed.selected = sid)} height="640px" />
    </section>
  </div>

  <ConfirmDialog bind:open={deleteOpen} title="Delete template" confirmLabel="Delete" danger onconfirm={remove}>
    <p>Delete <strong>{name}</strong>? Processes that already ran it keep their copy in history.</p>
  </ConfirmDialog>
{/if}
