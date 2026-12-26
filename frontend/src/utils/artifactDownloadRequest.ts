/**
 * Shared planning for skill-generated artifact downloads.
 *
 * Logged-in users fetch artifacts through the Bearer-authenticated session
 * endpoint. Embed visitors have no Bearer/tenant credentials, so their
 * downloads must stay on the channel-scoped embed endpoint with the same
 * Embed token + signed session handle used by the rest of the embed API.
 */

export interface EmbedArtifactAccess {
  channelId: string;
  token: string;
  sessionSig?: string;
  visitorId?: string;
}

export interface ArtifactAccessContext {
  sessionId: string;
  messageId: string;
  embed?: EmbedArtifactAccess;
}

export type ArtifactDownloadPlan =
  | {
    mode: 'admin';
    sessionId: string;
    messageId: string;
    index: number;
  }
  | {
    mode: 'embed';
    channelId: string;
    token: string;
    sessionId: string;
    messageId: string;
    index: number;
    sessionSig: string;
    visitorId: string;
  };

export function planArtifactDownload(
  context: ArtifactAccessContext,
  index: number,
): ArtifactDownloadPlan {
  const sessionId = (context.sessionId || '').trim();
  const messageId = (context.messageId || '').trim();
  if (!sessionId || !messageId) {
    throw new Error('Missing artifact session or message');
  }
  if (!Number.isInteger(index) || index < 0) {
    throw new Error('Invalid artifact index');
  }
  if (context.embed) {
    const channelId = (context.embed.channelId || '').trim();
    const token = (context.embed.token || '').trim();
    if (!channelId || !token) {
      throw new Error('Missing embed artifact credentials');
    }
    return {
      mode: 'embed',
      channelId,
      token,
      sessionId,
      messageId,
      index,
      sessionSig: (context.embed.sessionSig || '').trim(),
      visitorId: (context.embed.visitorId || '').trim(),
    };
  }
  return { mode: 'admin', sessionId, messageId, index };
}
