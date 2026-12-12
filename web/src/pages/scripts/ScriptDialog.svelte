<script lang="ts">
  import { untrack } from 'svelte';
  import { api, ApiError, type Script, type ScriptInput } from '../../lib/api';
  import Modal from '../../components/Modal.svelte';
  import Field from '../../components/Field.svelte';
  import Icon from '../../components/Icon.svelte';
  import PasswordInput from '../../components/PasswordInput.svelte';

  let {
    open = $bindable(false),
    scriptId = 0,
    onsaved,
  }: { open?: boolean; scriptId?: number; onsaved: (s: Script) => void } = $props();

  let loading = $state(false);
  let busy = $state(false);
  let error = $state('');
  let fields = $state<Record<string, string>>({});

  let name = $state('');
  let pre = $state('');
  let sourceType = $state<'body' | 'command'>('command');
  let usePre = $state(false);
  let usePost = $state(false);
  let body = $state('');
  let installCommand = $state('');
  let post = $state('');
  let inputs = $state<ScriptInput[]>([]);

  $effect(() => {
    if (open) {
      const id = scriptId;
      untrack(() => fill(id));
    }
  });

  async function fill(id: number) {
    error = '';
    fields = {};
    name = pre = body = installCommand = post = '';
    sourceType = 'command';
    usePre = usePost = false;
    inputs = [];
    if (!id) return;
    loading = true;
    try {
      const s = await api.get<Script>(`/scripts/${id}`);
      name = s.name;
      pre = s.pre_install.join('\n');
      sourceType = s.source_type;
      body = s.body;
      installCommand = s.install_command;
      post = s.post_install.join('\n');
      usePre = s.pre_install.length > 0;
      usePost = s.post_install.length > 0;
      inputs = s.inputs.map((i) => ({ ...i }));
    } catch (e) {
      error = e instanceof Error ? e.message : 'Could not load the script';
    } finally {
      loading = false;
    }
  }

  function addInput(type: ScriptInput['type']) {
    inputs.push(type === 'match' ? { type, pattern: '', regex: false, value: '', timeout: '', repeat: false } : { type, value: '' });
  }

  function move(i: number, d: number) {
    const j = i + d;
    if (j < 0 || j >= inputs.length) return;
    [inputs[i], inputs[j]] = [inputs[j], inputs[i]];
  }

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    busy = true;
    error = '';
    fields = {};
    const payload = {
      name: name.trim(),
      pre_install: usePre ? pre : '',
      source_type: sourceType,
      body: sourceType === 'body' ? body : '',
      install_command: sourceType === 'command' ? installCommand : '',
      post_install: usePost ? post : '',
      inputs,
    };
    try {
      const saved = scriptId ? await api.put<Script>(`/scripts/${scriptId}`, payload) : await api.post<Script>('/scripts', payload);
      busy = false;
      open = false;
      onsaved(saved);
    } catch (err) {
      busy = false;
      if (err instanceof ApiError) {
        fields = err.fields;
        error = err.message;
      } else error = 'Could not save the script';
    }
  }
</script>

