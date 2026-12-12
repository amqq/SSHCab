<script lang="ts">
  import type { Snippet } from 'svelte';

  let {
    label,
    id,
    hint,
    error,
    required = false,
    children,
  }: {
    label: string;
    id: string;
    hint?: string;
    error?: string;
    required?: boolean;
    children: Snippet;
  } = $props();
</script>

<div class="field" class:has-error={!!error}>
  <label for={id}>
    {label}
    {#if required}<span class="req" aria-hidden="true">*</span>{/if}
  </label>
  {@render children()}
  {#if error}
    <p class="field-error" id="{id}-error">{error}</p>
  {:else if hint}
    <p class="field-hint">{hint}</p>
  {/if}
</div>
