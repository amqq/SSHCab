export interface Toast {
  id: number;
  kind: 'success' | 'error' | 'info';
  message: string;
}

class Toasts {
  items = $state<Toast[]>([]);
  private next = 1;

  push(kind: Toast['kind'], message: string, ms = 4000) {
    const id = this.next++;
    this.items.push({ id, kind, message });
    setTimeout(() => this.dismiss(id), kind === 'error' ? Math.max(ms, 7000) : ms);
  }

  dismiss(id: number) {
    this.items = this.items.filter((t) => t.id !== id);
  }

  success(m: string) {
    this.push('success', m);
  }
  error(m: string) {
    this.push('error', m);
  }
  info(m: string) {
    this.push('info', m);
  }
}

export const toasts = new Toasts();
