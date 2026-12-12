<script lang="ts">
  import { Handle, Position, type NodeProps } from '@xyflow/svelte';
  import Icon from '../Icon.svelte';
  import type { FlowNodeData } from '../../lib/templates';

  let { data, selected }: NodeProps & { data: FlowNodeData } = $props();

  const icons: Record<string, string> = {
    command: 'terminal',
    script: 'script',
    upload: 'upload',
    condition: 'template',
    start: 'process',
    end: 'check',
  };
</script>

<div class="flow-node kind-{data.kind} status-{data.status ?? 'none'}" class:selected>
  {#if data.kind !== 'start'}<Handle type="target" position={Position.Top} />{/if}
  <span class="flow-icon"><Icon name={icons[data.kind]} size={16} /></span>
  <span class="flow-text">
    <span class="flow-title" title={data.title}>{data.title}</span>
    {#if data.subtitle}<span class="flow-sub" title={data.subtitle}>{data.subtitle}</span>{/if}
  </span>
  {#if data.status}<span class="flow-status" title={data.status}></span>{/if}
  {#if data.kind !== 'end'}<Handle type="source" position={Position.Bottom} />{/if}
</div>
