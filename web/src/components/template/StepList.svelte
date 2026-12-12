<script lang="ts">
  import Self from './StepList.svelte';
  import StepForm from './StepForm.svelte';
  import Icon from '../Icon.svelte';
  import { editor } from './context';
  import { newStep, newBranch, stepTitle, describeCheck, stepNames, type Step, type StepType } from '../../lib/templates';

  // One sequence of steps. Conditions render their branches as nested lists.
  let {
    steps = $bindable(),
    avail = [],
    depth = 0,
    allSteps,
  }: { steps: Step[]; avail?: Step[]; depth?: number; allSteps: Step[] } = $props();

  const ed = editor();

  const icons: Record<StepType, string> = { command: 'terminal', script: 'script', upload: 'upload', condition: 'template' };
  const typeLabels: Record<StepType, string> = { command: 'Command', script: 'Script', upload: 'Upload', condition: 'Condition' };

  /** Steps a condition at position i may check: earlier unconditional steps. */
  function availAt(i: number): Step[] {
    return [...avail, ...steps.slice(0, i).filter((s) => s.type !== 'condition')];
  }

  function add(type: StepType) {
    const s = newStep(type, availAt(steps.length));
    steps.push(s);
    ed.selected = s.id;
  }

  function move(i: number, d: number) {
    const j = i + d;
    if (j < 0 || j >= steps.length) return;
    [steps[i], steps[j]] = [steps[j], steps[i]];
  }

  function remove(i: number) {
    if (ed.selected === steps[i].id) ed.selected = '';
    steps.splice(i, 1);
  }

  let names = $derived(stepNames(allSteps, ed.lookup));
</script>

<ol class="step-list" class:nested={depth > 0}>
  {#each steps as step, i (step.id)}
    <li class="step-item" class:selected={ed.selected === step.id} class:has-error={!!ed.errors[step.id]}>
      <div class="step-row">
        <button type="button" class="step-select" onclick={() => (ed.selected = ed.selected === step.id ? '' : step.id)} aria-expanded={ed.selected === step.id}>
          <span class="step-icon kind-{step.type}"><Icon name={icons[step.type]} size={15} /></span>
          <span class="step-text">
            <span class="step-title">{stepTitle(step, ed.lookup)}</span>
            <span class="step-type">{typeLabels[step.type]}</span>
          </span>
        </button>
        <div class="row-actions">
          <button class="icon-btn" type="button" aria-label="Move up" disabled={i === 0} onclick={() => move(i, -1)}><Icon name="up" size={15} /></button>
          <button class="icon-btn" type="button" aria-label="Move down" disabled={i === steps.length - 1} onclick={() => move(i, 1)}><Icon name="down" size={15} /></button>
          <button class="icon-btn danger" type="button" aria-label="Delete step" onclick={() => remove(i)}><Icon name="trash" size={15} /></button>
        </div>
      </div>
      {#if ed.errors[step.id]}<p class="field-error step-error">{ed.errors[step.id]}</p>{/if}
      {#if ed.selected === step.id}
        <div class="step-form">
          <StepForm bind:step={steps[i]} avail={availAt(i)} {names} />
        </div>
      {/if}
      {#if step.type === 'condition' && step.condition}
        <div class="branches">
          {#each step.condition.branches as branch, bi (branch.id)}
            <div class="branch">
              <div class="branch-head">
                <span class="branch-kw">{bi === 0 ? 'If' : 'Else if'}</span>
                <span class="branch-desc">{branch.label?.trim() || describeCheck(branch.when, names)}</span>
              </div>
              <Self bind:steps={branch.steps} avail={availAt(i)} depth={depth + 1} {allSteps} />
            </div>
          {/each}
          <div class="branch">
            <div class="branch-head"><span class="branch-kw">Else</span><span class="branch-desc">{step.condition.else.length ? '' : 'nothing: continue after the condition'}</span></div>
            <Self bind:steps={step.condition.else} avail={availAt(i)} depth={depth + 1} {allSteps} />
          </div>
          <button class="btn btn-sm add-branch" type="button" onclick={() => step.condition!.branches.push(newBranch(availAt(i)))}>
            <Icon name="plus" size={14} /> Add else-if branch
          </button>
        </div>
      {/if}
    </li>
  {/each}
</ol>
<div class="add-step" class:nested={depth > 0}>
  <span class="muted">Add</span>
  <button class="btn btn-sm" type="button" onclick={() => add('command')}><Icon name="terminal" size={14} /> Command</button>
  <button class="btn btn-sm" type="button" onclick={() => add('script')}><Icon name="script" size={14} /> Script</button>
  <button class="btn btn-sm" type="button" onclick={() => add('upload')}><Icon name="upload" size={14} /> Upload</button>
  <button class="btn btn-sm" type="button" onclick={() => add('condition')} disabled={availAt(steps.length).length === 0} title={availAt(steps.length).length ? '' : 'Add a step first: conditions check an earlier step'}>
    <Icon name="template" size={14} /> Condition
  </button>
</div>
