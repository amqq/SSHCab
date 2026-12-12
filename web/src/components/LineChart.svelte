<script lang="ts">
  // Small dependency-free SVG line chart for monitoring series.
  let {
    series,
    max,
    format,
    height = 120,
    label,
  }: {
    series: { name: string; values: number[]; color: string }[];
    max?: number;
    format: (v: number) => string;
    height?: number;
    label: string;
  } = $props();

  const W = 600;
  let top = $derived(Math.max(max ?? 0, ...series.flatMap((s) => s.values), 1e-9));
  let n = $derived(Math.max(2, ...series.map((s) => s.values.length)));

  function path(values: number[]): string {
    if (values.length === 0) return '';
    const step = W / (n - 1);
    const offset = (n - values.length) * step;
    return values
      .map((v, i) => `${i === 0 ? 'M' : 'L'}${(offset + i * step).toFixed(1)},${(height - (v / top) * (height - 6) - 3).toFixed(1)}`)
      .join(' ');
  }
  function area(values: number[]): string {
    const p = path(values);
    if (!p) return '';
    const step = W / (n - 1);
    const startX = (n - values.length) * step;
    return `${p} L${W},${height} L${startX.toFixed(1)},${height} Z`;
  }
</script>

<figure class="chart">
  <svg viewBox="0 0 {W} {height}" preserveAspectRatio="none" role="img" aria-label={label} style:height="{height}px">
    {#each [0.25, 0.5, 0.75] as g}
      <line x1="0" x2={W} y1={height * g} y2={height * g} class="chart-grid" />
    {/each}
    {#each series as s}
      <path d={area(s.values)} fill={s.color} opacity="0.12" />
      <path d={path(s.values)} fill="none" stroke={s.color} stroke-width="2" vector-effect="non-scaling-stroke" />
    {/each}
  </svg>
  <figcaption>
    {#each series as s}
      <span><span class="legend" style:background={s.color}></span>{s.name}: <strong>{format(s.values[s.values.length - 1] ?? 0)}</strong></span>
    {/each}
    <span class="muted chart-max">max {format(top)}</span>
  </figcaption>
</figure>
