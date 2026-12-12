<script lang="ts">
  import { copyText } from '../lib/format';
  import { toasts } from '../lib/toast.svelte';
  import Icon from './Icon.svelte';

  let { value, label = 'Copy' }: { value: string; label?: string } = $props();
  let copied = $state(false);

  async function copy(e: MouseEvent) {
    e.stopPropagation();
    if (await copyText(value)) {
      copied = true;
      setTimeout(() => (copied = false), 1500);
    } else {
      toasts.error('Could not copy to the clipboard');
    }
  }
</script>

<button class="icon-btn" type="button" onclick={copy} aria-label={label} title={label}>
  <Icon name={copied ? 'check' : 'copy'} size={16} />
</button>
