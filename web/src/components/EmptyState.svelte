<script lang="ts">
  import type { Snippet } from 'svelte';
  import Icon from './Icon.svelte';

  let { icon = 'info', title, children }: { icon?: string; title: string; children?: Snippet } = $props();
</script>

<div class="empty">
  <div class="empty-icon"><Icon name={icon} size={28} /></div>
  <h3>{title}</h3>
  {#if children}<div class="empty-body">{@render children()}</div>{/if}
</div>
