<script lang="ts">
  import { onMount, tick } from 'svelte';
  import { api, ApiError, type Group, type Server, type Settings, type ScriptListItem, type LibraryFile } from '../../lib/api';
  import { router, link } from '../../lib/router.svelte';
  import { formatBytes, formatDate } from '../../lib/format';
  import { processName, type ProcessView } from '../../lib/stream';
  import type { TemplateListItem } from '../../lib/templates';
  import Icon from '../../components/Icon.svelte';
  import Field from '../../components/Field.svelte';
  import FileLibrary from '../../components/FileLibrary.svelte';
  import TargetPicker from '../../components/TargetPicker.svelte';
  import SearchPicker, { type PickerItem } from '../../components/SearchPicker.svelte';
  import ScriptPreview from './ScriptPreview.svelte';
  import TemplatePreview from './TemplatePreview.svelte';
  import { NEW_PROCESS_SERVERS } from './handoff';

  type PType = 'command' | 'script' | 'template' | 'upload';

  let step = $state(1);
  let groups = $state<Group[]>([]);
  let servers = $state<Server[]>([]);
  let scriptsList = $state<ScriptListItem[]>([]);
  let templatesList = $state<TemplateListItem[]>([]);
  let settings = $state<Settings | null>(null);
  let loadError = $state('');

  // step 1
  let name = $state('');
  let groupIds = $state<number[]>([]);
  let serverIds = $state<number[]>([]);

  // step 2
  let type = $state<PType | null>(null);
  let commands = $state('');
  let scriptId = $state(0);
  let templateId = $state(0);
  let source = $state<'library' | 'url'>('library');
  let file = $state<LibraryFile | null>(null);
  let fileId = $state(0);
  let url = $state('');
  let destDir = $state('');
  let fileName = $state('');
  let fileNameTouched = $state(false);

  // step 3
  let onError = $state<'continue' | 'stop'>('continue');
  let concurrency = $state(10);
  let createDir = $state(false);
  let overwrite = $state(false);
  let sampleId = $state(0);
  let checking = $state(false);
  let commandCheck = $state<any>(null);
  let uploadCheck = $state<any[] | null>(null);

  let busy = $state(false);
  let cloneNotes = $state<string[]>([]);
  let cloneOf = $state<ProcessView | null>(null);
  let error = $state('');
  let fields = $state<Record<string, string>>({});

  onMount(async () => {
    try {
      [groups, servers, scriptsList, templatesList, settings] = await Promise.all([
        api.get<Group[]>('/groups'),
        api.get<Server[]>('/servers'),
        api.get<ScriptListItem[]>('/scripts'),
        api.get<TemplateListItem[]>('/templates'),
        api.get<Settings>('/settings'),
      ]);
      concurrency = settings.default_concurrency;
      onError = settings.default_on_error as 'continue' | 'stop';
      const pre = router.query('server');
      if (pre) serverIds = [Number(pre)];
      if (router.query('from') === 'servers') {
        // A selection from the server list (see handoff.ts).
        try {
          const ids: unknown = JSON.parse(sessionStorage.getItem(NEW_PROCESS_SERVERS) ?? '[]');
          if (Array.isArray(ids)) serverIds = ids.filter((id) => servers.some((s) => s.id === id));
          sessionStorage.removeItem(NEW_PROCESS_SERVERS);
        } catch {
          /* nothing handed over */
        }
      }
      const cloneId = Number(router.query('clone'));
      if (cloneId) await prefillClone(cloneId);
      const preTpl = Number(router.query('template'));
      if (preTpl && templatesList.some((t) => t.id === preTpl)) {
        type = 'template';
        templateId = preTpl;
        name = templatesList.find((t) => t.id === preTpl)!.name;
      }
    } catch (e) {
      loadError = e instanceof Error ? e.message : 'Could not load data';
    }
  });

  // Fills the wizard from an earlier process and jumps to the review step.
  // Scripts and templates are selected by id, so the clone runs their latest
  // version (the same rule as for new processes).
  async function prefillClone(id: number) {
    const [p, libFiles] = await Promise.all([api.get<ProcessView>(`/processes/${id}`), api.get<LibraryFile[]>('/files')]);
    cloneOf = p;
    const cfg = p.config ?? {};
    const notes: string[] = [];
    name = p.name.trim() ? `Copy of ${p.name.trim()}` : '';

    const sel = p.targets ?? { groups: [], servers: [] };
    const wantGroups = sel.groups ?? [];
    const wantServers = sel.servers ?? [];
    groupIds = wantGroups.filter((g) => groups.some((x) => x.id === g.id)).map((g) => g.id);
    serverIds = wantServers.filter((s) => servers.some((x) => x.id === s.id)).map((s) => s.id);
    const lostG = wantGroups.length - groupIds.length;
    const lostS = wantServers.length - serverIds.length;
    if (lostG) notes.push(`${lostG} group${lostG === 1 ? '' : 's'} of the original process no longer exist${lostG === 1 ? 's' : ''} and ${lostG === 1 ? 'was' : 'were'} removed.`);
    if (lostS) notes.push(`${lostS} server${lostS === 1 ? '' : 's'} of the original process no longer exist${lostS === 1 ? 's' : ''} and ${lostS === 1 ? 'was' : 'were'} removed.`);

    concurrency = Math.min(p.concurrency, settings?.max_concurrency ?? p.concurrency);
    onError = p.on_error;
    type = p.type;
    let targetStep = 3;
    if (cfg.command) {
      commands = cfg.command.commands;
    } else if (cfg.script) {
      if (scriptsList.some((s) => s.id === cfg.script.id)) scriptId = cfg.script.id;
      else {
        notes.push(`The script "${cfg.script.name}" no longer exists. Choose another script.`);
        targetStep = 2;
      }
    } else if (cfg.template) {
      if (templatesList.some((t) => t.id === cfg.template.id)) templateId = cfg.template.id;
      else {
        notes.push(`The template "${cfg.template.name}" no longer exists. Choose another template.`);
        targetStep = 2;
      }
    } else if (cfg.upload) {
      const u = cfg.upload;
      source = u.source;
      url = u.url ?? '';
      destDir = u.dest_dir;
      fileName = u.file_name;
      fileNameTouched = true;
      createDir = !!u.create_dir;
      overwrite = !!u.overwrite;
      if (u.source === 'library') {
        const f = libFiles.find((x) => x.id === u.file_id);
        if (f) {
          file = f;
          fileId = f.id;
        } else {
          notes.push(`The file "${u.source_name}" is no longer in the file library. Choose or upload a file.`);
          targetStep = 2;
        }
      }
    }
    if (!targets.length) {
      notes.push('None of the original targets exist anymore. Select servers.');
      targetStep = 1;
    }
    cloneNotes = notes;
    step = targetStep;
  }

  // Servers the process will run on (groups expanded, duplicates removed).
  let targets = $derived.by(() => {
    const ids = new Set(serverIds);
    for (const s of servers) if (groupIds.includes(s.group_id)) ids.add(s.id);
    return servers.filter((s) => ids.has(s.id));
  });

  $effect(() => {
    if (targets.length && !targets.some((t) => t.id === sampleId)) sampleId = targets[0].id;
  });

  // Default the destination file name from the source.
  $effect(() => {
    if (fileNameTouched) return;
    if (source === 'library' && file) fileName = file.name;
    if (source === 'url') {
      try {
        const last = new URL(url).pathname.split('/').filter(Boolean).pop();
        fileName = last ? decodeURIComponent(last) : '';
      } catch {
        fileName = '';
      }
    }
  });

  // Checks the current step; returns false and sets field errors if it is
  // incomplete.
  function validate(): boolean {
    if (step === 1) {
      if (!targets.length) fields.targets = 'Select at least one server or a group with servers';
    } else if (step === 2) {
      if (!type) fields.type = 'Choose a process type';
      else if (type === 'command' && !commands.trim()) fields.commands = 'Enter at least one command';
      else if (type === 'script' && !scriptId) fields.script_id = 'Select a script';
      else if (type === 'template' && !templateId) fields.template_id = 'Select a template';
      else if (type === 'upload') {
        if (source === 'library' && !fileId) fields.file_id = 'Select or upload a file';
        if (source === 'url' && !/^https?:\/\/.+/i.test(url.trim())) fields.url = 'Enter an http:// or https:// URL';
        if (!destDir.trim()) fields.dest_dir = 'Enter the destination directory';
        if (!fileName.trim()) fields.file_name = 'Enter the destination file name';
      }
    }
    return Object.keys(fields).length === 0;
  }

  async function next() {
    fields = {};
    error = '';
    if (!validate()) return;
    commandCheck = null;
    uploadCheck = null;
    step++;
    await tick();
    document.querySelector('.np-main')?.scrollIntoView({ block: 'start', behavior: 'smooth' });
  }

  // Completed steps can be reopened from the step list or the review.
  function goTo(n: number) {
    if (busy || n >= step) return;
    fields = {};
    error = '';
    step = n;
  }

  function onKey(e: KeyboardEvent) {
    if (e.key !== 'Enter' || !(e.ctrlKey || e.metaKey) || busy) return;
    if (document.querySelector('.modal[open]')) return;
    e.preventDefault();
    if (step < 3) next();
    else run();
  }

  function spec() {
    const base: any = {
      name: name.trim(),
      type,
      server_ids: serverIds,
      group_ids: groupIds,
      concurrency: Number(concurrency),
      on_error: onError,
    };
    if (type === 'command') base.command = { commands };
    if (type === 'script') base.script = { script_id: scriptId };
    if (type === 'template') base.template = { template_id: templateId };
    if (type === 'upload')
      base.upload = {
        source,
        file_id: source === 'library' ? fileId : 0,
        url: source === 'url' ? url.trim() : '',
        dest_dir: destDir.trim(),
        file_name: fileName.trim(),
        create_dir: createDir,
        overwrite,
      };
    return base;
  }

  async function runCheck() {
    checking = true;
    error = '';
    try {
      if (type === 'command') {
        commandCheck = await api.post('/processes/check/command', { server_id: sampleId, commands });
      } else if (type === 'upload') {
        uploadCheck = await api.post<any[]>('/processes/check/upload', {
          server_ids: serverIds,
          group_ids: groupIds,
          dest_dir: destDir.trim(),
          file_name: fileName.trim(),
        });
        if (uploadCheck.some((c) => !c.error && !c.dir_exists)) createDir = true;
      }
    } catch (e) {
      error = e instanceof Error ? e.message : 'Check failed';
    } finally {
      checking = false;
    }
  }

  let uploadSummary = $derived.by(() => {
    if (!uploadCheck) return null;
    return {
      ok: uploadCheck.filter((c) => !c.error && c.dir_exists && !c.file_exists).length,
      missingDir: uploadCheck.filter((c) => !c.error && !c.dir_exists).length,
      exists: uploadCheck.filter((c) => !c.error && c.file_exists).length,
      errors: uploadCheck.filter((c) => c.error),
    };
  });

  async function run() {
    busy = true;
    error = '';
    fields = {};
    try {
      const p = await api.post<ProcessView>('/processes', spec());
      router.navigate(`/processes/${p.id}`);
    } catch (e) {
      busy = false;
      if (e instanceof ApiError) {
        fields = e.fields;
        error = e.message;
      } else error = 'Could not start the process';
    }
  }

  const types: { id: PType; label: string; desc: string; icon: string; disabled?: boolean }[] = [
    { id: 'command', label: 'Command Runner', desc: 'Run shell commands', icon: 'terminal' },
    { id: 'script', label: 'Script Runner', desc: 'Run a saved script', icon: 'script' },
    { id: 'template', label: 'Template Runner', desc: 'Run a saved workflow', icon: 'template' },
    { id: 'upload', label: 'File Uploader', desc: 'Send a file over SFTP', icon: 'upload' },
  ];
  const stepNames = ['Details and targets', 'Process type', 'Review and run'];
  const stepHints = [
    'Name the process and choose where it runs.',
    'Choose what runs on each server.',
    'Check the settings and start the process.',
  ];
  let typeInfo = $derived(types.find((t) => t.id === type));
  let selectedGroups = $derived(groups.filter((g) => groupIds.includes(g.id)));
  let selectedScript = $derived(scriptsList.find((s) => s.id === scriptId));
  let scriptItems = $derived<PickerItem[]>(
    scriptsList.map((s) => ({
      id: s.id,
      title: s.name,
      subtitle: s.source_type === 'body' ? 'Script body' : 'Single command',
      meta: `Last used ${formatDate(s.last_used_at)}`,
      badge: s.inputs ? `${s.inputs} input${s.inputs === 1 ? '' : 's'}` : undefined,
    })),
  );
  let templateItems = $derived<PickerItem[]>(
    templatesList.map((t) => ({
      id: t.id,
      title: t.name,
      subtitle: t.description || undefined,
      meta: `Last used ${formatDate(t.last_used_at)}`,
      badge: `${t.step_count} step${t.step_count === 1 ? '' : 's'}`,
    })),
  );
