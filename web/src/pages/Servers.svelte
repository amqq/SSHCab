<script lang="ts">
  import { onMount } from 'svelte';
  import { SvelteMap } from 'svelte/reactivity';
  import { api, type Group, type Server } from '../lib/api';
  import { router, link } from '../lib/router.svelte';
  import { formatDate, relativeTime } from '../lib/format';
  import { toasts } from '../lib/toast.svelte';
  import Icon from '../components/Icon.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import CountryFlag from '../components/CountryFlag.svelte';
  import { countryName } from '../lib/countries';
  import ConfirmDialog from '../components/ConfirmDialog.svelte';
  import GroupDialog from './servers/GroupDialog.svelte';
  import AddServerDialog from './servers/AddServerDialog.svelte';
  import EditServerDialog from './servers/EditServerDialog.svelte';
  import CredentialsDialog from './servers/CredentialsDialog.svelte';
  import CopyButton from '../components/CopyButton.svelte';
  import Modal from '../components/Modal.svelte';
  import { NEW_PROCESS_SERVERS } from './processes/handoff';

  let groups = $state<Group[]>([]);
  let servers = $state<Server[]>([]);
  let loading = $state(true);
  let loadError = $state('');

  let filter = $state(router.query('group') ?? 'all');
  let search = $state(router.query('q') ?? '');

  // ---- sorting (clickable headers, remembered in this browser) ----
  type SortKey = 'name' | 'group' | 'ip' | 'datacenter' | 'country' | 'connected';
  const SORT_KEY = 'sshcab-servers-sort';
  let sort = $state<{ key: SortKey; dir: 1 | -1 } | null>(readSort());

  function readSort() {
    try {
      const v = JSON.parse(localStorage.getItem(SORT_KEY) ?? 'null');
      return v && typeof v.key === 'string' && (v.dir === 1 || v.dir === -1) ? v : null;
    } catch {
      return null;
    }
  }

  // Click: ascending, then descending, then back to the default order.
  function sortBy(key: SortKey) {
    if (sort?.key !== key) sort = { key, dir: 1 };
    else if (sort.dir === 1) sort = { key, dir: -1 };
    else sort = null;
    try {
      if (sort) localStorage.setItem(SORT_KEY, JSON.stringify(sort));
      else localStorage.removeItem(SORT_KEY);
    } catch {
      /* storage disabled */
    }
  }

  function ariaSort(key: SortKey): 'ascending' | 'descending' | 'none' {
    return sort?.key !== key ? 'none' : sort.dir === 1 ? 'ascending' : 'descending';
  }

  const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' });
  const na = (v: string) => !v || v === 'NA';
  function ipKey(host: string) {
    const m = host.match(/^(\d+)\.(\d+)\.(\d+)\.(\d+)$/);
    return m ? m.slice(1).map((n) => n.padStart(3, '0')).join('.') : '~' + host;
  }
  // Text value per column; empty and NA values always sort last.
  function sortValue(s: Server, key: SortKey): string {
    switch (key) {
      case 'name':
        return s.name || s.host;
      case 'group':
        return s.group_name;
      case 'ip':
        return ipKey(s.host);
      case 'datacenter':
        return na(s.datacenter) ? '' : s.datacenter;
      case 'country':
        return na(s.country) ? '' : `${countryName(s.country)}\u0000${na(s.city) ? '' : s.city}`;
      case 'connected':
        return s.last_connected_at ?? '';
    }
  }

  // ---- search ----
  function matches(s: Server, q: string) {
    if (!q) return true;
    const country = na(s.country) ? '' : `${s.country} ${countryName(s.country)}`;
    return [s.name, s.host, country, s.datacenter, s.city].some((v) => v && v.toLowerCase().includes(q));
  }

  let shown = $derived.by(() => {
    const q = search.trim().toLowerCase();
    const list = servers.filter((s) => matches(s, q));
    if (!sort) return list;
    const { key, dir } = sort;
    return list.sort((a, b) => {
      const va = sortValue(a, key);
      const vb = sortValue(b, key);
      if (!va || !vb) return va === vb ? a.id - b.id : va ? -1 : 1;
      return (key === 'connected' ? (va < vb ? -1 : va > vb ? 1 : 0) : collator.compare(va, vb)) * dir || a.id - b.id;
    });
  });

  let searchTimer: ReturnType<typeof setTimeout> | undefined;
  function searchChanged() {
    clearTimeout(searchTimer);
    searchTimer = setTimeout(syncUrl, 300);
  }
  function syncUrl() {
    const p = new URLSearchParams();
    if (filter !== 'all') p.set('group', filter);
    if (search.trim()) p.set('q', search.trim());
    const qs = p.toString();
    router.navigate(qs ? `/servers?${qs}` : '/servers', true);
  }

  // ---- selection (kept across group filters and searches) ----
  let picked = new SvelteMap<number, { name: string; host: string }>();
  let lastClicked = -1;
  let shownPicked = $derived(shown.filter((s) => picked.has(s.id)).length);
  let allShown = $derived(shown.length > 0 && shownPicked === shown.length);

  function toggle(s: Server, i: number, e: MouseEvent) {
    e.stopPropagation();
    const on = !picked.has(s.id);
    // Shift-click selects or clears the range since the last click.
    const range = e.shiftKey && lastClicked >= 0 ? shown.slice(Math.min(lastClicked, i), Math.max(lastClicked, i) + 1) : [s];
    for (const x of range) {
      if (on) picked.set(x.id, { name: x.name || x.host, host: x.host });
      else picked.delete(x.id);
    }
    lastClicked = i;
  }

  function toggleAll() {
    const on = !allShown;
    for (const s of shown) {
      if (on) picked.set(s.id, { name: s.name || s.host, host: s.host });
      else picked.delete(s.id);
    }
  }

  let bulkDeleteOpen = $state(false);
  let moveOpen = $state(false);
  let moveTo = $state(0);
  let moveBusy = $state(false);
  let moveError = $state('');
  let pickedNames = $derived([...picked.values()].map((v) => v.name));

  function newProcess() {
    try {
      sessionStorage.setItem(NEW_PROCESS_SERVERS, JSON.stringify([...picked.keys()]));
    } catch {
      /* storage disabled: New Process opens without targets */
    }
    router.navigate('/processes/new?from=servers');
  }

  async function bulkDelete() {
    const res = await api.post<{ deleted: number }>('/servers/delete', { ids: [...picked.keys()] });
    toasts.success(`${res.deleted} ${res.deleted === 1 ? 'server' : 'servers'} deleted`);
    picked.clear();
    await reload();
  }

  function openMove() {
    moveTo = groups.find((g) => String(g.id) !== filter)?.id ?? groups[0]?.id ?? 0;
    moveError = '';
    moveOpen = true;
  }

  async function bulkMove(e: SubmitEvent) {
    e.preventDefault();
    moveBusy = true;
    moveError = '';
    try {
      const res = await api.post<{ moved: number }>('/servers/move', { ids: [...picked.keys()], group_id: Number(moveTo) });
      const g = groups.find((x) => x.id === Number(moveTo));
      toasts.success(`${res.moved} ${res.moved === 1 ? 'server' : 'servers'} moved to ${g?.name ?? 'the group'}`);
      picked.clear();
      moveOpen = false;
      await reload();
    } catch (err) {
      moveError = err instanceof Error ? err.message : 'Could not move the servers';
    } finally {
      moveBusy = false;
    }
  }

  let groupOpen = $state(false);
  let editingGroup = $state<Group | null>(null);
  let deleteGroupOpen = $state(false);
  let addOpen = $state(false);
  let editOpen = $state(false);
  let credOpen = $state(false);
  let deleteOpen = $state(false);
  let selected = $state<Server | null>(null);

  let defaultGroup = $derived(groups.find((g) => g.is_default));
  let currentGroup = $derived(filter === 'all' ? null : (groups.find((g) => String(g.id) === filter) ?? null));

  async function loadGroups() {
    groups = await api.get<Group[]>('/groups');
  }

  // Only the newest request is applied, so switching groups quickly never
  // shows the servers of a group that is no longer selected.
  let serversSeq = 0;
  async function loadServers() {
    const mine = ++serversSeq;
    const q = filter === 'all' ? '' : `?group=${encodeURIComponent(filter)}`;
    const list = await api.get<Server[]>('/servers' + q);
    if (mine === serversSeq) servers = list;
  }

  async function reload() {
    try {
      await Promise.all([loadGroups(), loadServers()]);
      loadError = '';
    } catch (e) {
      loadError = e instanceof Error ? e.message : 'Could not load servers';
    } finally {
      loading = false;
    }
  }

  onMount(reload);

  function changeFilter(v: string) {
    filter = v;
    lastClicked = -1;
    syncUrl();
    loadServers().catch((e) => toasts.error(e.message));
  }

  function open(s: Server) {
    router.navigate(`/servers/${s.id}`);
  }

  function rowKey(e: KeyboardEvent, s: Server) {
    if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault();
      open(s);
    }
  }

  function action(e: MouseEvent, s: Server, which: 'edit' | 'cred' | 'delete') {
    e.stopPropagation();
    selected = s;
    if (which === 'edit') editOpen = true;
    else if (which === 'cred') credOpen = true;
    else deleteOpen = true;
  }

  async function deleteServer() {
    if (!selected) return;
    await api.del(`/servers/${selected.id}`);
    picked.delete(selected.id);
    toasts.success(`Server ${selected.name} deleted`);
    await reload();
  }

  async function deleteGroup() {
    if (!currentGroup) return;
    const res = await api.del<{ servers_moved: number }>(`/groups/${currentGroup.id}`);
    toasts.success(
      res.servers_moved
        ? `Group deleted. ${res.servers_moved} server(s) moved to ${defaultGroup?.name ?? 'the default group'}.`
        : 'Group deleted',
    );
    filter = 'all';
    syncUrl();
    await reload();
  }
