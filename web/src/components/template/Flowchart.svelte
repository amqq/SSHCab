<script lang="ts">
  import { SvelteFlow, Background, Controls } from '@xyflow/svelte';
  import '@xyflow/svelte/dist/style.css';
  import StepNode from './StepNode.svelte';
  import { layout, type Step, type Lookup, type FlowNode, type FlowEdge } from '../../lib/templates';

  // Read-only flowchart of a template. Clicking a step calls onselect.
  let {
    steps,
    lookup,
    statuses,
    selectedId = '',
    onselect,
    height = '560px',
  }: {
    steps: Step[];
    lookup?: Lookup;
    statuses?: Map<string, string>;
    selectedId?: string;
    onselect?: (stepId: string) => void;
    height?: string;
  } = $props();

  const nodeTypes = { step: StepNode };

  let nodes = $state.raw<FlowNode[]>([]);
  let edges = $state.raw<FlowEdge[]>([]);
  let flowKey = $state(0);

  // Recompute the layout when the tree changes (deep: serialise it).
  let signature = $derived(JSON.stringify(steps) + JSON.stringify([...(statuses ?? new Map())]));
  let lastShape = '';
  $effect(() => {
    signature;
    const r = layout(steps, lookup, statuses);
    nodes = r.nodes.map((n) => ({ ...n, selected: n.data.stepId === selectedId && !!selectedId }));
    edges = r.edges;
    // Re-fit the view when the number of nodes changes.
    const shape = String(r.nodes.length);
    if (shape !== lastShape) {
      lastShape = shape;
      flowKey++;
    }
  });
</script>

<div class="flowchart" style:height>
  {#key flowKey}
    <SvelteFlow
      bind:nodes
      bind:edges
      {nodeTypes}
      fitView
      fitViewOptions={{ padding: 0.15, maxZoom: 1 }}
      minZoom={0.2}
      maxZoom={1.5}
      nodesDraggable={false}
      nodesConnectable={false}
      elementsSelectable={!!onselect}
      onnodeclick={({ node }) => {
        const id = (node.data as { stepId?: string }).stepId;
        if (id) onselect?.(id);
      }}
    >
      <Background gap={20} />
      <Controls showLock={false} />
    </SvelteFlow>
  {/key}
</div>
