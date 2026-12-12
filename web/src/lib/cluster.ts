// Cluster Terminal WebSocket client. See internal/api/cluster.go for the
// protocol: binary frames carry a 4-byte big-endian server id followed by
// keystrokes (browser -> SSHCab, id 0 = reference and attached terminals)
// or terminal output (SSHCab -> browser).

export type MemberStatus = 'connecting' | 'connected' | 'closed' | 'error';

export interface ClusterMember {
  id: number;
  name: string;
  host: string;
  state: MemberStatus;
  error?: string;
  attached: boolean;
  compare: 'pending' | 'ready' | 'none';
  warnings: number;
}

export interface ClusterWarning {
  id: number;
  server_id: number;
  name: string;
  kind: 'error' | 'exit' | 'output';
  message: string;
  command?: string;
  exit: number;
  ref_exit: number;
  ref_name?: string;
  output?: string;
  ref_output?: string;
  time: string;
}

export interface ClusterState {
  ref: number;
  cols: number;
  rows: number;
  members: ClusterMember[];
}

export interface ClusterHandlers {
  session(id: string): void;
  state(s: ClusterState): void;
  size(cols: number, rows: number): void;
  /** Output of id follows from the start, for the reference terminal or the viewer. */
  reset(id: number, role: 'ref' | 'view'): void;
  output(id: number, data: Uint8Array): void;
  previews(items: { id: number; lines: string[] }[]): void;
  warnings(items: ClusterWarning[]): void;
  warning(item: ClusterWarning): void;
  error(message: string): void;
  /** The session ended on the server. */
  closed(reason: string): void;
  /** The connection dropped without the session ending. */
  dropped(): void;
}

export class ClusterSocket {
  private ws: WebSocket;
  private ended = false;
  private encoder = new TextEncoder();

  /** Opens a new session (start) or reattaches to one (resume id). */
  constructor(
    private h: ClusterHandlers,
    opts: { resume: string } | { start: { server_ids: number[]; reference_id: number; cols: number; rows: number } },
  ) {
    const proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
    const q = 'resume' in opts ? `?resume=${encodeURIComponent(opts.resume)}` : '';
    this.ws = new WebSocket(`${proto}//${location.host}/api/cluster/ws${q}`);
    this.ws.binaryType = 'arraybuffer';
    this.ws.onopen = () => {
      if ('start' in opts) this.send({ type: 'start', ...opts.start });
    };
    this.ws.onmessage = (m) => this.message(m);
    this.ws.onclose = () => {
      if (!this.ended) this.h.dropped();
      this.ended = true;
    };
  }

  private message(m: MessageEvent) {
    if (m.data instanceof ArrayBuffer) {
      if (m.data.byteLength < 4) return;
      const id = new DataView(m.data).getUint32(0);
      this.h.output(id, new Uint8Array(m.data, 4));
      return;
    }
    let ev: any;
    try {
      ev = JSON.parse(m.data);
    } catch {
      return;
    }
    switch (ev?.type) {
      case 'session':
        this.h.session(String(ev.id));
        break;
      case 'state':
        this.h.state({ ref: ev.ref, cols: ev.cols, rows: ev.rows, members: ev.members ?? [] });
        break;
      case 'size':
        this.h.size(ev.cols, ev.rows);
        break;
      case 'reset':
        this.h.reset(ev.id, ev.role === 'view' ? 'view' : 'ref');
        break;
      case 'previews':
        this.h.previews(ev.items ?? []);
        break;
      case 'warnings':
        this.h.warnings(ev.items ?? []);
        break;
      case 'warning':
        this.h.warning(ev.item);
        break;
      case 'error':
        this.h.error(String(ev.message));
        break;
      case 'closed':
        this.ended = true;
        this.h.closed(String(ev.reason ?? ''));
        break;
    }
  }

  get open() {
    return this.ws.readyState === WebSocket.OPEN;
  }

  send(v: object) {
    if (this.ws.readyState === WebSocket.OPEN) this.ws.send(JSON.stringify(v));
  }

  /** Sends keystrokes; target 0 = reference and attached terminals. */
  input(target: number, data: string) {
    if (this.ws.readyState !== WebSocket.OPEN) return;
    const bytes = this.encoder.encode(data);
    const frame = new Uint8Array(4 + bytes.length);
    new DataView(frame.buffer).setUint32(0, target);
    frame.set(bytes, 4);
    this.ws.send(frame);
  }

  /** Closes the connection without reporting a drop. */
  close() {
    this.ended = true;
    this.ws.close();
  }
}
