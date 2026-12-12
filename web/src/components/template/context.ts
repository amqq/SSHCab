import { getContext, setContext } from 'svelte';
import type { LibraryFile, ScriptListItem } from '../../lib/api';
import type { Lookup } from '../../lib/templates';

/** Shared state of the template editor (a $state object). */
export interface EditorState {
  scripts: ScriptListItem[];
  files: LibraryFile[];
  selected: string;
  errors: Record<string, string>;
  lookup: Lookup;
}

const KEY = Symbol('template-editor');

export function setEditor(s: EditorState) {
  setContext(KEY, s);
}

export function editor(): EditorState {
  return getContext<EditorState>(KEY);
}
