// Minimal history-API router. The backend serves index.html for unknown
// paths, so deep links and reloads work.

class Router {
  path = $state(window.location.pathname);
  search = $state(window.location.search);

  /** When set and it returns false, navigation away from the page is cancelled. */
  guard: (() => boolean) | null = null;

  constructor() {
    window.addEventListener('popstate', () => {
      if (this.guard && window.location.pathname !== this.path && !this.guard()) {
        history.pushState({}, '', this.path + this.search); // stay on the page
        return;
      }
      this.path = window.location.pathname;
      this.search = window.location.search;
    });
  }

  navigate(to: string, replace = false) {
    const url = new URL(to, window.location.origin);
    if (url.pathname === this.path && url.search === this.search) return;
    if (this.guard && url.pathname !== this.path && !this.guard()) return;
    if (replace) history.replaceState({}, '', url);
    else history.pushState({}, '', url);
    this.path = url.pathname;
    this.search = url.search;
    window.scrollTo(0, 0);
  }

  query(name: string): string | null {
    return new URLSearchParams(this.search).get(name);
  }
}

export const router = new Router();

/** Matches "/servers/:id" against a path and returns the params, or null. */
export function match(pattern: string, path: string): Record<string, string> | null {
  const p = pattern.split('/').filter(Boolean);
  const s = path.split('/').filter(Boolean);
  if (p.length !== s.length) return null;
  const params: Record<string, string> = {};
  for (let i = 0; i < p.length; i++) {
    if (p[i].startsWith(':')) params[p[i].slice(1)] = decodeURIComponent(s[i]);
    else if (p[i] !== s[i]) return null;
  }
  return params;
}

/** Svelte action: turn <a href="/x"> into client-side navigation. */
export function link(node: HTMLAnchorElement) {
  const onClick = (e: MouseEvent) => {
    if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    const href = node.getAttribute('href');
    if (!href || !href.startsWith('/')) return;
    e.preventDefault();
    router.navigate(href);
  };
  node.addEventListener('click', onClick);
  return { destroy: () => node.removeEventListener('click', onClick) };
}
