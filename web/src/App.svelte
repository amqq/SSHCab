<script lang="ts">
  import { session } from './lib/session.svelte';
  import { router, match } from './lib/router.svelte';
  import Layout from './components/Layout.svelte';
  import Toasts from './components/Toasts.svelte';
  import Login from './pages/Login.svelte';
  import Dashboard from './pages/Dashboard.svelte';
  import Servers from './pages/Servers.svelte';
  import ServerDetail from './pages/ServerDetail.svelte';
  import Settings from './pages/Settings.svelte';
  import Processes from './pages/Processes.svelte';
  import Scripts from './pages/Scripts.svelte';
  import Templates from './pages/Templates.svelte';
  import Library from './pages/Library.svelte';
  import Logs from './pages/Logs.svelte';
  import ClusterTerminal from './pages/ClusterTerminal.svelte';
  import NotFound from './pages/NotFound.svelte';

  session.load();

  const titles: Record<string, string> = {
    '/': 'Dashboard',
    '/servers': 'Servers',
    '/processes': 'Processes',
    '/cluster': 'Cluster terminal',
    '/scripts': 'Scripts',
    '/templates': 'Templates',
    '/library': 'Library',
    '/logs': 'Logs',
    '/settings': 'Settings',
  };

  let serverParams = $derived(match('/servers/:id', router.path));

  $effect(() => {
    const base = '/' + (router.path.split('/')[1] ?? '');
    const t = titles[base] ?? (base === '/' ? 'Dashboard' : '');
    document.title = t ? `${t} · SSHCab` : 'SSHCab';
  });
</script>

{#if !session.checked}
  <div class="boot" aria-busy="true"></div>
{:else if !session.authenticated}
  <Login />
{:else}
  <Layout>
    {#if router.path === '/'}
      <Dashboard />
    {:else if router.path === '/servers'}
      <Servers />
    {:else if serverParams}
      {#key serverParams.id}
        <ServerDetail id={Number(serverParams.id)} />
      {/key}
    {:else if router.path === '/processes' || router.path.startsWith('/processes/')}
      <Processes />
    {:else if router.path === '/cluster'}
      <ClusterTerminal />
    {:else if router.path === '/scripts'}
      <Scripts />
    {:else if router.path === '/templates' || router.path.startsWith('/templates/')}
      <Templates />
    {:else if router.path === '/library'}
      <Library />
    {:else if router.path === '/logs'}
      <Logs />
    {:else if router.path === '/settings'}
      <Settings />
    {:else}
      <NotFound />
    {/if}
  </Layout>
{/if}

<Toasts />
