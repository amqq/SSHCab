<script lang="ts" module>
  export interface PickerItem {
    id: number;
    title: string;
    subtitle?: string;
    meta?: string;
    badge?: string;
  }
</script>

<script lang="ts">
  import type { Snippet } from 'svelte';
  import Icon from './Icon.svelte';

  // Searchable list of selectable cards, with an optional preview of the
  // selected item next to it.
  let {
    items,
    selected = $bindable(0),
    label,
    icon = 'file',
    placeholder = 'Search',
    empty,
    preview,
  }: {
    items: PickerItem[];
    selected?: number;
    label: string;
    icon?: string;
    placeholder?: string;
    empty?: Snippet;
    preview?: Snippet<[number]>;
  } = $props();

  let query = $state('');
  let listEl: HTMLDivElement | undefined = $state();

  let filtered = $derived.by(() => {
    const q = query.trim().toLowerCase();
    if (!q) return items;
    return items.filter((i) => [i.title, i.subtitle, i.meta, i.badge].some((t) => t?.toLowerCase().includes(q)));
  });

  function keydown(e: KeyboardEvent) {
    if (!['ArrowDown', 'ArrowUp', 'Enter'].includes(e.key) || filtered.length === 0) return;
    e.preventDefault();
    const i = filtered.findIndex((x) => x.id === selected);
    if (e.key === 'Enter') {
      if (i < 0) selected = filtered[0].id;
      return;
    }
    const next = e.key === 'ArrowDown' ? Math.min(filtered.length - 1, i + 1) : Math.max(0, i - 1);
    selected = filtered[next].id;
    listEl?.querySelector(`[data-id="${selected}"]`)?.scrollIntoView({ block: 'nearest' });
  }
</script>

{#if items.length === 0}
  {@render empty?.()}
{:else}
  <div class="picker" class:with-preview={!!preview}>
    <div class="picker-main">
      <div class="picker-search-row">
        <Icon name="search" size={16} />
        <input type="search" bind:value={query} {placeholder} aria-label="Search {label}" onkeydown={keydown} />
        <span class="muted picker-count">{filtered.length} of {items.length}</span>
      </div>
      <div class="picker-list" role="listbox" aria-label={label} bind:this={listEl} tabindex="-1">
        {#each filtered as item (item.id)}
          <button
            type="button"
            role="option"
            aria-selected={selected === item.id}
            class="picker-card"
            class:selected={selected === item.id}
            data-id={item.id}
            onclick={() => (selected = item.id)}
          >
            <span class="picker-icon"><Icon name={selected === item.id ? 'check' : icon} size={16} /></span>
            <span class="picker-text">
              <span class="picker-title">{item.title}</span>
              {#if item.subtitle}<span class="picker-sub">{item.subtitle}</span>{/if}
              {#if item.meta}<span class="picker-meta">{item.meta}</span>{/if}
            </span>
            {#if item.badge}<span class="badge">{item.badge}</span>{/if}
          </button>
        {:else}
          <p class="muted picker-none">Nothing matches “{query}”.</p>
        {/each}
      </div>
    </div>
    {#if preview}
      <div class="picker-preview" aria-live="polite">
        {#if selected}
          {@render preview(selected)}
        {:else}
          <p class="muted">Select an item to see its details.</p>
        {/if}
      </div>
    {/if}
  </div>
{/if}
