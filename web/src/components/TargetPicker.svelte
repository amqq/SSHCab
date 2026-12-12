<script lang="ts">
  import type { Group, Server } from '../lib/api';
  import { link } from '../lib/router.svelte';
  import Icon from './Icon.svelte';

  // Picks servers directly or through their group. `selected` is the
  // resulting server list (groups expanded, duplicates and `exclude`
  // removed), in inventory order.
  let {
    groups,
    servers,
    groupIds = $bindable([]),
    serverIds = $bindable([]),
    selected = $bindable([]),
    exclude = [],
    error = '',
  }: {
    groups: Group[];
    servers: Server[];
    groupIds?: number[];
    serverIds?: number[];
    selected?: number[];
    exclude?: number[];
    error?: string;
  } = $props();

  let search = $state('');

  let available = $derived(servers.filter((s) => !exclude.includes(s.id)));
  let counts = $derived.by(() => {
    const m = new Map<number, number>();
    for (const s of available) m.set(s.group_id, (m.get(s.group_id) ?? 0) + 1);
    return m;
  });

  $effect(() => {
    const ids = new Set(serverIds);
    for (const s of available) if (groupIds.includes(s.group_id)) ids.add(s.id);
    const next = available.filter((s) => ids.has(s.id)).map((s) => s.id);
    if (next.length !== selected.length || next.some((id, i) => id !== selected[i])) selected = next;
  });

  let shown = $derived.by(() => {
    const q = search.trim().toLowerCase();
    if (!q) return available;
    return available.filter(
      (s) => s.name.toLowerCase().includes(q) || s.host.toLowerCase().includes(q) || s.group_name.toLowerCase().includes(q),
    );
  });
  let selectedSet = $derived(new Set(selected));
  let shownSelectable = $derived(shown.filter((s) => !groupIds.includes(s.group_id)));
  let allShownSelected = $derived(shownSelectable.length > 0 && shownSelectable.every((s) => serverIds.includes(s.id)));

  function toggleGroup(id: number) {
    groupIds = groupIds.includes(id) ? groupIds.filter((x) => x !== id) : [...groupIds, id];
  }
  function toggleServer(id: number) {
    serverIds = serverIds.includes(id) ? serverIds.filter((x) => x !== id) : [...serverIds, id];
  }
  function toggleShown() {
    const ids = shownSelectable.map((s) => s.id);
    serverIds = allShownSelected ? serverIds.filter((id) => !ids.includes(id)) : [...new Set([...serverIds, ...ids])];
  }
  function clearAll() {
    groupIds = [];
    serverIds = [];
  }
</script>

<div class="tp" class:has-error={!!error}>
  {#if groups.length}
    <div class="tp-groups" role="group" aria-label="Groups">
      <span class="tp-label">Groups</span>
      {#each groups as g (g.id)}
        {@const n = counts.get(g.id) ?? 0}
        <button
          type="button"
          class="tp-chip"
          class:on={groupIds.includes(g.id)}
          aria-pressed={groupIds.includes(g.id)}
          disabled={!n && !groupIds.includes(g.id)}
          title={n ? `All ${n} servers in ${g.name}, including servers added to it later` : `${g.name} has no servers`}
          onclick={() => toggleGroup(g.id)}
        >
          {#if groupIds.includes(g.id)}<Icon name="check" size={13} />{/if}
          {g.name}
          <span class="tp-chip-count">{n}</span>
        </button>
      {/each}
    </div>
  {/if}

  <div class="tp-toolbar">
    <div class="tp-search">
      <Icon name="search" size={16} />
      <input type="search" placeholder="Search name, IP or group" bind:value={search} aria-label="Search servers" />
    </div>
    <button class="btn btn-sm" type="button" onclick={toggleShown} disabled={!shownSelectable.length}>
      {allShownSelected ? 'Unselect shown' : search.trim() ? 'Select shown' : 'Select all'}
    </button>
    <button class="btn btn-sm" type="button" onclick={clearAll} disabled={!selected.length}>Clear</button>
  </div>

  {#if servers.length === 0}
    <p class="tp-empty muted">No servers yet. <a href="/servers" use:link>Add servers</a> first.</p>
  {:else if available.length === 0}
    <p class="tp-empty muted">All servers are already selected.</p>
  {:else if shown.length === 0}
    <p class="tp-empty muted">No server matches “{search.trim()}”.</p>
  {:else}
    <ul class="tp-list" aria-label="Servers">
      {#each shown as s (s.id)}
        {@const viaGroup = groupIds.includes(s.group_id)}
        <li>
          <label class="tp-row" class:on={selectedSet.has(s.id)}>
            <input type="checkbox" checked={selectedSet.has(s.id)} disabled={viaGroup} onchange={() => toggleServer(s.id)} />
            <span class="tp-name">{s.name || s.host}</span>
            <span class="tp-host">{s.host}{s.port && s.port !== 22 ? `:${s.port}` : ''}</span>
            <span class="tp-group">{s.group_name}{#if viaGroup}<span class="badge badge-info">via group</span>{/if}</span>
          </label>
        </li>
      {/each}
    </ul>
  {/if}

  <p class="tp-count" aria-live="polite">
    <strong>{selected.length}</strong> {selected.length === 1 ? 'server' : 'servers'} selected
    {#if search.trim() && shown.length !== available.length}<span class="muted">· showing {shown.length} of {available.length}</span>{/if}
  </p>
  {#if error}<p class="field-error">{error}</p>{/if}
</div>
