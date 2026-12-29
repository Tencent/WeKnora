import type { ParserEnginesResponse } from '@/api/system'

export function parserCheckPassed(
  name: string | undefined,
  response: ParserEnginesResponse,
  connected: boolean,
): boolean {
  if (name === 'builtin' || !name) {
    // Older servers only report the connection state.
    return connected && (response.remote_engines_status ?? 'ok') === 'ok'
  }
  // Independently registered parsers can work without DocReader.
  return response.data?.some(engine => engine.Name === name && engine.Available === true) ?? false
}
