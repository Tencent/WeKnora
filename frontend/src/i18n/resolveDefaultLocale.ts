export const SUPPORTED_LOCALES = ['zh-CN'] as const
export type SupportedLocale = (typeof SUPPORTED_LOCALES)[number]

export const BUILT_IN_DEFAULT: SupportedLocale = 'zh-CN'

/** Resolve deployment default locale before any user preference is applied. */
export function resolveDefaultLocale(
  _runtimeLocale?: string | null,
  _buildTimeLocale?: string | null,
): SupportedLocale {
  // Windows Lite 中文版仅提供简体中文界面，忽略任何其他语言配置。
  return BUILT_IN_DEFAULT
}
