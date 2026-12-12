<script lang="ts">
  import { untrack } from 'svelte';
  import { api, ApiError, type Group, type Server } from '../../lib/api';
  import Modal from '../../components/Modal.svelte';
  import Field from '../../components/Field.svelte';
  import KeyUpload from '../../components/KeyUpload.svelte';
  import PasswordInput from '../../components/PasswordInput.svelte';
  import CountrySelect from '../../components/CountrySelect.svelte';

  let {
    open = $bindable(false),
    server,
    groups,
    onsaved,
  }: { open?: boolean; server: Server | null; groups: Group[]; onsaved: (s: Server) => void } = $props();

  let busy = $state(false);
  let error = $state('');
  let fields = $state<Record<string, string>>({});

  let name = $state('');
  let groupId = $state(0);
  let host = $state('');
  let port = $state(22);
  let username = $state('');
  let password = $state('');
  let datacenter = $state('');
  let country = $state('');
  let city = $state('');
  let newKey = $state('');
  let keyFile = $state('');
  let passphrase = $state('');
  let removeKey = $state(false);

  $effect(() => {
    if (open && server) {
      const s = server;
      untrack(() => fill(s));
    }
  });

  function fill(s: Server) {
    error = '';
    fields = {};
    name = s.name;
    groupId = s.group_id;
    host = s.host;
    port = s.port;
    username = s.username;
    datacenter = s.datacenter;
    country = s.country;
    city = s.city;
    newKey = keyFile = passphrase = '';
    removeKey = false;
    password = '';
    // The password is not part of the server view; load it for editing.
    api
      .get<{ password: string }>(`/servers/${s.id}/credentials`)
      .then((c) => (password = c.password))
      .catch(() => {});
  }

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    if (!server) return;
    fields = {};
    error = '';
    busy = true;
    const body: Record<string, unknown> = {
      name: name.trim(),
      group_id: groupId,
      host: host.trim(),
      port: Number(port) || 0,
      username: username.trim(),
      password,
      datacenter,
      country,
      city,
    };
    if (newKey) {
      body.private_key = newKey;
      body.passphrase = passphrase;
    } else if (removeKey) {
      body.private_key = '';
    }
    try {
      const saved = await api.put<Server>(`/servers/${server.id}`, body);
      busy = false;
      open = false;
      onsaved(saved);
    } catch (err) {
      busy = false;
      if (err instanceof ApiError) {
        fields = err.fields;
        error = Object.keys(err.fields).length ? '' : err.message;
      } else error = 'Could not save the server';
    }
  }
</script>

<Modal bind:open title="Edit server" size="md" {busy}>
  {#if server}
    <form id="edit-server-form" onsubmit={submit} novalidate>
      <div class="grid-2">
        <Field label="Server name" id="ed-name" hint="Empty uses the hostname." error={fields.name}>
          <input id="ed-name" bind:value={name} maxlength="128" />
        </Field>
        <Field label="Server group" id="ed-group" error={fields.group_id}>
          <select id="ed-group" bind:value={groupId}>
            {#each groups as g}<option value={g.id}>{g.name}</option>{/each}
          </select>
        </Field>
      </div>
      <div class="grid-2 grid-host">
        <Field label="IP address" id="ed-host" required error={fields.host}>
          <input id="ed-host" bind:value={host} spellcheck="false" aria-invalid={!!fields.host} />
        </Field>
        <Field label="SSH port" id="ed-port" error={fields.port}>
          <input id="ed-port" type="number" min="1" max="65535" bind:value={port} />
        </Field>
      </div>
      <div class="grid-2">
        <Field label="SSH username" id="ed-user" required error={fields.username}>
          <input id="ed-user" bind:value={username} spellcheck="false" />
        </Field>
        <Field label="SSH password" id="ed-pass" error={fields.password}>
          <PasswordInput id="ed-pass" bind:value={password} autocomplete="new-password" />
        </Field>
      </div>
      <Field
        label="Private key"
        id="ed-key"
        hint={server.has_private_key && !newKey
          ? removeKey
            ? 'The key will be removed; the default key from Settings is used instead.'
            : `Current key: ${server.key_fingerprint || 'stored'}`
          : 'Optional. Without a key, the default key from Settings is used.'}
        error={fields.private_key}
      >
        <KeyUpload id="ed-key" bind:value={newKey} bind:filename={keyFile} onerror={(m) => (fields = { private_key: m })} />
        {#if server.has_private_key && !newKey}
          <label class="checkbox"><input type="checkbox" bind:checked={removeKey} /> Remove the stored key</label>
        {/if}
      </Field>
      {#if newKey}
        <Field label="Key passphrase" id="ed-passphrase" hint="Only needed for an encrypted key." error={fields.passphrase}>
          <PasswordInput id="ed-passphrase" bind:value={passphrase} />
        </Field>
      {/if}
      <div class="grid-3">
        <Field label="Datacenter / ISP" id="ed-dc" error={fields.datacenter}>
          <input id="ed-dc" bind:value={datacenter} maxlength="128" />
        </Field>
        <Field label="Country" id="ed-country" error={fields.country}>
          <CountrySelect id="ed-country" bind:value={country} />
        </Field>
        <Field label="City" id="ed-city" error={fields.city}>
          <input id="ed-city" bind:value={city} maxlength="128" />
        </Field>
      </div>
      <p class="field-hint">Changing the address, username, password or key tests the connection again before saving.</p>
      {#if error}<p class="form-error" role="alert">{error}</p>{/if}
    </form>
  {/if}
  {#snippet footer()}
    <button class="btn" type="button" onclick={() => (open = false)} disabled={busy}>Cancel</button>
    <button class="btn btn-primary" type="submit" form="edit-server-form" disabled={busy}>
      {busy ? 'Saving…' : 'Save'}
    </button>
  {/snippet}
</Modal>
