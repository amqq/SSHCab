<script lang="ts">
  import { onMount } from 'svelte';
  import { api, type Group, type Server, type Settings } from '../lib/api';
  import { toasts } from '../lib/toast.svelte';
  import Icon from '../components/Icon.svelte';
  import TargetPicker from '../components/TargetPicker.svelte';
  import ClusterSession, { SESSION_KEY, type Opening } from './cluster/ClusterSession.svelte';

  // Cluster Terminal: pick servers and a reference server, then type into
  // the reference terminal and have every attached terminal receive the
  // same keystrokes.

  let groups = $state<Group[]>([]);
  let servers = $state<Server[]>([]);
  let maxServers = $state(50);
  let loaded = $state(false);
  let selected = $state<number[]>([]);
  let referenceId = $state(0);
  let error = $state('');

  // A session in this tab survives reloads (the server keeps it for 60s).
  let opening = $state<Opening | null>(null);
  {
    const sid = sessionStorage.getItem(SESSION_KEY);
    if (sid) opening = { resume: sid };
  }

  onMount(async () => {
    try {
      const [g, s, settings] = await Promise.all([
        api.get<Group[]>('/groups'),
        api.get<Server[]>('/servers'),
        api.get<Settings>('/settings').catch(() => null),
      ]);
      groups = g;
      servers = s;
      if (settings?.cluster_max_servers) maxServers = settings.cluster_max_servers;
    } catch (e) {
      toasts.error(e instanceof Error ? e.message : String(e));
    } finally {
      loaded = true;
    }
  });

  let chosen = $derived(servers.filter((s) => selected.includes(s.id)));

  $effect(() => {
    if (chosen.length && !chosen.some((s) => s.id === referenceId)) referenceId = chosen[0].id;
  });

  function start() {
    error = '';
    if (!chosen.length) {
      error = 'Select at least one server.';
      return;
    }
    if (chosen.length > maxServers) {
      error = `A Cluster Terminal can have at most ${maxServers} servers (Settings > Terminal).`;
      return;
    }
    opening = { start: { server_ids: chosen.map((s) => s.id), reference_id: referenceId } };
  }

  function ended(reason?: string) {
    opening = null;
    if (reason) toasts.info(reason);
  }
</script>

{#if opening}
  <ClusterSession {opening} {groups} {servers} {maxServers} onend={ended} />
{:else}
  <div class="page-header">
    <div>
      <h1>Cluster terminal</h1>
      <p class="muted">Type once and run the same keystrokes on several servers, each in its own SSH session.</p>
    </div>
  </div>

  <div class="card">
    <div class="field">
      <span class="label-like">Servers <span class="req">*</span></span>
      {#if loaded}
        <TargetPicker {groups} {servers} bind:selected />
      {:else}
        <p class="muted">Loading servers…</p>
      {/if}
      <p class="field-hint">At most {maxServers} servers per Cluster Terminal (Settings &gt; Terminal).</p>
    </div>

    <div class="field">
      <label for="cluster-ref">Reference server <span class="req">*</span></label>
      <select id="cluster-ref" bind:value={referenceId} disabled={!chosen.length} class="auto-width">
        {#each chosen as s (s.id)}
          <option value={s.id}>{s.name || s.host} ({s.host})</option>
        {/each}
      </select>
      <p class="field-hint">
        You type into the reference terminal. Its keystrokes go to every attached terminal, and the other outputs are compared with its output.
        You can switch the reference at any time.
      </p>
    </div>

    {#if error}<p class="form-error" role="alert">{error}</p>{/if}
    <div class="wizard-actions">
      <button class="btn btn-primary" type="button" onclick={start} disabled={!chosen.length}>
        <Icon name="terminal" /> Open {chosen.length || ''} {chosen.length === 1 ? 'terminal' : 'terminals'}
      </button>
    </div>
  </div>
{/if}
