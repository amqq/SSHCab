// Template step tree types, helpers and the flowchart layout.

export type StepType = 'command' | 'script' | 'upload' | 'condition';
export type CheckType = 'contains' | 'not_contains' | 'regex' | 'exit_equals' | 'exit_not_equals';

export interface Check {
  step_id: string;
  check: CheckType;
  value: string;
}

export interface Branch {
  id: string;
  label?: string;
  when: Check;
  steps: Step[];
}

export interface UploadStep {
  source: 'library' | 'url';
  file_id?: number;
  url?: string;
  dest_dir: string;
  file_name: string;
  create_dir: boolean;
  overwrite: boolean;
}

export interface Step {
  id: string;
  type: StepType;
  name?: string;
  command?: { commands: string };
  script?: { script_id: number };
  upload?: UploadStep;
  condition?: { branches: Branch[]; else: Step[] };
}

export interface Template {
  id: number;
  name: string;
  description: string;
  steps: Step[];
  created_at: string;
  updated_at: string;
  last_used_at: string | null;
}

export interface TemplateListItem {
  id: number;
  name: string;
  description: string;
  step_count: number;
  created_at: string;
  updated_at: string;
  last_used_at: string | null;
}

export const checkLabels: Record<CheckType, string> = {
  contains: 'output contains',
  not_contains: 'output does not contain',
  regex: 'output matches regex',
  exit_equals: 'exit code is',
  exit_not_equals: 'exit code is not',
};

export function newId(prefix = 's'): string {
  return prefix + Math.random().toString(36).slice(2, 10);
}

export function newStep(type: StepType, avail: Step[] = []): Step {
  const id = newId();
  switch (type) {
    case 'command':
      return { id, type, name: '', command: { commands: '' } };
    case 'script':
      return { id, type, name: '', script: { script_id: 0 } };
    case 'upload':
      return { id, type, name: '', upload: { source: 'library', file_id: 0, url: '', dest_dir: '', file_name: '', create_dir: false, overwrite: false } };
    case 'condition':
      return {
        id,
        type,
        name: '',
        condition: { branches: [newBranch(avail)], else: [] },
      };
  }
}

export function newBranch(avail: Step[]): Branch {
  const last = avail[avail.length - 1];
  return { id: newId('b'), label: '', when: { step_id: last?.id ?? '', check: 'contains', value: '' }, steps: [] };
}

export function describeCheck(c: Check, names?: Map<string, string>): string {
  const step = names?.get(c.step_id);
  const prefix = step ? `${step}: ` : '';
  switch (c.check) {
    case 'contains':
      return `${prefix}output contains "${c.value}"`;
    case 'not_contains':
      return `${prefix}output does not contain "${c.value}"`;
    case 'regex':
      return `${prefix}output matches /${c.value}/`;
    case 'exit_equals':
      return `${prefix}exit code is ${c.value}`;
    case 'exit_not_equals':
      return `${prefix}exit code is not ${c.value}`;
  }
}

export interface Lookup {
  scripts: Map<number, string>;
  files: Map<number, string>;
}

/** Default display name of a step (used when the name is empty). */
export function stepTitle(s: Step, lookup?: Lookup): string {
  if (s.name?.trim()) return s.name.trim();
  switch (s.type) {
    case 'command': {
      const first = (s.command?.commands ?? '').split('\n').find((l) => l.trim());
      return first ? first.trim() : 'Run commands';
    }
    case 'script': {
      const n = lookup?.scripts.get(s.script?.script_id ?? 0);
      return n ? `Run script ${n}` : 'Run script';
    }
    case 'upload': {
      const u = s.upload!;
      const src = u.source === 'url' ? (u.url?.split('/').pop() || 'file') : (lookup?.files.get(u.file_id ?? 0) ?? 'file');
      return `Upload ${src}`;
    }
    case 'condition':
      return 'Condition';
  }
}

/** Visits every step in execution order. */
export function walk(steps: Step[], fn: (s: Step) => void) {
  for (const s of steps) {
    fn(s);
    if (s.condition) {
      for (const b of s.condition.branches) walk(b.steps, fn);
      walk(s.condition.else, fn);
    }
  }
}

export function stepNames(steps: Step[], lookup?: Lookup): Map<string, string> {
  const m = new Map<string, string>();
  walk(steps, (s) => m.set(s.id, stepTitle(s, lookup)));
  return m;
}

// ---- flowchart layout ---------------------------------------------------

export const NODE_W = 230;
export const NODE_H = 62;
const GAP_Y = 56;
const GAP_X = 36;

