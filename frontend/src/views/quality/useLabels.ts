import { useI18n } from 'vue-i18n'

export function useLabels() {
  const { locale } = useI18n()
  return (cn: string, en: string) => locale.value.startsWith('zh') ? cn : en
}

export const reasons = {
  unanswered: ['没回答', 'No answer'],
  incorrect: ['事实错误', 'Incorrect facts'],
  outdated: ['信息过时', 'Outdated'],
  missing_condition: ['遗漏条件', 'Missing conditions'],
  unsupported_citation: ['引用不支持', 'Unsupported citation'],
  other: ['其他', 'Other'],
} as const
