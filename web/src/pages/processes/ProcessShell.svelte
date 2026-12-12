<script lang="ts">
  import { link } from '../../lib/router.svelte';
  import { formatDate, formatBytes } from '../../lib/format';
  import { processName, type ProcessView, type TargetView } from '../../lib/stream';
  import Icon from '../../components/Icon.svelte';
  import StatusBadge from '../../components/StatusBadge.svelte';
  import LiveOutput from '../../components/LiveOutput.svelte';

  // Read-only view of one server's output in a process.
  let { processId, targetId }: { processId: number; targetId: number } = $props();

  let target = $state<TargetView | null>(null);
  let proc = $state<ProcessView | null>(null);
</script>

<a class="back-link" href="/processes/{processId}" use:link><Icon name="back" size={16} /> {proc ? processName(proc) : 'Process'}</a>

<div class="page-header">
  <div>
    <h1>{target?.server_name ?? 'Server'}</h1>
    <p class="muted">
      <code>{target?.host ?? ''}</code>
      {#if target?.started_at} · started {formatDate(target.started_at)}{/if}
      {#if target?.combined} · terminal output (stdout and stderr combined){:else if target} · <span class="stderr-hint">stderr in red</span>{/if}
    </p>
  </div>
  <div class="actions">
    {#if target}<StatusBadge status={target.status} />{/if}
  </div>
</div>

{#if target?.error}
  <p class="form-error">{target.error}{#if target.exit_code !== null && !target.error.includes('Exit code')} (exit code {target.exit_code}){/if}</p>
{/if}
{#if target?.bytes_total}
  <div class="card progress-card">
    <div class="progress-head"><span>Upload</span><span class="muted">{formatBytes(target.bytes_done)} / {formatBytes(target.bytes_total)}</span></div>
    <div class="bar bar-lg"><span class="bar-fill ok" style:width="{(target.bytes_done / target.bytes_total) * 100}%"></span></div>
  </div>
{/if}
{#if target?.steps?.length}
  <div class="card steps-card">
    <h2 class="card-title">Template steps</h2>
    <ol class="step-results">
      {#each target.steps as st, i (st.id + i)}
        <li>
          <StatusBadge status={st.status} />
          <span class="cell-main">{st.name}</span>
          {#if st.branch}<span class="muted">→ {st.branch}</span>{/if}
          {#if st.exit_code !== null && st.exit_code !== undefined && st.type !== 'condition'}<span class="muted">exit {st.exit_code}</span>{/if}
          {#if st.error}<span class="bad-text">{st.error}</span>{/if}
        </li>
      {/each}
    </ol>
  </div>
{/if}
{#if target?.truncated}
  <p class="notice">The output exceeded the output limit from Settings and was cut; the full output is not stored.</p>
{/if}

<LiveOutput {processId} {targetId} height="calc(100vh - 260px)" ontarget={(t) => (target = t)} onprocess={(p) => (proc = p)} />
<p class="field-hint">This view is read-only. Use the server's Live terminal to run commands interactively.</p>