export interface FlowNodeData {
  kind: 'start' | 'end' | StepType;
  title: string;
  subtitle: string;
  stepId?: string;
  status?: string;
  [key: string]: unknown;
}

export interface FlowNode {
  id: string;
  type: 'step';
  position: { x: number; y: number };
  data: FlowNodeData;
  draggable: false;
  connectable: false;
  width: number;
  height: number;
}

export interface FlowEdge {
  id: string;
  source: string;
  target: string;
  label?: string;
  type: 'smoothstep';
  class?: string;
}

interface Exit {
  source: string;
  label?: string;
}

function armsOf(s: Step, names: Map<string, string>): { label: string; steps: Step[] }[] {
  const c = s.condition!;
  return [
    ...c.branches.map((b) => ({ label: b.label?.trim() || describeCheck(b.when, names), steps: b.steps })),
    { label: c.else.length ? 'else' : 'otherwise: continue', steps: c.else },
  ];
}

function measureSeq(steps: Step[], names: Map<string, string>): number {
  let w = NODE_W;
  for (const s of steps) w = Math.max(w, measureStep(s, names));
  return w;
}

function measureStep(s: Step, names: Map<string, string>): number {
  if (s.type !== 'condition' || !s.condition) return NODE_W;
  const arms = armsOf(s, names);
  const total = arms.reduce((sum, a) => sum + measureSeq(a.steps, names), 0) + GAP_X * (arms.length - 1);
  return Math.max(NODE_W, total);
}

function subtitleOf(s: Step): string {
  switch (s.type) {
    case 'command':
      return 'Command';
    case 'script':
      return 'Script';
    case 'upload': {
      const u = s.upload!;
      return u.dest_dir ? `→ ${u.dest_dir.replace(/\/$/, '')}/${u.file_name}` : 'File upload';
    }
    case 'condition':
      return `${s.condition?.branches.length ?? 0} branch${s.condition?.branches.length === 1 ? '' : 'es'} + else`;
  }
}

/**
 * Lays the step tree out top to bottom. Conditions fan out into one column
 * per branch (plus else); all branch ends connect to the next step.
 */
export function layout(steps: Step[], lookup?: Lookup, statuses?: Map<string, string>): { nodes: FlowNode[]; edges: FlowEdge[] } {
  const names = stepNames(steps, lookup);
  const nodes: FlowNode[] = [];
  const edges: FlowEdge[] = [];
  let edgeN = 0;

  const node = (id: string, x: number, y: number, data: FlowNodeData) =>
    nodes.push({ id, type: 'step', position: { x, y }, data, draggable: false, connectable: false, width: NODE_W, height: NODE_H });
  const connect = (from: Exit[], target: string) => {
    for (const e of from) {
      edges.push({ id: `e${edgeN++}`, source: e.source, target, label: e.label, type: 'smoothstep', class: e.label ? 'branch-edge' : '' });
    }
  };

  function place(list: Step[], cx: number, y: number, incoming: Exit[]): { exits: Exit[]; y: number } {
    let exits = incoming;
    for (const s of list) {
      const id = `n-${s.id}`;
      node(id, cx - NODE_W / 2, y, {
        kind: s.type,
        title: stepTitle(s, lookup),
        subtitle: subtitleOf(s),
        stepId: s.id,
        status: statuses?.get(s.id),
      });
      connect(exits, id);
      y += NODE_H + GAP_Y;
      if (s.type === 'condition' && s.condition) {
        const arms = armsOf(s, names);
        const widths = arms.map((a) => measureSeq(a.steps, names));
        const total = widths.reduce((a, b) => a + b, 0) + GAP_X * (arms.length - 1);
        let x = cx - total / 2;
        let maxY = y;
        const out: Exit[] = [];
        arms.forEach((arm, i) => {
          const armCx = x + widths[i] / 2;
          if (arm.steps.length === 0) {
            out.push({ source: id, label: arm.label });
          } else {
            const r = place(arm.steps, armCx, y, [{ source: id, label: arm.label }]);
            out.push(...r.exits);
            maxY = Math.max(maxY, r.y);
          }
          x += widths[i] + GAP_X;
        });
        exits = out;
        y = maxY;
      } else {
        exits = [{ source: id }];
      }
    }
    return { exits, y };
  }

  const width = measureSeq(steps, names);
  const cx = width / 2;
  node('start', cx - NODE_W / 2, 0, { kind: 'start', title: 'Start', subtitle: '' });
  const r = place(steps, cx, NODE_H + GAP_Y, [{ source: 'start' }]);
  node('end', cx - NODE_W / 2, r.y, { kind: 'end', title: 'End', subtitle: '' });
  connect(r.exits, 'end');
  return { nodes, edges };
}
