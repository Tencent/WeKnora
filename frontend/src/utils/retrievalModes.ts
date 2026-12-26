import { BUILTIN_QUICK_ANSWER_ID, BUILTIN_SMART_REASONING_ID } from '@/api/agent';

// Retrieval modes shown as a separate group at the top of the chat agent
// picker. Each mode runs one retrieval method on its own, on top of the base
// agent listed here. `value` matches the backend types.RetrievalMode.
export interface RetrievalModeDef {
  value: string;
  labelKey: string;
  hintKey: string;
  descKey: string;
  tagsKey: string;
  icon: string;
  baseAgentId: string;
}

export const BUILTIN_WIKI_RESEARCHER_ID = 'builtin-wiki-researcher';

export const RETRIEVAL_MODES: RetrievalModeDef[] = [
  { value: 'vector', labelKey: 'retrievalMode.vector', hintKey: 'retrievalMode.hintVector', descKey: 'retrievalMode.descVector', tagsKey: 'retrievalMode.tagsVector', icon: '向', baseAgentId: BUILTIN_QUICK_ANSWER_ID },
  { value: 'keyword', labelKey: 'retrievalMode.keyword', hintKey: 'retrievalMode.hintKeyword', descKey: 'retrievalMode.descKeyword', tagsKey: 'retrievalMode.tagsKeyword', icon: '关', baseAgentId: BUILTIN_QUICK_ANSWER_ID },
  { value: 'hybrid', labelKey: 'retrievalMode.hybrid', hintKey: 'retrievalMode.hintHybrid', descKey: 'retrievalMode.descHybrid', tagsKey: 'retrievalMode.tagsHybrid', icon: '混', baseAgentId: BUILTIN_QUICK_ANSWER_ID },
  { value: 'wiki', labelKey: 'retrievalMode.wiki', hintKey: 'retrievalMode.hintWiki', descKey: 'retrievalMode.descWiki', tagsKey: 'retrievalMode.tagsWiki', icon: '维', baseAgentId: BUILTIN_WIKI_RESEARCHER_ID },
  { value: 'graph', labelKey: 'retrievalMode.graph', hintKey: 'retrievalMode.hintGraph', descKey: 'retrievalMode.descGraph', tagsKey: 'retrievalMode.tagsGraph', icon: '图', baseAgentId: BUILTIN_SMART_REASONING_ID },
  { value: 'multimodal', labelKey: 'retrievalMode.multimodal', hintKey: 'retrievalMode.hintMultimodal', descKey: 'retrievalMode.descMultimodal', tagsKey: 'retrievalMode.tagsMultimodal', icon: '多', baseAgentId: BUILTIN_QUICK_ANSWER_ID },
];

export function findRetrievalMode(value: string | undefined | null): RetrievalModeDef | undefined {
  if (!value) return undefined;
  return RETRIEVAL_MODES.find(mode => mode.value === value);
}

export {
  RETRIEVAL_MODES_EXPANDED_KEY,
  loadRetrievalModesExpanded,
  saveRetrievalModesExpanded,
} from './retrievalModeExpansion';
