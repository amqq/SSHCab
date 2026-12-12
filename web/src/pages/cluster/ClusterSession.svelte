<script lang="ts" module>
  export const SESSION_KEY = 'sshcab-cluster-session';
  export type Opening = { resume: string } | { start: { server_ids: number[]; reference_id: number } };
</script>

<script lang="ts">
  import { onMount, tick } from 'svelte';
  import { api, type Group, type Server, type Settings } from '../../lib/api';
  import { router } from '../../lib/router.svelte';
  import { toasts } from '../../lib/toast.svelte';
  import { ClusterSocket, type ClusterMember, type ClusterWarning } from '../../lib/cluster';
  import Icon from '../../components/Icon.svelte';
  import Modal from '../../components/Modal.svelte';
  import ConfirmDialog from '../../components/ConfirmDialog.svelte';
  import TargetPicker from '../../components/TargetPicker.svelte';
  import { enableClipboard, loadXterm, termFont as fontFamily, termTheme } from '../../lib/xterm';

  let {
    opening,
    groups,
    servers,
    maxServers,
    onend,
  }: { opening: Opening; groups: Group[]; servers: Server[]; maxServers: number; onend: (reason?: string) => void } = $props();

  type Conn = 'connecting' | 'open' | 'reconnecting';
  let conn = $state<Conn>('connecting');
  let members = $state<ClusterMember[]>([]);
  let refId = $state(0);
  let size = $state({ cols: 120, rows: 32 });
  let previews = $state<Record<number, string[]>>({});
  let warnings = $state<ClusterWarning[]>([]);
  let showOutputDiffs = $state(readFlag('sshcab-cluster-output-diffs', true));

  function readFlag(key: string, def: boolean) {
    try {
      const v = localStorage.getItem(key);
      return v === null ? def : v === '1';
    } catch {
      return def;
    }
  }

  let viewerId = $state(0);
  let viewerSolo = $state(false);
  let addOpen = $state(false);
  let addSelected = $state<number[]>([]);
  let closeOpen = $state(false);
  let removeId = $state(0);
  let removeOpen = $state(false);

  let termEl: HTMLDivElement | undefined = $state();
  let viewerEl: HTMLDivElement | undefined = $state();

  type XTerm = import('@xterm/xterm').Terminal;
  let TerminalClass: typeof import('@xterm/xterm').Terminal | null = null;
  let term: XTerm | null = null;
  let fit: import('@xterm/addon-fit').FitAddon | null = null;
  let viewTerm: XTerm | null = null;
  let scrollback = 5000;

  let sock: ClusterSocket | null = null;
  let sessionId = '';
  let shownRef = 0; // whose output the reference terminal shows
  let ended = false;
  let retryUntil = 0;

  const byId = (id: number) => members.find((m) => m.id === id);
  let refMember = $derived(byId(refId));
  let viewer = $derived(byId(viewerId));
  let visibleWarnings = $derived(warnings.filter((w) => showOutputDiffs || w.kind !== 'output'));
  let hiddenCount = $derived(warnings.length - visibleWarnings.length);
  let attachedCount = $derived(members.filter((m) => m.attached && m.id !== refId).length);

  function handlers() {
    return {
      session(id: string) {
        sessionId = id;
        sessionStorage.setItem(SESSION_KEY, id);
        conn = 'open';
        retryUntil = 0;
        if (term) sock?.send({ type: 'resize', cols: term.cols, rows: term.rows });
      },
      state(s: { ref: number; cols: number; rows: number; members: ClusterMember[] }) {
        members = s.members;
        refId = s.ref;
        size = { cols: s.cols, rows: s.rows };
        if (viewerId && !byId(viewerId)) closeViewer();
      },
      size(cols: number, rows: number) {
        size = { cols, rows };
        viewTerm?.resize(cols, rows);
      },
      reset(id: number, role: 'ref' | 'view') {
        if (role === 'ref') {
          shownRef = id;
          term?.reset();
        } else if (id === viewerId) {
          viewTerm?.reset();
        }
      },
      output(id: number, data: Uint8Array) {
        if (id === shownRef) term?.write(data);
        if (id === viewerId) viewTerm?.write(data);
      },
      previews(items: { id: number; lines: string[] }[]) {
        const next = { ...previews };
        for (const it of items) next[it.id] = it.lines;
        previews = next;
      },
      warnings(items: ClusterWarning[]) {
        warnings = items;
      },
      warning(item: ClusterWarning) {
        warnings = [...warnings, item].slice(-500);
      },
      error(message: string) {
        if (!sessionId) {
          finish(message);
          return;
        }
        toasts.error(message);
      },
      closed(reason: string) {
        finish(reason);
      },
      dropped() {
        if (ended) return;
        if (!sessionId) {
          finish('Could not open the Cluster Terminal');
          return;
        }
        conn = 'reconnecting';
        if (!retryUntil) retryUntil = Date.now() + 55_000;
        if (Date.now() > retryUntil) {
          finish('The connection to SSHCab was lost');
          return;
        }
        setTimeout(() => {
          if (!ended) sock = new ClusterSocket(handlers(), { resume: sessionId });
        }, 1500);
      },
    };
  }

  // Closes a session whose socket is down (the page was left while it was
  // reconnecting): reattach just long enough to send close_all.
  function closeDetached(id: string) {
    const noop = () => {};
    const s: ClusterSocket = new ClusterSocket(
      {
        session: () => {
          s.send({ type: 'close_all' });
          setTimeout(() => s.close(), 200);
        },
        state: noop, size: noop, reset: noop, output: noop, previews: noop,
        warnings: noop, warning: noop, error: noop, closed: () => s.close(), dropped: noop,
      },
      { resume: id },
    );
  }

  function finish(reason?: string) {
    if (ended) return;
    ended = true;
    sessionStorage.removeItem(SESSION_KEY);
    sock?.close();
    onend(reason);
  }

  function beforeUnload(e: BeforeUnloadEvent) {
    if (!ended) e.preventDefault();
  }

  onMount(() => {
    let disposed = false;
    let cleanup = () => {};
    router.guard = () => ended || confirm('Leave the Cluster Terminal? All its terminals will be closed.');
    Promise.all([loadXterm(), api.get<Settings>('/settings').catch(() => null)]).then(([{ Terminal, FitAddon }, settings]) => {
      if (disposed || !termEl) return;
      TerminalClass = Terminal;
      scrollback = settings?.terminal_scrollback ?? 5000;
      term = new Terminal({ cursorBlink: true, scrollback, fontFamily, fontSize: 13.5, theme: termTheme });
      fit = new FitAddon();
      term.loadAddon(fit);
      term.open(termEl);
      enableClipboard(term);
      fit.fit();
      term.onData((d) => sock?.input(0, d));
      term.onResize(({ cols, rows }) => sock?.send({ type: 'resize', cols, rows }));
      const ro = new ResizeObserver(() => fit?.fit());
      ro.observe(termEl);
      if ('resume' in opening) {
        sock = new ClusterSocket(handlers(), { resume: opening.resume });
      } else {
        sock = new ClusterSocket(handlers(), { start: { ...opening.start, cols: term.cols, rows: term.rows } });
      }
      term.focus();
      cleanup = () => {
        ro.disconnect();
        term?.dispose();
      };
    }, () => {
      if (!disposed) finish('Could not load the terminal. Reload the page.');
    });
    return () => {
      disposed = true;
      router.guard = null;
      if (!ended) {
        // Leaving the page (after the confirmation) closes the session.
        ended = true;
        sessionStorage.removeItem(SESSION_KEY);
        if (sock?.open) {
          sock.send({ type: 'close_all' });
          const s = sock;
          setTimeout(() => s.close(), 200);
        } else {
          sock?.close();
          if (sessionId) closeDetached(sessionId);
        }
      }
      viewTerm?.dispose();
      cleanup();
    };
  });

  // ---- viewer ----

  async function openViewer(id: number) {
    if (id === refId) {
      term?.focus();
      return;
    }
    closeViewer();
    viewerId = id;
    viewerSolo = false;
    await tick();
    if (!TerminalClass || !viewerEl || viewerId !== id) return;
    viewTerm = new TerminalClass({
      cols: size.cols,
      rows: size.rows,
      scrollback,
      fontFamily,
      fontSize: 12,
      disableStdin: true,
      cursorBlink: false,
      theme: termTheme,
    });
    viewTerm.open(viewerEl);
    enableClipboard(viewTerm);
    viewTerm.onData((d) => {
      if (viewerSolo) sock?.input(viewerId, d);
    });
    sock?.send({ type: 'watch', id });
  }

  function closeViewer() {
    if (viewerId) sock?.send({ type: 'watch', id: 0 });
    viewTerm?.dispose();
    viewTerm = null;
    viewerId = 0;
    viewerSolo = false;
  }

  function toggleSolo() {
    viewerSolo = !viewerSolo;
    if (viewTerm) {
      viewTerm.options.disableStdin = !viewerSolo;
      viewTerm.options.cursorBlink = viewerSolo;
      if (viewerSolo) viewTerm.focus();
    }
  }

  // ---- actions ----

  function makeReference(id: number) {
    if (id === viewerId) closeViewer();
    sock?.send({ type: 'reference', id });
    term?.focus();
  }

  function setAttached(id: number, on: boolean) {
    sock?.send({ type: 'attach', id, on });
  }

  function askRemove(id: number) {
    removeId = id;
    removeOpen = true;
  }

  function remove() {
    if (removeId === viewerId) closeViewer();
    sock?.send({ type: 'remove', id: removeId });
  }

  function addServers() {
    if (!addSelected.length) return;
    if (members.length + addSelected.length > maxServers) {
      toasts.error(`A Cluster Terminal can have at most ${maxServers} servers (Settings > Terminal).`);
      return;
    }
    sock?.send({ type: 'add', server_ids: addSelected });
    addOpen = false;
  }

  function closeAll() {
    sock?.send({ type: 'close_all' });
  }

  function toggleOutputDiffs() {
    showOutputDiffs = !showOutputDiffs;
    try {
      localStorage.setItem('sshcab-cluster-output-diffs', showOutputDiffs ? '1' : '0');
    } catch {
      /* storage disabled */
    }
  }

  const stateLabels: Record<string, string> = {
    connecting: 'Connecting…',
    connected: 'Connected',
    closed: 'Shell exited',
    error: 'Error',
  };
  const kindLabels: Record<string, string> = { error: 'Error', exit: 'Exit code differs', output: 'Output differs' };
  const kindBadges: Record<string, string> = { error: 'bad', exit: 'warn', output: 'info' };
  const timeFmt = new Intl.DateTimeFormat(undefined, { hour: '2-digit', minute: '2-digit', second: '2-digit' });

  function role(m: ClusterMember) {
    if (m.id === refId) return 'Reference';
    return m.attached ? 'Attached' : 'Detached';
  }
