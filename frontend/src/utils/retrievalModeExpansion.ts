export const RETRIEVAL_MODES_EXPANDED_KEY = 'weknora_retrieval_modes_expanded';

type StorageLike = Pick<Storage, 'getItem' | 'setItem'>;

function defaultStorage(): StorageLike | undefined {
  try {
    return typeof localStorage !== 'undefined' ? localStorage : undefined;
  } catch {
    return undefined;
  }
}

// The "检索模式" group in the agent picker is collapsed by default so the
// agent groups below stay visible even when the dropdown opens upward with
// limited height. The expanded state persists across sessions.
export function loadRetrievalModesExpanded(storage: StorageLike | undefined = defaultStorage()): boolean {
  try {
    return storage?.getItem(RETRIEVAL_MODES_EXPANDED_KEY) === '1';
  } catch {
    return false;
  }
}

export function saveRetrievalModesExpanded(expanded: boolean, storage: StorageLike | undefined = defaultStorage()): void {
  try {
    storage?.setItem(RETRIEVAL_MODES_EXPANDED_KEY, expanded ? '1' : '0');
  } catch {
    // Storage unavailable (private mode) — the toggle still works in memory.
  }
}
