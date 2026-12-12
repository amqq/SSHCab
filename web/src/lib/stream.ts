// Live process events over WebSocket, with automatic reconnects until the
// server says the process has ended.

import { session } from './session.svelte';

export interface ProcessView {
  id: number;
  name: string;
  type: 'command' | 'script' | 'template' | 'upload';
  status: 'running' | 'succeeded' | 'failed' | 'cancelled';
  has_errors: boolean;
  concurrency: number;
  on_error: 'continue' | 'stop';
  target_label: string;
  targets?: { groups: { id: number; name: string }[] | null; servers: { id: number; name: string }[] | null };
  config?: any;
  total: number;
  done: number;
  failed: number;
  succeeded: number;
  running: number;
  skipped: number;
  percent: number;
  error: string;
  started_at: string;
  ended_at: string | null;
}

export interface TargetView {
  id: number;
  process_id: number;
  server_id: number;
  server_name: string;
  host: string;
  status: 'pending' | 'running' | 'succeeded' | 'failed' | 'skipped';
  exit_code: number | null;
  error: string;
  combined: boolean;
  truncated: boolean;
  last_line?: string;
  bytes_done: number;
  bytes_total: number;
  steps?: { id: string; name: string; type: string; status: string; exit_code: number | null; error?: string; branch?: string }[];
  started_at: string | null;
  ended_at: string | null;
  stdout?: string;
  stderr?: string;
}

export interface StreamEvent {
  type: 'snapshot' | 'process' | 'target' | 'output' | 'end' | 'error';
  process?: ProcessView;
  targets?: TargetView[];
  target?: TargetView;
  target_id?: number;
  stream?: 'stdout' | 'stderr';
  data?: string;
  error?: string;
}

export interface StreamHandle {
  close(): void;
}

/**
 * Opens the live stream of a process. With targetId, output of that server
 * is included. onEvent receives a fresh "snapshot" after every reconnect,
 * so callers can simply replace their state.
 */
export function openProcessStream(
  processId: number,
  targetId: number | null,
  onEvent: (ev: StreamEvent) => void,
): StreamHandle {
  let ws: WebSocket | null = null;
  let closed = false;
  let ended = false;
  let retry = 0;
  let timer: ReturnType<typeof setTimeout> | undefined;

  const connect = () => {
    const proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
    const q = targetId ? `?target=${targetId}` : '';
    ws = new WebSocket(`${proto}//${location.host}/api/processes/${processId}/stream${q}`);
    ws.onopen = () => {
      retry = 0;
    };
    ws.onmessage = (m) => {
      let ev: StreamEvent;
      try {
        ev = JSON.parse(m.data);
      } catch {
        return;
      }
      if ((ev.type as string) === 'lagged') return; // the server drops us; we reconnect for a fresh snapshot
      if (ev.type === 'end' || ev.type === 'error') ended = true;
      onEvent(ev);
    };
    ws.onclose = () => {
      if (closed || ended) return;
      // Reconnect with backoff; the server sends a full snapshot again.
      // A refused upgrade may mean the login expired: stop retrying then.
      retry = Math.min(retry + 1, 6);
      timer = setTimeout(async () => {
        if (closed) return;
        if (retry >= 3 && !(await session.check())) return;
        connect();
      }, 500 * 2 ** retry);
    };
  };
  connect();

  return {
    close() {
      closed = true;
      clearTimeout(timer);
      ws?.close();
    },
  };
}

/** Display name of a process: its name, or "Process #<id>" when unnamed. */
export function processName(p: { id: number; name: string } | { process_id: number; process_name: string }): string {
  if ('process_id' in p) return p.process_name?.trim() || `Process #${p.process_id}`;
  return p.name?.trim() || `Process #${p.id}`;
}
