<script lang="ts">
  import { untrack } from 'svelte';
  import { api, ApiError, type Group } from '../../lib/api';
  import Modal from '../../components/Modal.svelte';
  import Field from '../../components/Field.svelte';

  let {
    open = $bindable(false),
    group = null,
    onsaved,
  }: { open?: boolean; group?: Group | null; onsaved: (g: Group) => void } = $props();

  let name = $state('');
  let description = $state('');
  let busy = $state(false);
  let error = $state('');
  let fields = $state<Record<string, string>>({});

  $effect(() => {
    if (open) {
      const g = group;
      untrack(() => {
        name = g?.name ?? '';
        description = g?.description ?? '';
        error = '';
        fields = {};
      });
    }
  });

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    fields = {};
    if (!name.trim()) {
      fields = { name: 'Group name is required' };
      return;
    }
    busy = true;
    error = '';
    try {
      const body = { name: name.trim(), description: description.trim() };
      const saved = group
        ? await api.put<Group>(`/groups/${group.id}`, body)
        : await api.post<Group>('/groups', body);
      busy = false;
      open = false;
      onsaved(saved);
    } catch (err) {
      busy = false;
      if (err instanceof ApiError) {
        fields = err.fields;
        if (!Object.keys(err.fields).length) error = err.message;
      } else error = 'Could not save the group';
    }
  }
</script>

<Modal bind:open title={group ? 'Edit group' : 'Add group'} size="sm" {busy}>
  <form id="group-form" onsubmit={submit} novalidate>
    <Field label="Group name" id="group-name" required error={fields.name}>
      <input id="group-name" bind:value={name} maxlength="64" aria-invalid={!!fields.name} />
    </Field>
    <Field label="Description" id="group-desc" hint="Optional" error={fields.description}>
      <textarea id="group-desc" bind:value={description} rows="3" maxlength="500"></textarea>
    </Field>
    {#if error}<p class="form-error" role="alert">{error}</p>{/if}
  </form>
  {#snippet footer()}
    <button class="btn" type="button" onclick={() => (open = false)} disabled={busy}>Cancel</button>
    <button class="btn btn-primary" type="submit" form="group-form" disabled={busy}>
      {busy ? 'Saving…' : group ? 'Save' : 'Add group'}
    </button>
  {/snippet}
</Modal>
