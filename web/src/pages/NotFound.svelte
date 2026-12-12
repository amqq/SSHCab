<script lang="ts">
  import { link } from '../lib/router.svelte';
  import EmptyState from '../components/EmptyState.svelte';
</script>

<EmptyState icon="alert" title="Page not found">
  <p>The page you are looking for does not exist.</p>
  <a class="btn" href="/" use:link>Go to the dashboard</a>
</EmptyState>
