<script lang="ts">
  import { api } from '../../lib/api';
  import type { Template } from '../../lib/templates';
  import Flowchart from '../../components/template/LazyFlowchart.svelte';

  // Flowchart of a saved template, shown next to the template picker.
  let { id }: { id: number } = $props();

  let tpl = $state<Template | null>(null);
  let error = $state('');

  $effect(() => {
    const want = id;
    tpl = null;
    error = '';
    api
      .get<Template>(`/templates/${want}`)
      .then((t) => {
        if (want === id) tpl = t;
      })
      .catch((e) => (error = e.message));
  });
</script>

{#if error}
  <p class="form-error">{error}</p>
{:else if !tpl}
  <p class="muted">Loading…</p>
{:else}
  <h3 class="preview-title">{tpl.name}</h3>
  {#if tpl.description}<p class="muted">{tpl.description}</p>{/if}
  {#key tpl.id}<Flowchart steps={tpl.steps} height="360px" />{/key}
{/if}
