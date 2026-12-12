<script lang="ts">
  import { api, type Server } from '../../lib/api';
  import Modal from '../../components/Modal.svelte';
  import CopyButton from '../../components/CopyButton.svelte';

  let { open = $bindable(false), server }: { open?: boolean; server: Server | null } = $props();

  let creds = $state<{ host: string; port: number; username: string; password: string } | null>(null);
  let error = $state('');

  $effect(() => {
    if (!open || !server) return;
    creds = null;
    error = '';
    api
      .get<{ host: string; port: number; username: string; password: string }>(`/servers/${server.id}/credentials`)
      .then((c) => (creds = c))
      .catch((e) => (error = e.message));
  });
</script>

<Modal bind:open title="Connection details" size="sm" onclose={() => (creds = null)}>
  {#if error}
    <p class="form-error">{error}</p>
  {:else if !creds}
    <p class="muted">Loading…</p>
  {:else}
    <dl class="cred-list">
      <div>
        <dt>IP address</dt>
        <dd><code>{creds.host}</code><CopyButton value={creds.host} label="Copy IP address" /></dd>
      </div>
      <div>
        <dt>SSH port</dt>
        <dd><code>{creds.port}</code><CopyButton value={String(creds.port)} label="Copy port" /></dd>
      </div>
      <div>
        <dt>SSH username</dt>
        <dd><code>{creds.username}</code><CopyButton value={creds.username} label="Copy username" /></dd>
      </div>
      <div>
        <dt>SSH password</dt>
        <dd>
          {#if creds.password}
            <code>{creds.password}</code>
            <CopyButton value={creds.password} label="Copy password" />
          {:else}
            <span class="muted">No password (key authentication)</span>
          {/if}
        </dd>
      </div>
    </dl>
    <div class="cred-cmd">
      <span class="muted">SSH command</span>
      <code>ssh {creds.port !== 22 ? `-p ${creds.port} ` : ''}{creds.username}@{creds.host}</code>
      <CopyButton value={`ssh ${creds.port !== 22 ? `-p ${creds.port} ` : ''}${creds.username}@${creds.host}`} label="Copy SSH command" />
    </div>
  {/if}
  {#snippet footer()}
    <button class="btn" type="button" onclick={() => (open = false)}>Close</button>
  {/snippet}
</Modal>
