<script lang="ts">
  import { router, link, match } from '../lib/router.svelte';
  import Icon from '../components/Icon.svelte';
  import ProcessList from './processes/ProcessList.svelte';
  import NewProcess from './processes/NewProcess.svelte';
  import ProcessDetail from './processes/ProcessDetail.svelte';
  import ProcessShell from './processes/ProcessShell.svelte';

  // Each list page has its own entry in the navigator; there are no tabs.
  const pages: Record<string, { title: string; description: string }> = {
    '/processes/new': { title: 'New process', description: 'Run commands, a script, a template or a file upload on your servers.' },
    '/processes': { title: 'Active processes', description: 'Processes that are running now.' },
    '/processes/history': { title: 'Process history', description: 'Finished and cancelled processes. Clone one to run it again.' },
  };

  let shell = $derived(match('/processes/:id/servers/:tid', router.path));
  let detail = $derived(match('/processes/:id', router.path));
  let page = $derived(pages[router.path]);
</script>

{#if page}
  <div class="page-header">
    <div>
      <h1>{page.title}</h1>
      <p class="muted">{page.description}</p>
    </div>
    {#if router.path !== '/processes/new'}
      <div class="actions">
        <a class="btn btn-primary" href="/processes/new" use:link><Icon name="plus" /> New process</a>
      </div>
    {/if}
  </div>
  {#if router.path === '/processes/new'}
    {#key router.search}<NewProcess />{/key}
  {:else if router.path === '/processes/history'}
    {#key 'history'}<ProcessList mode="history" />{/key}
  {:else}
    {#key 'active'}<ProcessList mode="active" />{/key}
  {/if}
{:else if shell}
  {#key router.path}<ProcessShell processId={Number(shell.id)} targetId={Number(shell.tid)} />{/key}
{:else if detail}
  {#key detail.id}<ProcessDetail id={Number(detail.id)} />{/key}
{/if}