</script>

<svelte:window onkeydown={onKey} />

{#if loadError}
  <p class="form-error">{loadError}</p>
{:else}
  {#if cloneOf}
    <div class="notice clone-notice">
      <p>Cloned from <a href="/processes/{cloneOf.id}" use:link>{processName(cloneOf)}</a>. Review and change anything, then run it.</p>
      {#each cloneNotes as n}<p class="warn-text">{n}</p>{/each}
    </div>
  {/if}

  <ol class="steps np-steps" aria-label="Steps">
    {#each stepNames as s, i}
      {@const n = i + 1}
      <li class:done={step > n} class:current={step === n} aria-current={step === n ? 'step' : undefined}>
        {#if step > n}
          <button type="button" class="np-step-btn" onclick={() => goTo(n)} disabled={busy} title="Back to {s}">
            <span class="step-num"><Icon name="check" size={13} /></span> <span class="np-step-name">{s}</span>
          </button>
        {:else}
          <span class="step-num">{n}</span> <span class="np-step-name">{s}</span>
        {/if}
      </li>
    {/each}
  </ol>
  <div class="np-progress" aria-hidden="true"><span style:width="{(step / 3) * 100}%"></span></div>

  <div class="np-layout">
    <section class="card wizard np-main" aria-labelledby="np-step-title">
      <header class="np-head">
        <span class="np-kicker">Step {step} of 3</span>
        <h2 id="np-step-title">{stepNames[step - 1]}</h2>
        <p class="muted">{stepHints[step - 1]}</p>
      </header>

      {#if step === 1}
        <Field label="Process name" id="p-name" hint="Optional. Without a name the process is shown as Process #ID." error={fields.name}>
          <input
            id="p-name"
            bind:value={name}
            maxlength="128"
            placeholder="Update packages"
            autocomplete="off"
            onkeydown={(e) => {
              if (e.key === 'Enter' && !e.ctrlKey && !e.metaKey) {
                e.preventDefault();
                next();
              }
            }}
          />
        </Field>
        <div class="field">
          <span class="label-like">Targets <span class="req">*</span></span>
          <TargetPicker {groups} {servers} bind:groupIds bind:serverIds error={fields.targets} />
        </div>
      {:else if step === 2}
        <div class="type-grid" role="radiogroup" aria-label="Process type">
          {#each types as t}
            <button type="button" role="radio" aria-checked={type === t.id} class="type-card" class:selected={type === t.id} disabled={t.disabled} onclick={() => (type = t.id)}>
              <span class="type-icon"><Icon name={t.icon} size={20} /></span>
              <span class="type-text">
                <strong>{t.label}</strong>
                <span class="muted">{t.desc}</span>
              </span>
            </button>
          {/each}
        </div>
        {#if fields.type}<p class="field-error">{fields.type}</p>{/if}

        {#if type === 'command'}
          <Field label="Commands" id="p-commands" hint="One command per line, run in one shell on each server. The run stops at the first command that fails; cd and variables carry over to the next line." error={fields.commands}>
            <textarea id="p-commands" class="code terminal-editor" rows="10" bind:value={commands} spellcheck="false" placeholder={'apt-get update\napt-get -y upgrade'}></textarea>
          </Field>
        {:else if type === 'script'}
          <div class="field">
            <span class="label-like">Script</span>
            {#if fields.script_id}<p class="field-error">{fields.script_id}</p>{/if}
            <SearchPicker items={scriptItems} bind:selected={scriptId} label="Scripts" icon="script" placeholder="Search scripts by name or type">
              {#snippet empty()}<p class="muted">No scripts yet. <a href="/scripts" use:link>Create a script</a> first.</p>{/snippet}
              {#snippet preview(id)}<ScriptPreview {id} />{/snippet}
            </SearchPicker>
          </div>
        {:else if type === 'template'}
          <div class="field">
            <span class="label-like">Template</span>
            {#if fields.template_id}<p class="field-error">{fields.template_id}</p>{/if}
            <SearchPicker items={templateItems} bind:selected={templateId} label="Templates" icon="template" placeholder="Search templates by name or description">
              {#snippet empty()}<p class="muted">No templates yet. <a href="/templates/new" use:link>Create a template</a> first.</p>{/snippet}
              {#snippet preview(id)}<TemplatePreview {id} />{/snippet}
            </SearchPicker>
          </div>
        {:else if type === 'upload'}
          <div class="field">
            <span class="label-like">File source</span>
            <div class="segmented" role="tablist" aria-label="File source">
              <button type="button" role="tab" aria-selected={source === 'library'} class:active={source === 'library'} onclick={() => (source = 'library')}>Local file</button>
              <button type="button" role="tab" aria-selected={source === 'url'} class:active={source === 'url'} onclick={() => (source = 'url')}>HTTP URL</button>
            </div>
            {#if source === 'library'}
              {#if fields.file_id}<p class="field-error">{fields.file_id}</p>{/if}
              <FileLibrary bind:selectedId={fileId} onselect={(f) => (file = f)} />
            {:else}
              <Field label="URL" id="p-url" hint="SSHCab downloads the file once, then sends it to every server." error={fields.url}>
                <input id="p-url" type="url" bind:value={url} placeholder="https://example.com/app.tar.gz" spellcheck="false" />
              </Field>
            {/if}
          </div>
          <div class="grid-2">
            <Field label="Destination directory" id="p-dir" required hint="Absolute path, or ~/path for the SSH user's home." error={fields.dest_dir}>
              <input id="p-dir" class="code" bind:value={destDir} placeholder="/etc/nginx" spellcheck="false" />
            </Field>
            <Field label="Destination file name" id="p-fname" required error={fields.file_name}>
              <input id="p-fname" class="code" bind:value={fileName} oninput={() => (fileNameTouched = true)} spellcheck="false" />
            </Field>
          </div>
        {/if}
      {:else}
        <div class="review">
          <div class="np-review-block">
            <div class="np-review-head"><h3>What runs</h3><button class="link-btn" type="button" onclick={() => goTo(2)} disabled={busy}>Change</button></div>
            <dl class="kv">
              <dt>Type</dt><dd>{typeInfo?.label}</dd>
              {#if type === 'command'}
                <dt>Commands</dt><dd><pre class="code-block np-commands">{commands}</pre></dd>
              {:else if type === 'script'}
                <dt>Script</dt><dd>{selectedScript?.name}</dd>
              {:else if type === 'template'}
                <dt>Template</dt><dd>{templatesList.find((t) => t.id === templateId)?.name}</dd>
              {:else if type === 'upload'}
                <dt>Source</dt><dd class="np-break">{source === 'library' ? `${file?.name ?? ''} (${formatBytes(file?.size ?? 0)})` : url}</dd>
                <dt>Destination</dt><dd class="np-break"><code>{destDir.replace(/\/$/, '')}/{fileName}</code></dd>
              {/if}
            </dl>
          </div>
          <div class="np-review-block">
            <div class="np-review-head"><h3>Where</h3><button class="link-btn" type="button" onclick={() => goTo(1)} disabled={busy}>Change</button></div>
            <dl class="kv">
              <dt>Name</dt><dd>{name.trim() || 'Process #ID (no name)'}</dd>
              <dt>Targets</dt>
              <dd>
                {targets.length} {targets.length === 1 ? 'server' : 'servers'}{selectedGroups.length ? ` (groups: ${selectedGroups.map((g) => g.name).join(', ')})` : ''}
                <span class="np-chips">
                  {#each targets.slice(0, 12) as t (t.id)}<span class="np-chip">{t.name || t.host}</span>{/each}
                  {#if targets.length > 12}<span class="np-chip more">+{targets.length - 12} more</span>{/if}
                </span>
              </dd>
            </dl>
          </div>

          <div class="np-review-block">
            <h3>How</h3>
            <div class="np-settings">
              <fieldset class="field np-onerror">
                <legend class="label-like">If a server fails</legend>
                <label class="np-option" class:on={onError === 'continue'}>
                  <input type="radio" bind:group={onError} value="continue" />
                  <span><strong>Continue with the remaining servers</strong><span class="muted">Every server runs; failures are listed at the end.</span></span>
                </label>
                <label class="np-option" class:on={onError === 'stop'}>
                  <input type="radio" bind:group={onError} value="stop" />
                  <span><strong>Stop the process</strong><span class="muted">No new servers start after the first failure.</span></span>
                </label>
              </fieldset>
              <Field label="Concurrency" id="p-conc" hint="Servers processed at the same time (maximum {settings?.max_concurrency})" error={fields.concurrency}>
                <div class="input-suffix">
                  <input id="p-conc" type="number" min="1" max={settings?.max_concurrency} bind:value={concurrency} />
                  <span class="muted">max {settings?.max_concurrency}</span>
                </div>
              </Field>
            </div>

            {#if type === 'upload'}
              <div class="field">
                <label class="checkbox"><input type="checkbox" bind:checked={createDir} /> Create the destination directory if it does not exist</label>
                <label class="checkbox"><input type="checkbox" bind:checked={overwrite} /> Replace the file if it already exists</label>
              </div>
            {/if}
          </div>

          {#if type === 'command' || type === 'upload'}
            <div class="check-box">
              <div class="row-wrap">
                {#if type === 'command'}
                  <label for="p-sample" class="inline-label">Try it first</label>
                  <select id="p-sample" bind:value={sampleId} class="auto-width np-sample" aria-label="Sample server">
                    {#each targets as t}<option value={t.id}>{t.name || t.host} ({t.host})</option>{/each}
                  </select>
                  <button class="btn btn-sm" type="button" onclick={runCheck} disabled={checking}>{checking ? 'Running…' : 'Run on sample server'}</button>
                {:else}
                  <span class="inline-label">Try it first</span>
                  <button class="btn btn-sm" type="button" onclick={runCheck} disabled={checking}>{checking ? 'Checking servers…' : 'Check destination'}</button>
                {/if}
              </div>
              {#if commandCheck}
                <div class="check-result">
                  <p>
                    <strong>{commandCheck.server_name}</strong>:
                    {#if commandCheck.error}<span class="bad-text">{commandCheck.error}</span>{:else}<span class="ok-text">exit code 0</span>{/if}
                  </p>
                  {#if commandCheck.stdout}<pre class="code-block">{commandCheck.stdout}</pre>{/if}
                  {#if commandCheck.stderr}<pre class="code-block stderr">{commandCheck.stderr}</pre>{/if}
                </div>
              {/if}
              {#if uploadSummary}
                <div class="check-result">
                  <p>
                    {uploadSummary.ok} ready ·
                    <span class:warn-text={uploadSummary.missingDir}>{uploadSummary.missingDir} without the directory</span> ·
                    <span class:warn-text={uploadSummary.exists}>{uploadSummary.exists} with an existing file</span> ·
                    <span class:bad-text={uploadSummary.errors.length}>{uploadSummary.errors.length} unreachable</span>
                  </p>
                  {#if uploadSummary.missingDir && !createDir}<p class="warn-text">Enable “Create the destination directory”, or those servers will fail.</p>{/if}
                  {#if uploadSummary.exists && !overwrite}<p class="warn-text">Enable “Replace the file”, or those servers will fail.</p>{/if}
                  {#if uploadSummary.errors.length}
                    <ul class="result-list">
                      {#each uploadSummary.errors as c}<li><span>{c.server_name}</span><span class="reason">{c.error}</span></li>{/each}
                    </ul>
                  {/if}
                </div>
              {/if}
            </div>
          {/if}
        </div>
      {/if}

      {#if error}<p class="form-error" role="alert">{error}</p>{/if}

      <div class="wizard-actions np-actions">
        {#if step > 1}<button class="btn" type="button" onclick={() => goTo(step - 1)} disabled={busy}><Icon name="back" size={16} /> Back</button>{/if}
        <span class="np-actions-info muted">
          {targets.length} {targets.length === 1 ? 'server' : 'servers'}{typeInfo ? ` · ${typeInfo.label}` : ''}
        </span>
        <span class="spacer"></span>
        <kbd class="np-kbd" title="Ctrl+Enter or Cmd+Enter">Ctrl+Enter</kbd>
        {#if step < 3}
          <button class="btn btn-primary" type="button" onclick={next}>Next</button>
        {:else}
          <button class="btn btn-primary" type="button" onclick={run} disabled={busy}>{busy ? 'Starting…' : `Run on ${targets.length} ${targets.length === 1 ? 'server' : 'servers'}`}</button>
        {/if}
      </div>
    </section>

    <aside class="card np-summary" aria-label="Summary">
      <h2 class="card-title">Summary</h2>
      <dl class="np-sum">
        <dt>Name</dt>
        <dd>{name.trim() || 'No name'}</dd>
        <dt>Targets</dt>
        <dd>
          {#if targets.length}
            <strong>{targets.length}</strong> {targets.length === 1 ? 'server' : 'servers'}
            {#if selectedGroups.length}<span class="muted">· {selectedGroups.length} {selectedGroups.length === 1 ? 'group' : 'groups'}</span>{/if}
            <span class="np-chips">
              {#each targets.slice(0, 8) as t (t.id)}<span class="np-chip">{t.name || t.host}</span>{/each}
              {#if targets.length > 8}<span class="np-chip more">+{targets.length - 8}</span>{/if}
            </span>
          {:else}
            <span class="muted">None yet</span>
          {/if}
        </dd>
        <dt>Type</dt>
        <dd>
          {#if typeInfo}
            {typeInfo.label}
            {#if type === 'script' && selectedScript}<span class="muted">· {selectedScript.name}</span>{/if}
            {#if type === 'template' && templateId}<span class="muted">· {templatesList.find((t) => t.id === templateId)?.name}</span>{/if}
            {#if type === 'upload' && fileName}<span class="muted">· {fileName}</span>{/if}
          {:else}
            <span class="muted">Not chosen</span>
          {/if}
        </dd>
        {#if step === 3}
          <dt>On failure</dt>
          <dd>{onError === 'stop' ? 'Stop the process' : 'Continue'} · {concurrency} at a time</dd>
        {/if}
      </dl>
    </aside>
  </div>
{/if}
