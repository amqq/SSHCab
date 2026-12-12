<script lang="ts">
  import { editor } from './context';
  import Icon from '../Icon.svelte';
  import FileLibrary from '../FileLibrary.svelte';
  import type { LibraryFile } from '../../lib/api';
  import { checkLabels, stepTitle, type Step, type CheckType } from '../../lib/templates';

  // Edits one step in place.
  let { step = $bindable(), avail, names }: { step: Step; avail: Step[]; names: Map<string, string> } = $props();

  const ed = editor();
  const uid = $derived(step.id);

  function pickFile(f: LibraryFile) {
    if (!step.upload!.file_name) step.upload!.file_name = f.name;
    if (!ed.files.some((x) => x.id === f.id)) ed.files.push(f);
    ed.lookup.files.set(f.id, f.name);
  }

  function urlChanged() {
    const u = step.upload!;
    if (u.file_name) return;
    try {
      const last = new URL(u.url ?? '').pathname.split('/').filter(Boolean).pop();
      if (last) u.file_name = decodeURIComponent(last);
    } catch {
      /* not a URL yet */
    }
  }
</script>

<div class="field">
  <label for="st-name-{uid}">Step name</label>
  <input id="st-name-{uid}" bind:value={step.name} placeholder={stepTitle({ ...step, name: '' }, ed.lookup)} maxlength="128" />
</div>

{#if step.type === 'command' && step.command}
  <div class="field">
    <label for="st-cmd-{uid}">Commands</label>
    <textarea id="st-cmd-{uid}" class="code terminal-editor" rows="5" bind:value={step.command.commands} spellcheck="false" placeholder="cat /etc/os-release"></textarea>
    <p class="field-hint">Run in one shell with set -e. Each step has its own shell, so cd does not carry over to the next step.</p>
  </div>
{:else if step.type === 'script' && step.script}
  <div class="field">
    <label for="st-script-{uid}">Script</label>
    <select id="st-script-{uid}" bind:value={step.script.script_id}>
      <option value={0} disabled>Choose a script…</option>
      {#each ed.scripts as s}<option value={s.id}>{s.name}</option>{/each}
    </select>
    {#if ed.scripts.length === 0}<p class="field-hint">No scripts yet. Create one on the Scripts page.</p>{/if}
  </div>
{:else if step.type === 'upload' && step.upload}
  <div class="field">
    <span class="label-like">File source</span>
    <div class="segmented" role="tablist" aria-label="File source">
      <button type="button" role="tab" aria-selected={step.upload.source === 'library'} class:active={step.upload.source === 'library'} onclick={() => (step.upload!.source = 'library')}>Library file</button>
      <button type="button" role="tab" aria-selected={step.upload.source === 'url'} class:active={step.upload.source === 'url'} onclick={() => (step.upload!.source = 'url')}>HTTP URL</button>
    </div>
    {#if step.upload.source === 'library'}
      <FileLibrary bind:selectedId={step.upload.file_id} onselect={pickFile} />
    {:else}
      <input type="url" aria-label="URL" bind:value={step.upload.url} onchange={urlChanged} placeholder="https://example.com/nginx.conf" spellcheck="false" />
    {/if}
  </div>
  <div class="grid-2">
    <div class="field">
      <label for="st-dir-{uid}">Destination directory</label>
      <input id="st-dir-{uid}" class="code" bind:value={step.upload.dest_dir} placeholder="/etc/nginx" spellcheck="false" />
    </div>
    <div class="field">
      <label for="st-fn-{uid}">Destination file name</label>
      <input id="st-fn-{uid}" class="code" bind:value={step.upload.file_name} spellcheck="false" />
    </div>
  </div>
  <label class="checkbox"><input type="checkbox" bind:checked={step.upload.create_dir} /> Create the directory if missing</label>
  <label class="checkbox"><input type="checkbox" bind:checked={step.upload.overwrite} /> Replace an existing file</label>
{:else if step.type === 'condition' && step.condition}
  <p class="field-hint">Branches are checked in order; the first that matches runs. Checks use the stdout and exit code of an earlier step.</p>
  {#each step.condition.branches as b, bi (b.id)}
    <div class="branch-form">
      <div class="input-row-head">
        <span class="input-kind">{bi === 0 ? 'If' : 'Else if'}</span>
        <button class="icon-btn danger" type="button" aria-label="Remove branch" disabled={step.condition.branches.length === 1} onclick={() => step.condition!.branches.splice(bi, 1)}>
          <Icon name="trash" size={15} />
        </button>
      </div>
      <div class="branch-grid">
        <div>
          <label for="br-step-{b.id}">Step to check</label>
          <select id="br-step-{b.id}" bind:value={b.when.step_id}>
            <option value="" disabled>Choose a step…</option>
            {#each avail as a}<option value={a.id}>{names.get(a.id) ?? a.id}</option>{/each}
          </select>
        </div>
        <div>
          <label for="br-check-{b.id}">Check</label>
          <select id="br-check-{b.id}" bind:value={b.when.check}>
            {#each Object.entries(checkLabels) as [k, label]}<option value={k as CheckType}>{label}</option>{/each}
          </select>
        </div>
      </div>
      <div class="branch-value">
        <label for="br-val-{b.id}">{b.when.check.startsWith('exit') ? 'Exit code' : b.when.check === 'regex' ? 'Regular expression' : 'Text'}</label>
        {#if b.when.check.startsWith('exit')}
          <input id="br-val-{b.id}" class="code" inputmode="numeric" bind:value={b.when.value} placeholder="0" spellcheck="false" />
        {:else}
          <textarea
            id="br-val-{b.id}"
            class="code"
            rows="3"
            bind:value={b.when.value}
            spellcheck="false"
            placeholder={b.when.check === 'regex' ? '(?i)ubuntu|debian' : 'Ubuntu'}
          ></textarea>
        {/if}
      </div>
      <label class="branch-label-field">
        <span>Label (optional)</span>
        <input bind:value={b.label} placeholder="Ubuntu" maxlength="64" />
      </label>
    </div>
  {/each}
{/if}