</script>

<svelte:window onbeforeunload={beforeUnload} />

<div class="page-header">
  <div>
    <h1>Cluster terminal</h1>
    <p class="muted">
      {members.length} {members.length === 1 ? 'terminal' : 'terminals'} · reference: <strong>{refMember?.name ?? '—'}</strong> ·
      {attachedCount} attached
      {#if conn === 'reconnecting'}<span class="badge badge-warn">Reconnecting…</span>{/if}
    </p>
  </div>
  <div class="actions">
    <button class="btn" type="button" onclick={() => { addSelected = []; addOpen = true; }} disabled={members.length >= maxServers}>
      <Icon name="plus" /> Add servers
    </button>
    <button class="btn btn-danger" type="button" onclick={() => (closeOpen = true)}><Icon name="x" /> Close all terminals</button>
  </div>
</div>

<div class="cluster-layout">
  <section class="cluster-main" aria-label="Reference terminal">
    <div class="terminal-wrap cluster-terminal">
      <div class="terminal-bar">
        <span class="term-state state-{refMember?.state ?? 'connecting'}">
          <span class="term-dot"></span>
          <strong>{refMember?.name ?? 'Connecting…'}</strong>
          {#if refMember}<span class="cluster-bar-muted">{refMember.host} · Reference · {stateLabels[refMember.state]}</span>{/if}
        </span>
        <span class="spacer"></span>
        {#if refMember && (refMember.state === 'closed' || refMember.state === 'error')}
          <button class="btn btn-sm" type="button" onclick={() => sock?.send({ type: 'reconnect', id: refId })}><Icon name="refresh" size={14} /> Reconnect</button>
        {/if}
      </div>
      <div class="terminal-body">
        <div class="terminal-screen" bind:this={termEl} aria-label="Reference terminal"></div>
      </div>
    </div>
    <p class="field-hint">
      Every key you type here is sent to the reference and to all attached terminals. Tab completion and arrow-key history run on each server
      separately and can differ. Ctrl+C, <code>read</code> prompts and other interactive input are forwarded too.
    </p>
  </section>

  <aside class="cluster-list" aria-label="Terminals">
    {#each members as m (m.id)}
      <div class="cluster-card" class:is-ref={m.id === refId} class:detached={!m.attached && m.id !== refId}>
        <button class="cluster-card-main" type="button" onclick={() => openViewer(m.id)} title={m.id === refId ? 'Reference terminal' : 'View output'}>
          <span class="cluster-card-head">
            <span class="term-state state-{m.state}"><span class="term-dot"></span></span>
            <strong class="cluster-name">{m.name}</strong>
            <span class="badge {m.id === refId ? 'badge-info' : m.attached ? 'badge-ok' : ''}">{role(m)}</span>
            {#if m.warnings}<span class="badge badge-warn" title="Warnings"><Icon name="alert" size={12} /> {m.warnings}</span>{/if}
          </span>
          <span class="cluster-card-sub muted">
            {m.host} · {stateLabels[m.state]}{#if m.compare === 'none' && m.state === 'connected'} · comparison not available{/if}
          </span>
          {#if m.error}<span class="cluster-card-error">{m.error}</span>{/if}
          <pre class="cluster-preview">{(previews[m.id] ?? []).join('\n') || ' '}</pre>
        </button>
        <div class="cluster-card-actions">
          {#if m.id !== refId}
            <button class="btn btn-sm" type="button" onclick={() => setAttached(m.id, !m.attached)}>{m.attached ? 'Detach' : 'Attach'}</button>
            <button class="btn btn-sm" type="button" onclick={() => makeReference(m.id)}>Make reference</button>
            <button class="btn btn-sm" type="button" onclick={() => openViewer(m.id)}><Icon name="eye" size={14} /> View</button>
          {/if}
          {#if m.state === 'closed' || m.state === 'error'}
            <button class="btn btn-sm" type="button" onclick={() => sock?.send({ type: 'reconnect', id: m.id })}><Icon name="refresh" size={14} /> Reconnect</button>
          {/if}
          <button class="btn btn-sm btn-danger-ghost" type="button" onclick={() => askRemove(m.id)}><Icon name="trash" size={14} /> Remove</button>
        </div>
      </div>
    {/each}
  </aside>
</div>

<section class="card cluster-warnings" aria-label="Differences">
  <div class="cluster-warnings-head">
    <h2 class="card-title">Differences <span class="muted">({visibleWarnings.length})</span></h2>
    <span class="spacer"></span>
    <label class="checkbox"><input type="checkbox" checked={showOutputDiffs} onchange={toggleOutputDiffs} /> Show output differences</label>
    <button class="btn btn-sm" type="button" onclick={() => sock?.send({ type: 'clear_warnings' })} disabled={!warnings.length}>Clear</button>
  </div>
  {#if !visibleWarnings.length}
    <p class="muted">
      No differences{hiddenCount ? ` (${hiddenCount} output ${hiddenCount === 1 ? 'difference' : 'differences'} hidden)` : ''}.
      Commands typed into the reference are compared with the same command on each attached terminal: exit code first, then output.
      Warnings never stop anything.
    </p>
  {:else}
    <ul class="cluster-warning-list">
      {#each [...visibleWarnings].reverse() as w (w.id)}
        <li class="cluster-warning">
          <div class="cluster-warning-row">
            <span class="badge badge-{kindBadges[w.kind]}">{kindLabels[w.kind]}</span>
            <button class="link-btn" type="button" onclick={() => openViewer(w.server_id)}>{w.name}</button>
            <span>{w.message}</span>
            {#if w.command}<code class="cluster-cmd">{w.command}</code>{/if}
            <span class="spacer"></span>
            <span class="muted">{timeFmt.format(new Date(w.time))}</span>
          </div>
          {#if w.output || w.ref_output}
            <details>
              <summary>Show outputs</summary>
              <div class="cluster-diff">
                <div>
                  <span class="small-title">Reference{w.ref_name ? ` (${w.ref_name})` : ''}, exit {w.ref_exit}</span>
                  <pre>{w.ref_output || '(no output)'}</pre>
                </div>
                <div>
                  <span class="small-title">{w.name}, exit {w.exit}</span>
                  <pre>{w.output || '(no output)'}</pre>
                </div>
              </div>
            </details>
          {/if}
        </li>
      {/each}
    </ul>
  {/if}
</section>

<Modal open={viewerId !== 0} title={viewer ? `${viewer.name} (${viewer.host})` : 'Terminal'} size="lg" onclose={closeViewer}>
  {#if viewer}
    <p class="cluster-viewer-state">
      <span class="badge {viewer.attached ? 'badge-ok' : ''}">{role(viewer)}</span>
      <span class="muted">{stateLabels[viewer.state]}{viewer.error ? `: ${viewer.error}` : ''}</span>
      {#if viewerSolo}<span class="badge badge-warn">Typing only into {viewer.name}</span>{:else}<span class="muted">Read-only</span>{/if}
    </p>
  {/if}
  <div class="cluster-viewer" class:solo={viewerSolo}>
    <div bind:this={viewerEl}></div>
  </div>
  {#snippet footer()}
    {#if viewer}
      <button class="btn" type="button" onclick={() => setAttached(viewer.id, !viewer.attached)}>{viewer.attached ? 'Detach' : 'Attach'}</button>
      <button class="btn" type="button" onclick={toggleSolo} aria-pressed={viewerSolo}>{viewerSolo ? 'Stop typing here' : 'Type only here'}</button>
      <button class="btn btn-primary" type="button" onclick={() => makeReference(viewer.id)}>Make reference</button>
    {/if}
  {/snippet}
</Modal>

<Modal bind:open={addOpen} title="Add servers" size="lg">
  <TargetPicker {groups} {servers} exclude={members.map((m) => m.id)} bind:selected={addSelected} />
  <p class="field-hint">{members.length} of {maxServers} servers in use.</p>
  {#snippet footer()}
    <button class="btn" type="button" onclick={() => (addOpen = false)}>Cancel</button>
    <button class="btn btn-primary" type="button" onclick={addServers} disabled={!addSelected.length}>Add {addSelected.length || ''}</button>
  {/snippet}
</Modal>

<ConfirmDialog bind:open={closeOpen} title="Close all terminals" confirmLabel="Close all" danger onconfirm={closeAll}>
  <p>Close the SSH sessions to all {members.length} servers and end this Cluster Terminal?</p>
</ConfirmDialog>

<ConfirmDialog bind:open={removeOpen} title="Remove terminal" confirmLabel="Remove" danger onconfirm={remove}>
  <p>
    Close the SSH session to <strong>{byId(removeId)?.name}</strong> and remove it from this Cluster Terminal? The server stays in your inventory.
  </p>
</ConfirmDialog>
