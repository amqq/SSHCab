<script lang="ts">
  import { countryCode, countryName, flagUrl } from '../lib/countries';

  // Flag image for a country code. Renders nothing for unknown values.
  let { country, size = 16 }: { country: string | null | undefined; size?: number } = $props();

  let code = $derived(countryCode(country));
  let url = $state<string | null>(null);

  $effect(() => {
    const c = code;
    url = null;
    if (c) flagUrl(c).then((u) => {
      if (c === code) url = u;
    });
  });
</script>

{#if code}
  <span class="flag" style:width="{Math.round(size * 1.333)}px" style:height="{size}px" title={countryName(code)}>
    {#if url}<img src={url} alt="" width={Math.round(size * 1.333)} height={size} />{/if}
  </span>
{/if}
