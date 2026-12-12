<script lang="ts">
  import type { ComponentProps } from 'svelte';
  import type Flowchart from './Flowchart.svelte';

  // Loads Svelte Flow only on pages that show a flowchart.
  let props: ComponentProps<typeof Flowchart> = $props();
  const loader = import('./Flowchart.svelte');
</script>

{#await loader}
  <div class="flowchart flowchart-loading" style:height={props.height ?? '560px'} aria-busy="true"></div>
{:then mod}
  <mod.default {...props} />
{:catch}
  <p class="form-error">Could not load the flowchart.</p>
{/await}
