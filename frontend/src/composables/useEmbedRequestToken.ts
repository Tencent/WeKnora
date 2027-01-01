import { inject, provide, type InjectionKey } from 'vue'

export type EmbedTokenResolver = (rejectedToken?: string) => Promise<string>

const embedTokenResolverKey: InjectionKey<EmbedTokenResolver> = Symbol('weknora-embed-token-resolver')

/** Make the embed token resolver available to descendants of the embed chat. */
export function provideEmbedTokenResolver(resolver: EmbedTokenResolver): void {
  provide(embedTokenResolverKey, resolver)
}

/** Resolve the embed token on demand from a component that sends an embed request. */
export function useEmbedTokenResolver(): EmbedTokenResolver | undefined {
  return inject(embedTokenResolverKey, undefined)
}

export async function embedRequestToken(
  resolver: EmbedTokenResolver | undefined,
  fallbackToken: string | undefined,
): Promise<string> {
  if (resolver) return resolver()
  return fallbackToken || ''
}
