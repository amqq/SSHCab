<script lang="ts">
  import { api, type Script } from '../../lib/api';

  // Read-only summary of a saved script, shown next to the script picker.
  let { id }: { id: number } = $props();

  let script = $state<Script | null>(null);
  let error = $state('');

  $effect(() => {
    const want = id;
    script = null;
    error = '';
    api
      .get<Script>(`/scripts/${want}`)
      .then((s) => {
        if (want === id) script = s;
      })
      .catch((e) => (error = e.message));
  });
</script>

{#if error}
  <p class="form-error">{error}</p>
{:else if !script}
  <p class="muted">Loading…</p>
{:else}
  <h3 class="preview-title">{script.name}</h3>
  <dl class="kv kv-compact">
    <dt>Installation</dt><dd>{script.source_type === 'body' ? 'Script body' : 'Single command'}</dd>
    <dt>Inputs</dt><dd>{script.inputs.length ? [`${script.inputs.filter((i) => i.type === 'match').length} when prompt appears`, `${script.inputs.filter((i) => i.type === 'sequential').length} in order`].filter((t) => !t.startsWith('0 ')).join(', ') : 'None'}</dd>
  </dl>
  {#if script.pre_install.length}<h4 class="small-title">Pre-install</h4><pre class="code-block">{script.pre_install.join('\n')}</pre>{/if}
  <h4 class="small-title">{script.source_type === 'body' ? 'Script body' : 'Command'}</h4>
  <pre class="code-block preview-code">{script.source_type === 'body' ? script.body : script.install_command}</pre>
  {#if script.post_install.length}<h4 class="small-title">Post-install</h4><pre class="code-block">{script.post_install.join('\n')}</pre>{/if}
{/if}
