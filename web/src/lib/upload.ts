// File uploads with progress. fetch() cannot report upload progress, so
// this uses XMLHttpRequest; the body is the raw file.

import { session } from './session.svelte';

export interface UploadResult<T = unknown> {
  status: number; // 0 when the connection failed
  body: T | null;
  error?: string;
  fields?: Record<string, string>;
}

export function uploadFile<T = unknown>(
  url: string,
  file: File,
  onProgress?: (percent: number) => void,
  headers: Record<string, string> = {},
): Promise<UploadResult<T>> {
  return new Promise((resolve) => {
    const xhr = new XMLHttpRequest();
    xhr.open('POST', url);
    xhr.setRequestHeader('X-Requested-With', 'SSHCab');
    xhr.setRequestHeader('Content-Type', 'application/octet-stream');
    for (const [k, v] of Object.entries(headers)) xhr.setRequestHeader(k, v);
    xhr.upload.onprogress = (e) => {
      if (e.lengthComputable) onProgress?.(Math.round((e.loaded / e.total) * 100));
    };
    xhr.onload = () => {
      let body: (T & { error?: string }) | null = null;
      try {
        body = JSON.parse(xhr.responseText);
      } catch {
        /* not JSON */
      }
      if (xhr.status === 401) session.expire();
      const ok = xhr.status >= 200 && xhr.status < 300;
      resolve({
        status: xhr.status,
        body: ok ? body : null,
        error: ok ? undefined : (body?.error ?? `failed (${xhr.status})`),
        fields: ok ? undefined : ((body as { fields?: Record<string, string> } | null)?.fields ?? {}),
      });
    };
    xhr.onerror = () => resolve({ status: 0, body: null, error: 'connection lost' });
    xhr.send(file);
  });
}
