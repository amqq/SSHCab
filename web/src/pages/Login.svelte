<script lang="ts">
  import { api, ApiError } from '../lib/api';
  import { session } from '../lib/session.svelte';
  import { theme } from '../lib/theme.svelte';
  import Icon from '../components/Icon.svelte';

  let username = $state('');
  let password = $state('');
  let busy = $state(false);
  let error = $state('');

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    if (!username || !password) {
      error = 'Enter your username and password.';
      return;
    }
    busy = true;
    error = '';
    try {
      const me = await api.post<{ authenticated: boolean; username: string; version: string }>('/auth/login', {
        username,
        password,
      });
      password = '';
      session.apply(me);
    } catch (err) {
      error = err instanceof ApiError ? err.message : 'Login failed.';
    } finally {
      busy = false;
    }
  }
</script>

<div class="login-page">
  <button class="icon-btn login-theme" type="button" onclick={() => theme.toggle()} aria-label="Toggle theme">
    <Icon name={theme.current === 'dark' ? 'sun' : 'moon'} />
  </button>
  <form class="login-card" onsubmit={submit} novalidate>
    <div class="brand brand-lg">
      <span class="brand-mark" aria-hidden="true"><Icon name="terminal" size={22} /></span>
      <span class="brand-name">SSHCab</span>
    </div>
    <p class="muted">Sign in to manage your servers.</p>

    {#if session.expired}
      <p class="notice">Your session has expired. Please sign in again.</p>
    {/if}

    <div class="field">
      <label for="login-user">Username</label>
      <!-- svelte-ignore a11y_autofocus -->
      <input id="login-user" bind:value={username} autocomplete="username" autofocus spellcheck="false" />
    </div>
    <div class="field">
      <label for="login-pass">Password</label>
      <input id="login-pass" type="password" bind:value={password} autocomplete="current-password" />
    </div>
    {#if error}<p class="form-error" role="alert">{error}</p>{/if}
    <button class="btn btn-primary btn-block" type="submit" disabled={busy}>
      {busy ? 'Signing in…' : 'Sign in'}
    </button>
    {#if session.version}<p class="login-version muted">Version {session.version}</p>{/if}
  </form>
</div>
