import { session } from './session.svelte';

export class ApiError extends Error {
  status: number;
  fields: Record<string, string>;
  constructor(status: number, message: string, fields: Record<string, string> = {}) {
    super(message);
    this.status = status;
    this.fields = fields;
  }
}

type Method = 'GET' | 'POST' | 'PUT' | 'DELETE';

async function request<T>(method: Method, path: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = { Accept: 'application/json' };
  if (method !== 'GET') headers['X-Requested-With'] = 'SSHCab';
  if (body !== undefined) headers['Content-Type'] = 'application/json';

  let res: Response;
  try {
    res = await fetch('/api' + path, {
      method,
      headers,
      body: body === undefined ? undefined : JSON.stringify(body),
      credentials: 'same-origin',
    });
  } catch {
    throw new ApiError(0, 'Cannot reach SSHCab. Check your connection.');
  }

  let data: any = null;
  const text = await res.text();
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = null;
    }
  }
  if (!res.ok) {
    if (res.status === 401 && !path.startsWith('/auth/login')) {
      session.expire();
    }
    const msg = data?.error ?? `Request failed (${res.status})`;
    throw new ApiError(res.status, msg, data?.fields ?? {});
  }
  return data as T;
}

export const api = {
  get: <T>(path: string) => request<T>('GET', path),
  post: <T>(path: string, body?: unknown) => request<T>('POST', path, body ?? {}),
  put: <T>(path: string, body: unknown) => request<T>('PUT', path, body),
  del: <T>(path: string) => request<T>('DELETE', path),
};

// ---- types shared by pages -------------------------------------------------

export interface LibraryFile {
  id: number;
  name: string;
  size: number;
  sha256: string;
  created_at: string;
  last_used_at: string | null;
  missing: boolean; // contents not on disk (restored from a backup without files)
}

export interface Backup {
  name: string;
  size: number;
  created_at: string;
  includes_files: boolean;
  files: number;
  app_version: string;
}

export interface BackupJob {
  id: string;
  state: 'running' | 'done' | 'failed';
  stage: string;
  percent: number;
  error?: string;
  backup?: Backup;
  started_at: string;
}

export interface BackupEstimate {
  database: number;
  files: number;
  file_count: number;
}

export interface ScriptInput {
  type: 'sequential' | 'match';
  pattern?: string;
  regex?: boolean;
  value: string;
  timeout?: string;
  repeat?: boolean;
}

export interface Script {
  id: number;
  name: string;
  pre_install: string[];
  source_type: 'body' | 'command';
  body: string;
  install_command: string;
  post_install: string[];
  inputs: ScriptInput[];
  created_at: string;
  updated_at: string;
  last_used_at: string | null;
}

export interface ScriptListItem {
  id: number;
  name: string;
  source_type: 'body' | 'command';
  inputs: number;
  created_at: string;
  updated_at: string;
  last_used_at: string | null;
}

export interface Group {
  id: number;
  name: string;
  description: string;
  is_default: boolean;
  server_count: number;
}

export interface Server {
  id: number;
  name: string;
  group_id: number;
  group_name: string;
  host: string;
  port: number;
  username: string;
  has_password: boolean;
  has_private_key: boolean;
  key_fingerprint?: string;
  hostname: string;
  datacenter: string;
  country: string;
  city: string;
  location: string;
  host_key_fingerprint: string;
  last_connected_at: string | null;
  created_at: string;
  updated_at: string;
  system_info?: SystemInfo;
  system_info_at?: string | null;
}

export interface SystemInfo {
  os: string;
  os_id: string;
  os_version: string;
  kernel: string;
  kernel_name: string;
  arch: string;
  hostname: string;
  fqdn: string;
  virtualization: string;
  cpu_model: string;
  cpu_cores: number;
  cpu_sockets: number;
  memory_total: number;
  swap_total: number;
  disk_total: number;
  disk_used: number;
  disks: { mount: string; device: string; total: number; used: number }[];
  addresses: { interface: string; family: string; address: string; prefix?: number; scope?: string }[];
  timezone: string;
  uptime_seconds: number;
  booted_at: string;
  ssh_server: string;
  collected_at: string;
}

export interface Settings {
  default_group_name: string;
  default_ssh_port: number;
  default_ssh_username: string;
  default_ssh_password: string;
  default_private_key_set: boolean;
  default_private_key_fingerprint: string;
  connect_timeout: string;
  keepalive_interval: string;
  host_key_checking: string;
  ip_info_command: string;
  default_concurrency: number;
  max_concurrency: number;
  default_on_error: string;
  step_timeout: string;
  script_inactivity_timeout: string;
  output_limit: string;
  http_download_timeout: string;
  http_download_max_size: string;
  monitoring_interval: string;
  dashboard_interval: string;
  terminal_idle_timeout: string;
  terminal_scrollback: number;
  cluster_max_servers: number;
  telegram_bot_token_set: boolean;
  telegram_allowed_users: string;
  telegram_notify: 'all' | 'failed' | 'off';
  telegram_notify_security: boolean;
  telegram_panel_url: string;
  session_lifetime: string;
  failed_requests_limit: number;
  failed_requests_window: string;
  block_duration: string;
  history_retention_days: number;
  ssh_max_connections: number;
  [key: string]: unknown;
}
