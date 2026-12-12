interface MeResponse {
  authenticated: boolean;
  username?: string;
  version: string;
}

class Session {
  checked = $state(false);
  authenticated = $state(false);
  username = $state('');
  version = $state('');
  expired = $state(false);

  apply(me: MeResponse) {
    this.authenticated = me.authenticated;
    this.username = me.username ?? '';
    this.version = me.version;
    this.checked = true;
    if (me.authenticated) this.expired = false;
  }

  /** Called when the API answers 401: show the login page again. */
  expire() {
    if (this.authenticated) this.expired = true;
    this.authenticated = false;
  }

  /**
   * Returns false (and shows the login page) when the login has expired.
   * Network errors count as still logged in, so callers keep retrying.
   */
  async check(): Promise<boolean> {
    try {
      const res = await fetch('/api/auth/me', { credentials: 'same-origin' });
      const me: MeResponse = await res.json();
      if (!me.authenticated) {
        this.expire();
        return false;
      }
    } catch {
      /* offline: try again later */
    }
    return true;
  }

  async load() {
    try {
      const res = await fetch('/api/auth/me', { credentials: 'same-origin' });
      this.apply(await res.json());
    } catch {
      this.checked = true;
    }
  }
}

export const session = new Session();