</script>

<div class="page-header">
  <div>
    <h1>Servers</h1>
    <p class="muted">
      {#if search.trim() && shown.length !== servers.length}{shown.length} of {/if}{servers.length}
      {servers.length === 1 ? 'server' : 'servers'}{currentGroup ? ` in ${currentGroup.name}` : ''}
    </p>
  </div>
  <div class="actions">
    <button class="btn" type="button" onclick={() => { editingGroup = null; groupOpen = true; }}>
      <Icon name="plus" /> Add group
    </button>
    <button class="btn btn-primary" type="button" onclick={() => (addOpen = true)}>
      <Icon name="plus" /> Add server
    </button>
  </div>
</div>

<div class="toolbar">
  <label class="inline-label" for="group-filter">Group</label>
  <select id="group-filter" value={filter} onchange={(e) => changeFilter((e.currentTarget as HTMLSelectElement).value)}>
    <option value="all">All groups</option>
    {#each groups as g}
      <option value={String(g.id)}>{g.name} ({g.server_count})</option>
    {/each}
  </select>
  <div class="picker-search-row srv-search">
    <Icon name="search" size={16} />
    <input
      type="search"
      placeholder="Search name, IP, country or datacenter"
      bind:value={search}
      oninput={searchChanged}
      aria-label="Search servers"
    />
  </div>
  {#if currentGroup}
    <span class="muted group-desc">{currentGroup.description}</span>
    <button class="btn btn-sm" type="button" onclick={() => { editingGroup = currentGroup; groupOpen = true; }}>
      <Icon name="edit" size={15} /> Edit group
    </button>
    {#if !currentGroup.is_default}
      <button class="btn btn-sm btn-danger-ghost" type="button" onclick={() => (deleteGroupOpen = true)}>
        <Icon name="trash" size={15} /> Delete group
      </button>
    {/if}
  {/if}
</div>

{#if loadError}
  <p class="form-error" role="alert">{loadError}</p>
{:else if loading}
  <div class="table-skeleton" aria-busy="true"></div>
{:else if servers.length === 0}
  <EmptyState icon="server" title={currentGroup ? 'No servers in this group' : 'No servers yet'}>
    <p>Add a server by IP address, or import many at once from a TXT file.</p>
    <button class="btn btn-primary" type="button" onclick={() => (addOpen = true)}><Icon name="plus" /> Add server</button>
  </EmptyState>
{:else}
  {#if shown.length === 0}
    <EmptyState icon="search" title="No server matches “{search.trim()}”">
      <p>Search looks at the name, IP address, country, city and datacenter{currentGroup ? ` of servers in ${currentGroup.name}` : ''}.</p>
      <button class="btn" type="button" onclick={() => { search = ''; syncUrl(); }}>Clear search</button>
    </EmptyState>
  {:else}
  <div class="table-wrap">
    <table class="table table-clickable srv-table">
      <thead>
        <tr>
          <th class="col-check">
            <input
              type="checkbox"
              checked={allShown}
              indeterminate={shownPicked > 0 && !allShown}
              onchange={toggleAll}
              aria-label={allShown ? 'Unselect the servers shown' : 'Select the servers shown'}
              title={search.trim() ? 'Select the servers matching the search' : 'Select all servers shown'}
            />
          </th>
          <th class="col-num hide-sm">#</th>
          {#snippet head(key: SortKey, text: string, cls = '')}
            <th class={cls} aria-sort={ariaSort(key)}>
              <button type="button" class="th-sort" class:active={sort?.key === key} onclick={() => sortBy(key)}>
                {text}
                <span class="th-arrow" aria-hidden="true">{sort?.key === key ? (sort.dir === 1 ? '▲' : '▼') : '↕'}</span>
              </button>
            </th>
          {/snippet}
          {@render head('name', 'Name')}
          {@render head('group', 'Group', 'hide-sm')}
          {@render head('ip', 'IP address')}
          {@render head('datacenter', 'Datacenter', 'hide-sm')}
          {@render head('country', 'Location', 'hide-sm')}
          {@render head('connected', 'Last connection', 'hide-md')}
          <th class="col-actions"><span class="visually-hidden">Actions</span></th>
        </tr>
      </thead>
      <tbody>
        {#each shown as s, i (s.id)}
          <tr tabindex="0" class:picked={picked.has(s.id)} onclick={() => open(s)} onkeydown={(e) => rowKey(e, s)} aria-label="Open {s.name}">
            <td class="col-check" onclick={(e) => e.stopPropagation()}>
              <input
                type="checkbox"
                checked={picked.has(s.id)}
                onclick={(e) => toggle(s, i, e)}
                aria-label="Select {s.name || s.host}"
              />
            </td>
            <td class="col-num muted hide-sm">{i + 1}</td>
            <td>
              <div class="cell-main">{s.name}</div>
              <div class="cell-sub show-sm">{s.group_name}</div>
            </td>
            <td class="hide-sm">{s.group_name}</td>
            <td>
              <span class="ip-cell">
                <span class="show-sm"><CountryFlag country={s.country} /></span>
                <span><code>{s.host}</code>{#if s.port !== 22}<span class="muted">:{s.port}</span>{/if}</span>
                <span class="copy-ip"><CopyButton value={s.host} label="Copy {s.host}" /></span>
              </span>
            </td>
            <td class="hide-sm">{s.datacenter}</td>
            <td class="hide-sm">
              {#if s.country === 'NA' && s.city === 'NA'}
                <span class="muted">NA</span>
              {:else}
                <span class="location-cell">
                  <CountryFlag country={s.country} />
                  <span>{countryName(s.country)}</span>
                  {#if s.city && s.city !== 'NA'}<span class="muted">· {s.city}</span>{/if}
                </span>
              {/if}
            </td>
            <td class="hide-md" title={formatDate(s.last_connected_at)}>{relativeTime(s.last_connected_at)}</td>
            <td class="col-actions">
              <div class="row-actions">
                <a class="icon-btn" href="/servers/{s.id}?tab=terminal" title="Live terminal" aria-label="Live terminal for {s.name}" use:link onclick={(e) => e.stopPropagation()}>
                  <Icon name="terminal" size={16} />
                </a>
                <button class="icon-btn hide-sm" type="button" title="Connection details" aria-label="Connection details for {s.name}" onclick={(e) => action(e, s, 'cred')}>
                  <Icon name="key" size={16} />
                </button>
                <button class="icon-btn hide-sm" type="button" title="Edit" aria-label="Edit {s.name}" onclick={(e) => action(e, s, 'edit')}>
                  <Icon name="edit" size={16} />
                </button>
                <button class="icon-btn hide-sm danger" type="button" title="Delete" aria-label="Delete {s.name}" onclick={(e) => action(e, s, 'delete')}>
                  <Icon name="trash" size={16} />
                </button>
              </div>
            </td>
          </tr>
        {/each}
      </tbody>
    </table>
  </div>
  {/if}
{/if}

{#if picked.size}
  <div class="bulk-bar" role="region" aria-label="Selected servers">
    <span class="bulk-count">
      <strong>{picked.size}</strong> {picked.size === 1 ? 'server' : 'servers'} selected
      {#if picked.size > shownPicked}<span class="muted">· {picked.size - shownPicked} not shown</span>{/if}
    </span>
    <button class="btn btn-sm btn-primary" type="button" onclick={newProcess}><Icon name="process" size={15} /> New process</button>
    <button class="btn btn-sm" type="button" onclick={openMove}><Icon name="folder" size={15} /> Move to group</button>
    <button class="btn btn-sm btn-danger-ghost" type="button" onclick={() => (bulkDeleteOpen = true)}><Icon name="trash" size={15} /> Delete</button>
    <button class="btn btn-sm" type="button" onclick={() => picked.clear()}>Clear selection</button>
  </div>
{/if}

<GroupDialog
  bind:open={groupOpen}
  group={editingGroup}
  onsaved={(g) => {
    toasts.success(editingGroup ? 'Group updated' : `Group ${g.name} added`);
    reload();
  }}
/>
<AddServerDialog
  bind:open={addOpen}
  {groups}
  defaultGroupId={currentGroup?.id ?? defaultGroup?.id ?? 0}
  onadded={() => {
    toasts.success('Server inventory updated');
    reload();
  }}
/>
<EditServerDialog
  bind:open={editOpen}
  server={selected}
  {groups}
  onsaved={() => {
    toasts.success('Server updated');
    reload();
  }}
/>
<CredentialsDialog bind:open={credOpen} server={selected} />
<ConfirmDialog bind:open={deleteOpen} title="Delete server" confirmLabel="Delete" danger onconfirm={deleteServer}>
  <p>Delete <strong>{selected?.name}</strong> ({selected?.host})? Its connection details are removed from SSHCab. Nothing is changed on the server itself.</p>
</ConfirmDialog>
<ConfirmDialog bind:open={bulkDeleteOpen} title="Delete servers" confirmLabel="Delete {picked.size} {picked.size === 1 ? 'server' : 'servers'}" danger onconfirm={bulkDelete}>
  <p>
    Delete <strong>{picked.size} {picked.size === 1 ? 'server' : 'servers'}</strong> from SSHCab?
    Their connection details are removed; nothing is changed on the servers themselves, and their process history stays.
  </p>
  <p class="muted">
    {pickedNames.slice(0, 5).join(', ')}{picked.size > 5 ? ` and ${picked.size - 5} more` : ''}
  </p>
</ConfirmDialog>
<Modal bind:open={moveOpen} title="Move to group" size="sm" busy={moveBusy}>
  <form id="move-form" onsubmit={bulkMove}>
    <p>Move <strong>{picked.size} {picked.size === 1 ? 'server' : 'servers'}</strong> to:</p>
    <select id="move-group" bind:value={moveTo} aria-label="Group">
      {#each groups as g}<option value={g.id}>{g.name} ({g.server_count})</option>{/each}
    </select>
    {#if moveError}<p class="form-error" role="alert">{moveError}</p>{/if}
  </form>
  {#snippet footer()}
    <button class="btn" type="button" onclick={() => (moveOpen = false)} disabled={moveBusy}>Cancel</button>
    <button class="btn btn-primary" type="submit" form="move-form" disabled={moveBusy || !moveTo}>{moveBusy ? 'Moving…' : 'Move'}</button>
  {/snippet}
</Modal>
<ConfirmDialog bind:open={deleteGroupOpen} title="Delete group" confirmLabel="Delete group" danger onconfirm={deleteGroup}>
  <p>
    Delete the group <strong>{currentGroup?.name}</strong>?
    {#if currentGroup?.server_count}
      Its {currentGroup.server_count} server(s) will be moved to <strong>{defaultGroup?.name}</strong>.
    {/if}
  </p>
</ConfirmDialog>