<Modal bind:open title={scriptId ? 'Edit script' : 'Add script'} size="lg" {busy}>
  {#if loading}
    <p class="muted">Loading…</p>
  {:else}
    <form id="script-form" onsubmit={submit} novalidate>
      <Field label="Script name" id="sc-name" required error={fields.name}>
        <input id="sc-name" bind:value={name} maxlength="128" aria-invalid={!!fields.name} />
      </Field>

      <label class="checkbox option-toggle"><input type="checkbox" bind:checked={usePre} /> Pre-install commands</label>
      {#if usePre}
        <Field label="Pre-install commands" id="sc-pre" hint="One command per line. Runs before the installation in the same shell; variable assignments such as VERSION=1.2 are visible to the script." error={fields.pre_install}>
          <textarea id="sc-pre" class="code" rows="3" bind:value={pre} spellcheck="false" placeholder="export DEBIAN_FRONTEND=noninteractive"></textarea>
        </Field>
      {/if}

      <div class="field">
        <span class="label-like">Installation</span>
        <div class="segmented" role="tablist" aria-label="Script source">
          <button type="button" role="tab" aria-selected={sourceType === 'command'} class:active={sourceType === 'command'} onclick={() => (sourceType = 'command')}>Single command</button>
          <button type="button" role="tab" aria-selected={sourceType === 'body'} class:active={sourceType === 'body'} onclick={() => (sourceType = 'body')}>Script body</button>
        </div>
        {#if sourceType === 'body'}
          <Field label="Script body" id="sc-body" hint="Bash script, stored in the SSHCab database. It is copied to a temporary file on each server, run with bash and removed afterwards." error={fields.body}>
            <textarea id="sc-body" class="code code-lg" rows="14" bind:value={body} spellcheck="false" placeholder={'#!/bin/bash\nset -e\napt-get update\napt-get install -y nginx'}></textarea>
          </Field>
        {:else}
          <Field label="Installation command" id="sc-cmd" hint="A single command, for example one that downloads and runs the real script." error={fields.install_command}>
            <input id="sc-cmd" class="code" bind:value={installCommand} spellcheck="false" placeholder="bash <(curl -fsSL https://example.com/install.sh)" />
          </Field>
        {/if}
      </div>

      <label class="checkbox option-toggle"><input type="checkbox" bind:checked={usePost} /> Post-install commands</label>
      {#if usePost}
        <Field label="Post-install commands" id="sc-post" hint="One command per line. Runs after a successful installation." error={fields.post_install}>
          <textarea id="sc-post" class="code" rows="3" bind:value={post} spellcheck="false" placeholder="systemctl restart nginx"></textarea>
        </Field>
      {/if}

      <div class="field">
        <span class="label-like">Script inputs</span>
        <p class="field-hint inputs-hint">
          Answers for prompts such as <code>read -p "Domain: " domain</code>. <strong>When prompt appears</strong> answers when the text
          shows up in the output; the pattern is literal text, or a regular expression (RE2 syntax, e.g. <code>Pass(word)?:</code>) when
          “Regex” is checked. <strong>In order</strong> values are sent one at a time whenever the script has been quiet for a second, for
          prompts no pattern matches. Scripts with inputs run in a terminal, so their output and errors are combined. Values are hidden in the output.
        </p>
        {#if fields.inputs}<p class="field-error">{fields.inputs}</p>{/if}
        {#if inputs.length}
          <ol class="inputs-list">
            {#each inputs as input, i}
              <li class="input-row" class:has-error={!!fields[`inputs.${i}`]}>
                <div class="input-row-head">
                  <span class="input-kind">{input.type === 'match' ? 'When prompt appears' : 'In order'}</span>
                  <div class="row-actions">
                    <button class="icon-btn" type="button" aria-label="Move up" disabled={i === 0} onclick={() => move(i, -1)}><Icon name="up" size={15} /></button>
                    <button class="icon-btn" type="button" aria-label="Move down" disabled={i === inputs.length - 1} onclick={() => move(i, 1)}><Icon name="down" size={15} /></button>
                    <button class="icon-btn danger" type="button" aria-label="Remove input" onclick={() => inputs.splice(i, 1)}><Icon name="trash" size={15} /></button>
                  </div>
                </div>
                <div class="input-grid" class:match={input.type === 'match'}>
                  {#if input.type === 'match'}
                    <div>
                      <label for="in-pat-{i}">Prompt</label>
                      <input id="in-pat-{i}" class="code" bind:value={input.pattern} placeholder="Domain:" spellcheck="false" />
                      <label class="checkbox"><input type="checkbox" bind:checked={input.regex} /> Regex</label>
                    </div>
                  {/if}
                  <div>
                    <label for="in-val-{i}">Value</label>
                    <PasswordInput id="in-val-{i}" bind:value={input.value} />
                  </div>
                  {#if input.type === 'match'}
                    <div>
                      <label for="in-to-{i}">Timeout</label>
                      <input id="in-to-{i}" bind:value={input.timeout} placeholder="none" spellcheck="false" />
                      <label class="checkbox"><input type="checkbox" bind:checked={input.repeat} /> Answer every time</label>
                    </div>
                  {/if}
                </div>
                {#if fields[`inputs.${i}`]}<p class="field-error">{fields[`inputs.${i}`]}</p>{/if}
              </li>
            {/each}
          </ol>
        {/if}
        <div class="row-wrap">
          <button class="btn btn-sm" type="button" onclick={() => addInput('match')}><Icon name="plus" size={15} /> When prompt appears</button>
          <button class="btn btn-sm" type="button" onclick={() => addInput('sequential')}><Icon name="plus" size={15} /> In order</button>
        </div>
      </div>
      {#if error}<p class="form-error" role="alert">{error}</p>{/if}
    </form>
  {/if}
  {#snippet footer()}
    <button class="btn" type="button" onclick={() => (open = false)} disabled={busy}>Cancel</button>
    <button class="btn btn-primary" type="submit" form="script-form" disabled={busy || loading}>{busy ? 'Saving…' : 'Save script'}</button>
  {/snippet}
</Modal>
