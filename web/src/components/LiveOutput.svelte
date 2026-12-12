<script lang="ts">
  import { onMount } from 'svelte';
  import { openProcessStream, type TargetView, type ProcessView, type StreamHandle } from '../lib/stream';
  import { theme } from '../lib/theme.svelte';
  import { enableClipboard, loadXterm, termFont } from '../lib/xterm';

  // Read-only terminal view of one server's output in a process. Works for
  // running processes (live) and finished ones (the stream sends the saved
  // output, then ends).
  let {
    processId,
    targetId,
    height = '420px',
    ontarget,
    onprocess,
  }: {
    processId: number;
    targetId: number;
    height?: string;
    ontarget?: (t: TargetView) => void;
    onprocess?: (p: ProcessView) => void;
  } = $props();

  let el: HTMLDivElement | undefined = $state();
  let live = $state(true);
  let combined = $state(false);

  const themes = {
    dark: { background: '#0b0e13', foreground: '#d6dbe3', cursor: '#0b0e13', selectionBackground: '#33415588' },
    light: { background: '#0f1720', foreground: '#dfe5ec', cursor: '#0f1720', selectionBackground: '#33415588' },
  };

  let xterm: import('@xterm/xterm').Terminal | null = null;

  // Follow the panel's theme switch.
  $effect(() => {
    const t = themes[theme.current];
    if (xterm) xterm.options.theme = t;
  });

  onMount(() => {
    let disposed = false;
    let cleanup = () => {};
    // xterm.js is loaded on demand so it is not part of the main bundle.
    loadXterm().then(
      ({ Terminal, FitAddon }) => {
        if (disposed) return;
        cleanup = start(Terminal, FitAddon);
      },
      () => {
        if (!disposed) live = false;
      },
    );
    return () => {
      disposed = true;
      cleanup();
    };
  });

  function start(Terminal: typeof import('@xterm/xterm').Terminal, FitAddon: typeof import('@xterm/addon-fit').FitAddon) {
    const term = new Terminal({
      convertEol: true,
      disableStdin: true,
      cursorBlink: false,
      scrollback: 20000,
      fontFamily: termFont,
      fontSize: 13,
      theme: themes[theme.current],
    });
    xterm = term;
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(el!);
    enableClipboard(term); // Ctrl+Shift+C copies the selection
    fit.fit();
    const ro = new ResizeObserver(() => fit.fit());
    ro.observe(el!);

    const stream: StreamHandle = openProcessStream(processId, targetId, (ev) => {
      switch (ev.type) {
        case 'snapshot': {
          term.reset();
          const t = ev.targets?.find((x) => x.id === targetId);
          if (t) {
            combined = t.combined;
            ontarget?.(t);
          }
          if (ev.process) onprocess?.(ev.process);
          break;
        }
        case 'output':
          if (ev.target_id !== targetId || !ev.data) break;
          // stderr in red when the streams are separate (no PTY).
          term.write(ev.stream === 'stderr' && !combined ? `\x1b[31m${ev.data}\x1b[0m` : ev.data);
          break;
        case 'target':
          if (ev.target && ev.target.id === targetId) {
            combined = ev.target.combined;
            ontarget?.(ev.target);
          }
          break;
        case 'process':
          if (ev.process) onprocess?.(ev.process);
          break;
        case 'end':
        case 'error':
          live = false;
          break;
      }
    });

    return () => {
      stream.close();
      ro.disconnect();
      xterm = null;
      term.dispose();
    };
  }
</script>

<div class="live-output" style:height>
  <div class="live-output-term" bind:this={el}></div>
  {#if live}<span class="live-dot" title="Live">LIVE</span>{/if}
</div>
