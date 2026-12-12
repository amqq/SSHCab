<script lang="ts">
  let { status }: { status: string } = $props();

  const labels: Record<string, string> = {
    running: 'Running',
    succeeded: 'Successful',
    failed: 'Failed',
    cancelled: 'Cancelled',
    pending: 'Pending',
    skipped: 'Skipped',
    clean: 'Clean',
    errors: 'Has errors',
  };
  const kinds: Record<string, string> = {
    running: 'info',
    succeeded: 'ok',
    clean: 'ok',
    failed: 'bad',
    errors: 'bad',
    cancelled: 'warn',
    pending: 'muted',
    skipped: 'muted',
  };
</script>

<span class="badge badge-{kinds[status] ?? 'muted'}">
  {#if status === 'running'}<span class="pulse" aria-hidden="true"></span>{/if}
  {labels[status] ?? status}
</span>
