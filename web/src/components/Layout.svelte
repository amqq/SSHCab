<script lang="ts">
  import type { Snippet } from 'svelte';
  import { api } from '../lib/api';
  import { session } from '../lib/session.svelte';
  import { router, link } from '../lib/router.svelte';
  import { theme } from '../lib/theme.svelte';
  import { toasts } from '../lib/toast.svelte';
  import Icon from './Icon.svelte';

  let { children }: { children: Snippet } = $props();

  interface Item {
    href: string;
    label: string;
    icon: string;
    children?: { href: string; label: string }[];
  }

  const nav: Item[] = [
    { href: '/', label: 'Dashboard', icon: 'dashboard' },
    {
      href: '/processes',
      label: 'Processes',
      icon: 'process',
      children: [
        { href: '/processes/new', label: 'New process' },
        { href: '/processes', label: 'Active processes' },
        { href: '/processes/history', label: 'Process history' },
      ],
    },
    { href: '/cluster', label: 'Cluster terminal', icon: 'terminal' },
    { href: '/servers', label: 'Servers', icon: 'server' },
    { href: '/scripts', label: 'Scripts', icon: 'script' },
    { href: '/templates', label: 'Templates', icon: 'template' },
    { href: '/library', label: 'Library', icon: 'file' },
    { href: '/logs', label: 'Logs', icon: 'logs' },
  ];

  let menuOpen = $state(false);

  // The Processes group opens on process pages and remembers being opened.
  let processesOpen = $state(storedOpen());
  function storedOpen() {
    try {
      return localStorage.getItem('sshcab-nav-processes') === '1';
    } catch {
      return false; // storage disabled
    }
  }
  $effect(() => {
    if (router.path.startsWith('/processes')) processesOpen = true;
  });
  function toggleProcesses() {
    processesOpen = !processesOpen;
    try {
      localStorage.setItem('sshcab-nav-processes', processesOpen ? '1' : '0');
    } catch {
      /* storage disabled */
    }
  }

  function active(href: string) {
    return href === '/' ? router.path === '/' : router.path === href || router.path.startsWith(href + '/');
  }

  // Close the mobile menu after navigating.
  $effect(() => {
    router.path;
    menuOpen = false;
  });

  async function logout() {
    try {
      await api.post('/auth/logout');
    } catch {
      /* the session is gone either way */
    }
    session.authenticated = false;
    session.expired = false;
    toasts.info('You have been logged out');
  }
</script>

<div class="shell" class:menu-open={menuOpen}>
  <aside class="sidebar">
    <div class="brand">
      <span class="brand-mark" aria-hidden="true"><Icon name="terminal" size={18} /></span>
      <span class="brand-name">SSHCab</span>
    </div>
    <nav aria-label="Main">
      <ul>
        {#each nav as item}
          <li>
            {#if item.children}
              <button
                type="button"
                class="nav-group"
                class:group-active={active(item.href)}
                aria-expanded={processesOpen}
                aria-controls="nav-sub-processes"
                onclick={toggleProcesses}
              >
                <Icon name={item.icon} />
                <span>{item.label}</span>
                <span class="nav-caret" class:open={processesOpen}><Icon name="chevron" size={15} /></span>
              </button>
              {#if processesOpen}
                <ul class="nav-sub" id="nav-sub-processes">
                  {#each item.children as sub}
                    <li>
                      <a href={sub.href} use:link class:active={router.path === sub.href} aria-current={router.path === sub.href ? 'page' : undefined}>
                        {sub.label}
                      </a>
                    </li>
                  {/each}
                </ul>
              {/if}
            {:else}
              <a href={item.href} use:link class:active={active(item.href)} aria-current={active(item.href) ? 'page' : undefined}>
                <Icon name={item.icon} />
                <span>{item.label}</span>
              </a>
            {/if}
          </li>
        {/each}
      </ul>
    </nav>
    <div class="sidebar-footer">
      <a href="/settings" use:link class="nav-btn" class:active={active('/settings')} aria-current={active('/settings') ? 'page' : undefined}>
        <Icon name="settings" />
        <span>Settings</span>
      </a>
      <button class="nav-btn" type="button" onclick={() => theme.toggle()}>
        <Icon name={theme.current === 'dark' ? 'sun' : 'moon'} />
        <span>{theme.current === 'dark' ? 'Light theme' : 'Dark theme'}</span>
      </button>
      <button class="nav-btn" type="button" onclick={logout}>
        <Icon name="logout" />
        <span>Logout</span>
      </button>
      <div class="version" title="SSHCab version">SSHCab {session.version}</div>
    </div>
  </aside>

  <div class="main">
    <header class="topbar">
      <button class="icon-btn" type="button" aria-label="Open menu" onclick={() => (menuOpen = !menuOpen)}>
        <Icon name="menu" />
      </button>
      <span class="brand-name">SSHCab</span>
    </header>
    <main class="content">
      {@render children()}
    </main>
  </div>
  <button class="scrim" type="button" aria-label="Close menu" tabindex="-1" onclick={() => (menuOpen = false)}></button>
</div>
