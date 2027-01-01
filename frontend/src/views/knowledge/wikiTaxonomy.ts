import type { WikiTaxonomyConfig } from '@/api/knowledge-base'

export function taxonomyFields(config?: WikiTaxonomyConfig) {
  const hadTaxonomy = Boolean(config?.categories?.length)
  return {
    taxonomyCategories: hadTaxonomy ? JSON.stringify(config?.categories, null, 2) : '',
    taxonomyFallback: config?.fallback || '',
    hadTaxonomy,
  }
}

export function parseTaxonomy(fields: ReturnType<typeof taxonomyFields>): WikiTaxonomyConfig | undefined {
  const text = fields.taxonomyCategories.trim()
  if (!text && !fields.hadTaxonomy) return undefined
  const categories = text ? JSON.parse(text) : []
  if (!Array.isArray(categories) || categories.some(category =>
    typeof category?.name !== 'string' || !category.name.trim() ||
    (category.description !== undefined && typeof category.description !== 'string')
  )) {
    throw new Error('Invalid Wiki categories')
  }
  return { categories, fallback: categories.length ? fields.taxonomyFallback.trim() : '' }
}
