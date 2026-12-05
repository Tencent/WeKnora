// Stable numeric codes are defined in internal/errors/errors.go. Generic bad
// request/validation codes and unknown codes keep the server's actionable text.
export function localizedApiErrorMessage(data: unknown, t: (key: string) => string): string | undefined {
  if (!data || typeof data !== 'object' || !('error' in data)) return undefined
  const error = data.error
  if (!error || typeof error !== 'object' || !('code' in error)) return undefined
  switch (error.code) {
    case 2000: return t('error.api.workspaceNotFound')
    case 2001: return t('error.api.workspaceAlreadyExists')
    case 2002: return t('error.api.workspaceInactive')
    case 2005: return t('error.api.workspaceCreationDisabled')
    case 2100: return t('error.api.agentThinkingModelRequired')
    case 2101: return t('error.api.agentToolsRequired')
    case 2102: return t('error.api.agentMaxIterationsInvalid')
    case 2103: return t('error.api.agentTemperatureInvalid')
    default: return undefined
  }
}
