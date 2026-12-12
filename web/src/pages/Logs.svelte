<script lang="ts">
  import { onMount } from 'svelte';
  import { api } from '../lib/api';
  import { toasts } from '../lib/toast.svelte';
  import Icon from '../components/Icon.svelte';
  import EmptyState from '../components/EmptyState.svelte';

  // Shows SSHCab's own log file (logging.output in config.yaml), newest
  // first. Older entries load on demand.
  interface Entry {
    offset: number;
    time?: string;
    level: string;
    msg: string;
    attrs?: Record<string, unknown>;
  }
  interface Page {
    available: boolean;
    output?: string;
    file?: string;
    size?: number;
    entries: Entry[];
    next: number;
  }

  const LIMIT = 500;
  let entries = $state<Entry[]>([]);
  let next = $state(-1);
  let info = $state<Page | null>(null);
  let loading = $state(true);
  let loadingMore = $state(false);
  let error = $state('');
  let level = $state('');
  let query = $state('');
  let auto = $state(false);
  let expanded = $state<number | null>(null);

  function params(before: number) {
    const p = new URLSearchParams({ limit: String(LIMIT), before: String(before) });
    if (level) p.set('level', level);
    if (query.trim()) p.set('q', query.trim());
    return p.toString();
  }

  // Each new first-page load supersedes older requests, so a slow response
  // for an old filter never replaces newer results.
  let seq = 0;
  let pages = $state(1); // pages loaded; auto-refresh pauses after "Load older"

  async function load() {
    const mine = ++seq;
    try {
      const page = await api.get<Page>(`/logs?${params(-1)}`);
      if (mine !== seq) return;
      info = page;
      entries = page.entries;
      next = page.next;
      pages = 1;
      error = '';
    } catch (e) {
      if (mine !== seq) return;
      error = e instanceof Error ? e.message : 'Could not read the log file';
    } finally {
      if (mine === seq) loading = false;
    }
  }

  async function loadOlder() {
    if (next < 0 || loadingMore) return;
    const mine = seq;
    loadingMore = true;
    try {
      const page = await api.get<Page>(`/logs?${params(next)}`);
      if (mine !== seq) return; // the filter changed meanwhile
      entries = [...entries, ...page.entries];
      next = page.next;
      pages++;
    } catch (e) {
      toasts.error(e instanceof Error ? e.message : 'Could not read the log file');
    } finally {
      loadingMore = false;
    }
  }

  let searchTimer: ReturnType<typeof setTimeout> | undefined;
  function filtersChanged() {
    clearTimeout(searchTimer);
    searchTimer = setTimeout(() => {
      loading = true;
      load();
    }, 250);
  }

  onMount(() => {
    load();
    const t = setInterval(() => {
      if (auto && !document.hidden && !loadingMore && pages === 1) load();
    }, 5000);
    return () => {
      clearInterval(t);
      clearTimeout(searchTimer);
    };
  });

  const timeFmt = new Intl.DateTimeFormat(undefined, {
    month: 'short',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
  });

  function fmtTime(t?: string) {
    return t ? timeFmt.format(new Date(t)) : '';
  }

  function fmtValue(v: unknown): string {
    if (v === null || v === undefined) return '';
    if (typeof v === 'object') return JSON.stringify(v);
    return String(v);
  }

  function formatSize(n: number) {
    if (n < 1024) return `${n} B`;
    if (n < 1 << 20) return `${(n / 1024).toFixed(1)} KiB`;
    return `${(n / (1 << 20)).toFixed(1)} MiB`;
  }
</script>

<div class="page-header">
  <div>
    <h1>Logs</h1>
    <p class="muted">
      SSHCab's own log{#if info?.file}: <code>{info.file}</code>{#if info.size !== undefined}&nbsp;· {formatSize(info.size)}{/if}{/if}
    </p>
  </div>
  <div class="actions">
    <label class="checkbox auto-refresh" title={auto && pages > 1 ? 'Paused while older entries are shown; Refresh goes back to the newest' : undefined}>
      <input type="checkbox" bind:checked={auto} /> Auto-refresh{#if auto && pages > 1}<span class="muted">&nbsp;(paused)</span>{/if}
    </label>
    <button class="btn" type="button" onclick={() => { loading = true; load(); }}><Icon name="refresh" /> Refresh</button>
  </div>
</div>

{#if info && !info.available}
  <EmptyState icon="logs" title="Logs are not written to a file">
    <p>
      <code>logging.output</code> in config.yaml is <code>{info.output}</code>, so there is no log file to show here.
      Set it to a file path, for example <code>./data/sshcab.log</code>, and restart SSHCab.
    </p>
  </EmptyState>
{:else}
  <div class="toolbar">
    <label class="inline-label" for="log-level">Level</label>
    <select id="log-level" bind:value={level} onchange={filtersChanged} class="auto-width">
      <option value="">All</option>
      <option value="INFO">Info and above</option>
      <option value="WARN">Warnings and errors</option>
      <option value="ERROR">Errors only</option>
    </select>
    <div class="picker-search-row lib-search">
      <Icon name="search" size={16} />
      <input type="search" bind:value={query} oninput={filtersChanged} placeholder="Search messages, IPs, servers…" aria-label="Search logs" />
    </div>
    <span class="muted">{entries.length} {entries.length === 1 ? 'entry' : 'entries'} shown</span>
  </div>

  {#if error}
    <p class="form-error" role="alert">{error}</p>
  {:else if loading && !entries.length}
    <div class="table-skeleton" aria-busy="true"></div>
  {:else if entries.length === 0}
    <EmptyState icon="logs" title={level || query ? 'No entries match' : 'The log is empty'} />
  {:else}
    <div class="table-wrap">
      <table class="table log-table">
        <thead>
          <tr>
            <th class="col-time">Time</th>
            <th class="col-level">Level</th>
            <th>Message</th>
          </tr>
        </thead>
        <tbody>
          {#each entries as e (e.offset)}
            <tr class="log-row level-{(e.level || 'raw').toLowerCase()}" class:expanded={expanded === e.offset}>
              <td class="col-time muted">{fmtTime(e.time)}</td>
              <td class="col-level"><span class="log-level">{e.level || '—'}</span></td>
              <td class="log-msg">
                <button type="button" class="log-line" onclick={() => (expanded = expanded === e.offset ? null : e.offset)} aria-expanded={expanded === e.offset}>
                  <span class="log-text">{e.msg}</span>
                  {#if e.attrs}
                    <span class="log-attrs">
                      {#each Object.entries(e.attrs) as [k, v]}<span class="log-attr"><span class="muted">{k}=</span>{fmtValue(v)}</span>{/each}
                    </span>
                  {/if}
                </button>
                {#if expanded === e.offset && e.attrs}
                  <pre class="code-block log-json">{JSON.stringify(e.attrs, null, 2)}</pre>
                {/if}
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
    <div class="log-more">
      {#if next >= 0}
        <button class="btn" type="button" onclick={loadOlder} disabled={loadingMore}>{loadingMore ? 'Loading…' : 'Load older entries'}</button>
      {:else}
        <span class="muted">Start of the log file.</span>
      {/if}
    </div>
  {/if}
{/if}
