<script lang="ts">
  import { allCountries, countryCode, countryName } from '../lib/countries';
  import CountryFlag from './CountryFlag.svelte';

  // Searchable country dropdown. The value is an ISO code, "NA" (unknown),
  // or an older free-text value, which is kept as an option.
  let { id, value = $bindable('NA') }: { id: string; value?: string } = $props();

  const countries = allCountries();
  let open = $state(false);
  let query = $state('');
  let active = $state(0);
  let root: HTMLDivElement | undefined = $state();
  let input: HTMLInputElement | undefined = $state();

  let options = $derived.by(() => {
    const q = query.trim().toLowerCase();
    const list = [{ code: 'NA', name: 'Unknown (NA)' }, ...countries];
    const cur = value && value !== 'NA' && !countryCode(value) ? [{ code: value, name: value }] : [];
    const all = [...cur, ...list];
    if (!q) return all;
    return all.filter((c) => c.name.toLowerCase().includes(q) || c.code.toLowerCase() === q);
  });

  let label = $derived(!value || value === 'NA' ? 'Unknown (NA)' : countryName(value));

  function choose(code: string) {
    value = code;
    open = false;
    query = '';
    root?.querySelector<HTMLButtonElement>('.country-button')?.focus();
  }

  function openList() {
    open = true;
    query = '';
    active = Math.max(0, options.findIndex((o) => o.code === value));
    requestAnimationFrame(() => {
      input?.focus();
      root?.querySelector('.country-option.active')?.scrollIntoView({ block: 'nearest' });
    });
  }

  function keydown(e: KeyboardEvent) {
    if (e.key === 'ArrowDown') active = Math.min(options.length - 1, active + 1);
    else if (e.key === 'ArrowUp') active = Math.max(0, active - 1);
    else if (e.key === 'Enter' && options[active]) choose(options[active].code);
    else if (e.key === 'Escape') open = false;
    else return;
    e.preventDefault();
    e.stopPropagation(); // keep Escape from closing the dialog
    requestAnimationFrame(() => root?.querySelector('.country-option.active')?.scrollIntoView({ block: 'nearest' }));
  }

  function focusout(e: FocusEvent) {
    if (!root?.contains(e.relatedTarget as Node)) open = false;
  }
</script>

<div class="country-select" bind:this={root} onfocusout={focusout}>
  <button {id} type="button" class="country-button" onclick={() => (open ? (open = false) : openList())} aria-haspopup="listbox" aria-expanded={open}>
    <CountryFlag country={value} />
    <span>{label}</span>
  </button>
  {#if open}
    <div class="country-pop">
      <input
        bind:this={input}
        bind:value={query}
        oninput={() => (active = 0)}
        onkeydown={keydown}
        placeholder="Search countries"
        role="combobox"
        aria-expanded="true"
        aria-controls="{id}-list"
        aria-label="Search countries"
        autocomplete="off"
      />
      <ul class="country-list" id="{id}-list" role="listbox">
        {#each options as o, i (o.code)}
          <li>
            <button type="button" role="option" aria-selected={o.code === value} class="country-option" class:active={i === active} onclick={() => choose(o.code)}>
              <CountryFlag country={o.code} />
              <span>{o.name}</span>
              {#if o.code.length === 2 && o.code !== 'NA'}<span class="muted">{o.code}</span>{/if}
            </button>
          </li>
        {:else}
          <li class="muted country-none">No country matches.</li>
        {/each}
      </ul>
    </div>
  {/if}
</div>
