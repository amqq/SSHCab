// Shared xterm.js setup. The library is loaded on demand so it is not part
// of the main bundle.

import type { Terminal } from '@xterm/xterm';

export const termFont = 'ui-monospace, SFMono-Regular, Menlo, Consolas, "DejaVu Sans Mono", "Liberation Mono", monospace';

export const termTheme = { background: '#0b0e13', foreground: '#d6dbe3', cursor: '#7dd3fc', selectionBackground: '#33415599' };

export async function loadXterm() {
  const [{ Terminal }, { FitAddon }] = await Promise.all([
    import('@xterm/xterm'),
    import('@xterm/addon-fit'),
    import('@xterm/xterm/css/xterm.css'),
  ]);
  return { Terminal, FitAddon };
}

const isMac = /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent);

/**
 * Clipboard shortcuts as in desktop terminals:
 * paste with Ctrl+V, Ctrl+Shift+V or Shift+Insert (Cmd+V on macOS), and
 * copy the selection with Ctrl+Shift+C (Cmd+C on macOS).
 *
 * xterm.js turns Ctrl+V into the ^V control character and cancels the key
 * event, so the browser never pastes. Returning false here leaves the key
 * to the browser, which fires a paste event that xterm.js sends to the
 * shell (with bracketed paste when the shell asks for it).
 */
export function enableClipboard(term: Terminal) {
  term.attachCustomKeyEventHandler((e) => {
    if (e.type !== 'keydown') return true;
    const key = e.key.toLowerCase();
    const mod = isMac ? e.metaKey : e.ctrlKey;
    if ((mod && !e.altKey && key === 'v') || (e.shiftKey && e.key === 'Insert')) return false;
    if (mod && key === 'c' && (isMac || e.shiftKey) && term.hasSelection()) {
      e.preventDefault();
      copyText(term.getSelection());
      term.focus();
      return false;
    }
    return true;
  });
}

// The async Clipboard API needs HTTPS; plain HTTP falls back to execCommand.
function copyText(text: string) {
  if (window.isSecureContext && navigator.clipboard) {
    navigator.clipboard.writeText(text).catch(() => legacyCopy(text));
    return;
  }
  legacyCopy(text);
}

function legacyCopy(text: string) {
  const ta = document.createElement('textarea');
  ta.value = text;
  ta.setAttribute('readonly', '');
  ta.style.position = 'fixed';
  ta.style.opacity = '0';
  document.body.appendChild(ta);
  ta.select();
  try {
    document.execCommand('copy');
  } catch {
    /* nothing else to try */
  }
  ta.remove();
}
