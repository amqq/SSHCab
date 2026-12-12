<script lang="ts">
  import { onMount } from 'svelte';
  import { api, type Settings } from '../../lib/api';
  import Icon from '../../components/Icon.svelte';
  import { enableClipboard, loadXterm, termFont, termTheme } from '../../lib/xterm';

  // Interactive SSH terminal. SSHCab opens the SSH session with the server's
  // stored credentials; the browser only exchanges keystrokes and output.
  let { serverId, serverName }: { serverId: number; serverName: string } = $props();

  type State = 'connecting' | 'connected' | 'closed' | 'error';
  let conn = $state<State>('connecting');
  let message = $state('Connecting…');
  let fullscreen = $state(false);
  let el: HTMLDivElement | undefined = $state();
  let wrap: HTMLDivElement | undefined = $state();

  let term: import('@xterm/xterm').Terminal | null = null;
  let fit: import('@xterm/addon-fit').FitAddon | null = null;
  let ws: WebSocket | null = null;
  const encoder = new TextEncoder();

  function sendResize() {
    if (ws?.readyState === WebSocket.OPEN && term) {
      ws.send(JSON.stringify({ type: 'resize', cols: term.cols, rows: term.rows }));
    }
  }

  function connect() {
    if (!term) return;
    ws?.close();
    conn = 'connecting';
    message = 'Connecting…';
    term.reset();
    const proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
    const sock = new WebSocket(`${proto}//${location.host}/api/servers/${serverId}/terminal?cols=${term.cols}&rows=${term.rows}`);
    sock.binaryType = 'arraybuffer';
    ws = sock;
    sock.onmessage = (m) => {
      if (m.data instanceof ArrayBuffer) {
        term?.write(new Uint8Array(m.data));
        return;
      }
      try {
        const ev = JSON.parse(m.data);
        if (ev.type === 'ready') {
          conn = 'connected';
          message = ev.message;
          term?.focus();
          sendResize();
        } else if (ev.type === 'error') {
          conn = 'error';
          message = ev.message;
          term?.write(`\r\n\x1b[31m${ev.message}\x1b[0m\r\n`);
        } else if (ev.type === 'closed') {
          conn = 'closed';
          message = ev.message;
          term?.write(`\r\n\x1b[33m${ev.message}\x1b[0m\r\n`);
        }
      } catch {
        /* ignore */
      }
    };
    sock.onclose = () => {
      if (ws !== sock) return;
      if (conn === 'connected' || conn === 'connecting') {
        conn = 'closed';
        message = 'Disconnected';
      }
    };
  }

  onMount(() => {
    let disposed = false;
    let cleanup = () => {};
    Promise.all([loadXterm(), api.get<Settings>('/settings').catch(() => null)])
      .then(([{ Terminal, FitAddon }, settings]) => {
      if (disposed || !el) return;
      term = new Terminal({
        cursorBlink: true,
        scrollback: settings?.terminal_scrollback ?? 5000,
        fontFamily: termFont,
        fontSize: 13.5,
        theme: termTheme,
      });
      fit = new FitAddon();
      term.loadAddon(fit);
      term.open(el);
      enableClipboard(term);
      fit.fit();
      term.onData((d) => {
        if (ws?.readyState === WebSocket.OPEN) ws.send(encoder.encode(d));
      });
      term.onResize(() => sendResize());
      const ro = new ResizeObserver(() => fit?.fit());
      ro.observe(el);
      connect();
      cleanup = () => {
        ro.disconnect();
        ws?.close();
        term?.dispose();
      };
      })
      .catch(() => {
        if (disposed) return;
        conn = 'error';
        message = 'Could not load the terminal. Reload the page.';
      });
    return () => {
      disposed = true;
      cleanup();
    };
  });

  $effect(() => {
    fullscreen;
    // Re-fit after the layout changes.
    requestAnimationFrame(() => fit?.fit());
  });

  function onKey(e: KeyboardEvent) {
    if (e.key === 'Escape' && fullscreen && e.shiftKey) fullscreen = false;
  }
</script>

<svelte:window onkeydown={onKey} />

<div class="terminal-wrap" class:fullscreen bind:this={wrap}>
  <div class="terminal-bar">
    <span class="term-state state-{conn}"><span class="term-dot"></span>{message}</span>
    <span class="spacer"></span>
    {#if conn === 'closed' || conn === 'error'}
      <button class="btn btn-sm" type="button" onclick={connect}><Icon name="refresh" size={14} /> Reconnect</button>
    {/if}
    <button class="btn btn-sm" type="button" onclick={() => (fullscreen = !fullscreen)} aria-pressed={fullscreen}>
      {fullscreen ? 'Exit full screen' : 'Full screen'}
    </button>
  </div>
  <!-- The padding lives on the outer box: the fit addon measures the inner
       element, and padding there would make it pick too many rows. -->
  <div class="terminal-body">
    <div class="terminal-screen" bind:this={el} aria-label="Terminal for {serverName}"></div>
  </div>
</div>
<p class="field-hint">
  Ctrl+C, Ctrl+D, Tab completion and full-screen programs (top, vim) work as in a local terminal. Select text and press Ctrl+Shift+C to copy; paste with Ctrl+V or Ctrl+Shift+V (Cmd on macOS).
  {#if fullscreen}Press Shift+Esc to leave full screen.{/if}
</p>
