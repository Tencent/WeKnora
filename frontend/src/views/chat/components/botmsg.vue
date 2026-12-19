<template>
    <div class="bot_msg" :class="{ 'is-embedded': embeddedMode }">
        <div style="display: flex;flex-direction: column; gap:8px">
            <!-- 显示@的知识库和文件（非 Agent 模式下显示） -->
            <div v-if="!session.isAgentMode && mentionedItems && mentionedItems.length > 0" class="mentioned_items">
                <span v-for="item in mentionedItems" :key="item.id" class="mentioned_tag" :class="[
                    mentionTagClass(item)
                ]">
                    <span class="tag_icon">
                        <t-icon v-if="item.type === 'kb'"
                            :name="item.kb_type === 'faq' ? 'chat-bubble-help' : 'folder'" />
                        <t-icon v-else :name="mentionTagIcon(item)" />
                    </span>
                    <span class="tag_name">{{ item.name }}</span>
                </span>
            </div>
            <div v-if="session.isRagMode" class="rag-answer-stack">
                <RagPipelineProgress :session="session" :embedded-mode="embeddedMode" />
                <AgentStreamDisplay v-if="session.isAgentMode" :session="session" :session-id="sessionId"
                    :user-query="userQuery" :rag-mode="true" :follow-up-loading="followUpLoading"
                    :embedded-mode="embeddedMode" defer-tool-approvals
                    :can-fork="canFork"
                    :can-rewind="canRewind"
                    @fork="emit('fork', $event)"
                    @rewind="emit('rewind', $event)"
                    @render-complete-change="emit('render-complete-change', $event)" />
            </div>
            <template v-else>
                <!-- A plain answer has no timeline to put the memory row on, so
                     it gets the standalone row. Agent turns render theirs inside
                     the agent timeline instead, next to the steps it belongs
                     with. -->
                <RagPipelineProgress v-if="!session.isAgentMode && session.used_memories?.length"
                    :session="session" :embedded-mode="embeddedMode" memory-only />
                <docInfo v-if="session.knowledge_references?.length" :session="session"></docInfo>
                <AgentStreamDisplay :session="session" :session-id="sessionId" :user-query="userQuery"
                    v-if="session.isAgentMode" :follow-up-loading="followUpLoading"
                    :embedded-mode="embeddedMode" defer-tool-approvals
                    :can-fork="canFork"
                    :can-rewind="canRewind"
                    @fork="emit('fork', $event)"
                    @rewind="emit('rewind', $event)"
                    @render-complete-change="emit('render-complete-change', $event)" />
            </template>
            <deepThink :deepSession="session" v-if="session.showThink && !session.isAgentMode"></deepThink>
        </div>
        <!-- 非 Agent 模式下才显示传统的 markdown 渲染 -->
        <div ref="parentMd" v-if="!session.hideContent && !session.isAgentMode">
            <!-- 直接渲染完整内容，避免切分导致的问题，样式与 thinking 一致 -->
            <!-- 只有当有实际内容时才显示包围框 -->
            <div class="content-wrapper" v-if="hasActualContent">
                <div class="ai-markdown-template markdown-content" v-stable-html="renderedHTML"
                    @click="handleWikiClick" @auxclick.middle="handleWikiClick">
                </div>
            </div>
            <!-- 复制和添加到知识库按钮 - 非 Agent 模式下显示 -->
            <div v-if="answerFullyRendered && (content || session.content)" class="answer-toolbar"
                :class="{ 'answer-toolbar--persistent': hasArtifacts || artifactsCollecting }">
                <t-tooltip v-if="canFork" :content="forkTooltip">
                    <t-button size="small" variant="outline" shape="round" @click.stop="emitFork">
                        <ChatActionIcon name="git-branch" />
                    </t-button>
                </t-tooltip>
                <t-popconfirm
                    v-if="canRewind"
                    :confirm-btn="{ content: t('chat.rewind.confirmButton'), theme: 'danger', size: 'small' }"
                    :cancel-btn="{ content: t('chat.rewind.cancelButton'), size: 'small' }"
                    theme="warning"
                    placement="top"
                    :show-arrow="false"
                    overlay-class-name="wk-popover chat-rewind-popconfirm"
                    @confirm="emitRewind"
                >
                    <template #content>
                        <div class="chat-rewind-confirm__title">{{ t('chat.rewind.confirmTitle') }}</div>
                        <div class="chat-rewind-confirm__body">{{ t('chat.rewind.confirmBody') }}</div>
                    </template>
                    <t-tooltip :content="rewindTooltip">
                        <t-button size="small" variant="outline" shape="round" @click.stop>
                            <ChatActionIcon name="rollback" />
                        </t-button>
                    </t-tooltip>
                </t-popconfirm>
                <AssistantActionsButton v-if="canAskAssistant" icon-only :label="askAssistantTitle"
                    :actions="answerAssistantActions" @before-open="emitAskAssistant" />
                <t-button size="small" variant="outline" shape="round" @click.stop="handleCopyAnswer"
                    :title="$t('agent.copy')">
                    <ChatActionIcon name="copy" />
                </t-button>
                <t-button size="small" variant="outline" shape="round" @click.stop="handleAddToKnowledge"
                    :title="$t('agent.addToKnowledgeBase')">
                    <ChatActionIcon name="bookmark-add" />
                </t-button>
                <!-- Skill artifact download: only shown when this reply's
                     assistant message actually recorded any generated files.
                     Emptiness is the default: the button stays hidden for
                     conversational messages that never touched a skill. -->
                <span v-if="hasArtifacts || artifactsCollecting" class="answer-toolbar__artifact"
                    :class="{ 'is-collecting': artifactButtonCollecting, 'is-arrived': artifactArrived }"
                    @animationend="onArtifactArriveEnd">
                    <t-button size="small" variant="outline" shape="round"
                        :disabled="artifactButtonCollecting"
                        :title="hasArtifacts ? $t('agent.artifactDrawer.buttonTitle') : $t('agent.artifactDrawer.collecting')"
                        @click.stop="openArtifactDrawer()">
                        <t-icon v-if="artifactButtonCollecting" name="loading" class="answer-toolbar__artifact-spinner" />
                        <ChatActionIcon v-else name="folder" />
                    </t-button>
                    <span v-if="hasArtifacts" class="answer-toolbar__artifact-count" aria-hidden="true">{{ artifactCount }}</span>
                </span>
                <!-- Fallback 提示图标 -->
                <t-tooltip v-if="session.is_fallback" :content="$t('chat.fallbackHint')" placement="top">
                    <t-button size="small" variant="outline" shape="round" class="fallback-icon-btn">
                        <ChatActionIcon name="info-circle" />
                    </t-button>
                </t-tooltip>
                <!-- 输出被单次上限截断的提示 -->
                <t-tooltip v-if="session.truncated" :content="$t('chat.truncatedHint')" placement="top">
                    <t-button size="small" variant="outline" shape="round" class="fallback-icon-btn">
                        <ChatActionIcon name="info-circle" />
                    </t-button>
                </t-tooltip>
                <ChatRequestInfoButton v-if="showRequestInfo" :session="session" :session-id="sessionId" />
                <transition name="follow-up-toolbar-loading">
                    <span v-if="followUpLoading" class="answer-toolbar__follow-up-loading" role="status"
                        aria-live="polite">
                        <t-icon name="lightbulb" />
                        <span class="answer-toolbar__follow-up-label">{{ t('chat.followUpQuestionsLoading') }}</span>
                    </span>
                </transition>
            </div>
            <div v-if="isImgLoading" class="img_loading"><t-loading size="small"></t-loading><span>{{
                $t('common.loading') }}</span></div>
        </div>
        <picturePreview :reviewImg="reviewImg" :reviewUrl="reviewUrl" @closePreImg="closePreImg"></picturePreview>
        <Teleport to="body">
            <ChatCitationFloat :float="citationFloat" :on-enter="cancelCitationClose"
                :on-leave="scheduleCitationClose" />
        </Teleport>
        <ChatArtifactsDrawer
            v-if="hasArtifacts && embeddedMode"
            v-model:visible="showArtifactDrawer"
            :session-id="sessionId"
            :message-id="messageIdForArtifacts"
            :artifacts="liveArtifacts"
            :preview-index="artifactPreviewIndex"
        />
    </div>
</template>
<script setup lang="ts">
import { onMounted, onBeforeUnmount, watch, computed, ref, nextTick, onUpdated } from 'vue';
import { useRouter } from 'vue-router';
import { pageLinkLocation } from '@/utils/assistantPageLink';
import 'katex/dist/katex.min.css';
import docInfo from './docInfo.vue';
import deepThink from './deepThink.vue';
import AgentStreamDisplay from './AgentStreamDisplay.vue';
import RagPipelineProgress from './RagPipelineProgress.vue';
import ChatActionIcon from '@/components/ChatActionIcon.vue';
import AssistantActionsButton from '@/components/assistant/AssistantActionsButton.vue';
import ChatRequestInfoButton from '@/components/ChatRequestInfoButton.vue';
import ChatCitationFloat from '@/components/ChatCitationFloat.vue';
import picturePreview from '@/components/picture-preview.vue';
import ChatArtifactsDrawer from './ChatArtifactsDrawer.vue';
import type { ArtifactMeta } from '@/api/chat';
import type { ChatMessage } from '@/api/chat/streamTypes';
import { isCollectingSkillArtifacts } from '@/utils/skillArtifacts';
import { useArtifactArriveMotion } from '@/composables/useArtifactArriveMotion';
import { useChatSandboxPanel } from '@/composables/useChatSandboxPanel';
import { persistedAssistantId } from '@/utils/steerStreamFork';
import {
    sanitizeMarkdownHTML,
    safeMarkdownToHTML,
    createSafeImage,
    isValidImageURL,
    hydrateProtectedFileImages,
} from '@/utils/security';
import type { ProtectedFileAccessContext } from '@/utils/protectedFileAccess';
import { useProtectedImageRecovery } from '@/composables/useProtectedImageRecovery';
import {
    artifactIndexFromEventTarget,
    hydrateArtifactImages,
    isArtifactRefHref,
    renderArtifactReference,
    installArtifactLinkRenderer,
} from '@/utils/sandboxArtifactRefs';
import { useI18n } from 'vue-i18n';
import { MessagePlugin } from 'tdesign-vue-next';
import { useUIStore } from '@/stores/ui';
import { useAssistantStore } from '@/stores/assistant';
import {
    buildManualMarkdown,
    formatManualTitle,
    collectManualPreferredKbIds,
} from '@/utils/chatMessageShared';
import { copyWithToast } from '@/utils/clipboard';
import {
    createChatMarkdownRenderer,
    renderChatMarkdown,
} from '@/utils/chatMarkdownRenderer';
import {
    createMermaidCodeRenderer,
    renderMermaidInContainer,
    enhanceMarkdownContainer,
} from '@/utils/mermaidShared';
import { refreshMarkdownEnhancements } from '@/utils/markdownEnhancements';
import { useChatCitationPopover } from '@/composables/useChatCitationPopover';
import { useTypewriter } from '@/composables/useTypewriter';
import { vStableHtml } from '@/directives/stableHtml';
import { SKILL_ICON, type MentionRequestItem } from '@/types/mention';

const mentionTagClass = (item: MentionRequestItem): string => {
    if (item.type === 'kb') return item.kb_type === 'faq' ? 'faq-tag' : 'kb-tag';
    return `${item.type || 'file'}-tag`;
};

const mentionTagIcon = (item: MentionRequestItem): string => {
    if (item.type === 'tag') return 'tag';
    if (item.type === 'mcp') return 'tools';
    if (item.type === 'skill') return SKILL_ICON;
    return 'file';
};

const emit = defineEmits<{
    (e: 'scroll-bottom'): void;
    (e: 'render-complete-change', ready: boolean): void;
    (e: 'fork', messageId: string): void;
    (e: 'rewind', messageId: string): void;
    (e: 'ask-assistant', messageId: string): void;
}>();
const { t } = useI18n()
const router = useRouter();
const uiStore = useUIStore();
const parentMd = ref<HTMLElement | null>(null)
const reviewUrl = ref('')
const reviewImg = ref(false)
const isImgLoading = ref(false);
const props = withDefaults(
    defineProps<{
        content?: string;
        session?: ChatMessage;
        userQuery?: string;
        isFirstEnter?: boolean;
        embeddedMode?: boolean;
        sessionId?: string;
        followUpLoading?: boolean;
        canFork?: boolean;
        canRewind?: boolean;
        canAskAssistant?: boolean;
    }>(),
    {
        session: () => ({}),
        userQuery: '',
        embeddedMode: false,
        sessionId: '',
        followUpLoading: false,
        canFork: false,
        canRewind: false,
        canAskAssistant: false,
    }
);
// The popover evaluates sessionId during setup, so it must follow defineProps.
const { float: citationFloat, rebind: rebindCitations, cancelClose: cancelCitationClose, scheduleClose: scheduleCitationClose } = useChatCitationPopover(parentMd, {
    getKnowledgeReferences: () => props.session?.knowledge_references,
    sessionId: () => props.sessionId,
});

const canFork = computed(() => props.canFork === true && !props.embeddedMode)
const canRewind = computed(() => props.canRewind === true && !props.embeddedMode)
const forkTooltip = computed(() => t('chat.branchFromReply'))
const rewindTooltip = computed(() => t('chat.rewind.tooltip'))
const emitFork = () => {
    const messageId = persistedAssistantId(props.session) || props.session?.id
    if (messageId) emit('fork', messageId)
}
const emitRewind = () => {
    const messageId = persistedAssistantId(props.session) || props.session?.id
    if (messageId) emit('rewind', messageId)
}
const assistant = useAssistantStore()
const canAskAssistant = computed(() => props.canAskAssistant === true && !props.embeddedMode)
const askAssistantTitle = computed(() =>
    t('assistant.askAboutAnswer', { name: assistant.displayName || t('assistant.title') }))
const emitAskAssistant = () => {
    const messageId = persistedAssistantId(props.session) || props.session?.id
    if (messageId) emit('ask-assistant', messageId)
}
const answerAssistantActions = computed(() => {
    const source = JSON.stringify({ session_id: props.sessionId, message_id: persistedAssistantId(props.session) || props.session?.id })
    return [
        { key: 'document', label: t('assistant.actions.answerToDocument'), query: t('assistant.prompts.answerToDocument', { source }) },
        { key: 'faq', label: t('assistant.actions.answerToFaq'), query: t('assistant.prompts.answerToFaq', { source }) },
        { key: 'automation', label: t('assistant.actions.answerToAutomation'), query: t('assistant.prompts.answerToAutomation', { source }) },
    ]
})

const showRequestInfo = computed(() => !!(props.session?.request_id || props.session?.id));

// -----------------------------------------------------------------------------
// Skill artifact download (drawer in embedded mode; sandbox panel otherwise)
// -----------------------------------------------------------------------------
// The download button is opt-in per message: the toolbar checks
// `hasArtifacts` and only renders when the assistant message actually
// recorded a file. In the main app this opens the sandbox panel's artifacts
// tab. Embedded chat still uses ChatArtifactsDrawer.
const showArtifactDrawer = ref(false);
const sandboxPanel = useChatSandboxPanel();
const artifactList = computed<(ArtifactMeta & { url?: string })[]>(() => {
    const raw = props.session && props.session.artifacts;
    const list = Array.isArray(raw) ? raw : [];
    // Enrich each entry with its position so the download endpoint can
    // resolve it. Server responses already include `index` when they come
    // via listMessageArtifacts; SSE payloads that land through Message.Artifacts
    // omit it. Normalising here keeps ChatArtifactsDrawer index-agnostic.
    return list.map((a, i): ArtifactMeta & { url?: string } => ({
        ...a,
        index: a.index ?? i,
        file_name: a.file_name,
        file_type: a.file_type ?? '',
        file_size: a.file_size ?? 0,
        source_path: a.source_path ?? '',
        mod_time: a.mod_time ?? '',
        created_at: a.created_at ?? '',
    }));
});
// Deleted files stay in artifactList on purpose: the inline renderer needs the
// tombstone to tell "you deleted this" apart from "this handle belongs to some
// other message", and its position is still the download address of the files
// after it. Everything that counts or lists files uses the live view.
const liveArtifacts = computed(() => artifactList.value.filter((a) => !a.deleted_at));
const hasArtifacts = computed(() => liveArtifacts.value.length > 0);
const artifactCount = computed(() => liveArtifacts.value.length);
const { artifactArrived, onArtifactArriveEnd } = useArtifactArriveMotion(artifactCount);
const artifactsCollecting = computed(() => isCollectingSkillArtifacts(props.session));
const artifactButtonCollecting = computed(() => artifactsCollecting.value && !hasArtifacts.value);
const messageIdForArtifacts = computed(() => {
    // Steered segments have synthetic row IDs; artifact APIs address the
    // persisted assistant. Keep request_id as the in-flight fallback.
    return persistedAssistantId(props.session) || String(props.session?.request_id || '');
});
// Set when the drawer is opened by clicking an inline artifact card, so it
// lands directly on that file's preview instead of the list.
const artifactPreviewIndex = ref<number | null>(null);
function openArtifactDrawer(previewIndex: number | null = null) {
    if (!hasArtifacts.value) return;
    if (sandboxPanel && !props.embeddedMode) {
        if (previewIndex == null) {
            sandboxPanel.toggleArtifacts(messageIdForArtifacts.value);
        } else {
            sandboxPanel.open('artifacts', {
                messageId: messageIdForArtifacts.value,
                previewIndex,
            });
        }
        return;
    }
    artifactPreviewIndex.value = previewIndex;
    showArtifactDrawer.value = true;
}

const artifactRefContext = computed(() => {
    const messageId = messageIdForArtifacts.value;
    if (!props.sessionId || !messageId) return null;
    return { sessionId: props.sessionId, messageId };
});

// Shared replies must authorize files through the persisted message, just as
// AgentStreamDisplay does. The default embed plane still takes precedence.
const protectedFileAccess = computed<ProtectedFileAccessContext | undefined>(() => {
    const messageId = persistedAssistantId(props.session);
    if (!props.sessionId || !messageId) return undefined;
    return { mode: 'message', sessionId: props.sessionId, messageId };
});

const artifactRefLabels = computed(() => ({
    previewHint: t('agent.artifactDrawer.inlinePreviewHint'),
    missingHint: t('agent.artifactDrawer.inlineMissing'),
    deletedHint: t('agent.artifactDrawer.inlineDeleted'),
}));

const preview = (url: string) => {
    nextTick(() => {
        reviewUrl.value = url;
        reviewImg.value = true
    })
}

const closePreImg = () => {
    reviewImg.value = false
    reviewUrl.value = '';
}

const markdownRenderer = createChatMarkdownRenderer({
    codeRenderer: createMermaidCodeRenderer('mermaid-botmsg'),
    imageRenderer: ({ href, title, text }) => {
        // A sandbox-generated file shares the resource:// form with every other
        // protected image, so it is matched against this message's artifacts
        // first. Anything that does not belong to this reply falls through to
        // the ordinary protected-image path.
        const artifactHtml = renderArtifactReference({
            href,
            alt: text || '',
            artifacts: artifactList.value,
            labels: artifactRefLabels.value,
            context: artifactRefContext.value,
            streaming: !props.session?.is_completed,
        });
        if (artifactHtml !== null) return artifactHtml;
        return createSafeImage(href, text || '', title || '');
    },
    invalidImageHtml: () => `<p>${t('error.invalidImageLink')}</p>`,
    isValidImageUrl: (href) => isArtifactRefHref(href) || isValidImageURL(href),
});

installArtifactLinkRenderer(markdownRenderer, () => ({
    artifacts: artifactList.value,
    labels: artifactRefLabels.value,
    context: artifactRefContext.value,
    streaming: !props.session?.is_completed,
}));

// 计算属性：将 Markdown 文本转换为 tokens
const mentionedItems = computed(() => {
    return props.session?.mentioned_items || [];
});

// Smooth the streamed answer into a steady typewriter cadence (shared with the
// Agent path). Copy/toolbar still read the full content; only display is paced.
const answerText = computed(() => {
    const text = props.content || props.session?.content || '';
    return typeof text === 'string' ? text : '';
});
const { displayed: typedAnswer } = useTypewriter(
    () => answerText.value,
    () => Boolean(props.session?.is_completed),
);

// The backend completion event can arrive while the local typewriter still has
// buffered text to reveal. Treat the answer as visually complete only after the
// displayed text has caught up, so actions never appear beside a moving answer.
const answerFullyRendered = computed(() =>
    Boolean(props.session?.is_completed) && typedAnswer.value.length >= answerText.value.length
);
useProtectedImageRecovery(() => parentMd.value, () => protectedFileAccess.value,
    () => !props.session?.isAgentMode && !props.session?.persistence_error && answerFullyRendered.value);

watch(
    answerFullyRendered,
    (ready) => {
        if (!props.session?.isAgentMode) emit('render-complete-change', ready);
    },
    { immediate: true },
);

// 单次渲染整个 Markdown 内容（替代 token-by-token，修复 KaTeX 公式在 streaming 时闪烁消失的问题）
const renderedHTML = computed(() => {
    const text = typedAnswer.value;
    if (!text || typeof text !== 'string') return '';
    return renderChatMarkdown(text, {
        renderer: markdownRenderer,
        escapeMarkdown: safeMarkdownToHTML,
        sanitizeHtml: sanitizeMarkdownHTML,
        streaming: !props.session?.is_completed,
        knowledgeReferences: props.session?.knowledge_references,
    });
});

// 计算属性：判断是否有实际内容（非空且不只是空白）
const hasActualContent = computed(() => {
    const text = props.content || props.session?.content || '';
    return text && text.trim().length > 0;
});

// 获取实际内容
const getActualContent = () => {
    return (props.content || props.session?.content || '').trim();
};

// 复制回答内容
const handleCopyAnswer = async () => {
    const content = getActualContent();
    if (!content) {
        MessagePlugin.warning(t('chat.emptyContentWarning'));
        return;
    }

    await copyWithToast(content, 'common.copySuccess', 'common.copyFailed');
};

// 添加到知识库
const handleAddToKnowledge = () => {
    const content = getActualContent();
    if (!content) {
        MessagePlugin.warning(t('chat.emptyContentWarning'));
        return;
    }

    const question = (props.userQuery || '').trim();
    const manualContent = buildManualMarkdown(question, content);
    const manualTitle = formatManualTitle(question);
    uiStore.openManualEditor({
        mode: 'create',
        preferredKbIds: collectManualPreferredKbIds(props.session?.knowledge_references),
        title: manualTitle,
        content: manualContent,
        status: 'draft',
    });

    MessagePlugin.info(t('chat.editorOpened'));
};

const handleWikiClick = (event: MouseEvent) => {
    const link = event.target instanceof Element && event.target.closest('a.citation-wiki');
    if (!link) return;
    event.preventDefault();
    event.stopPropagation();
    if (props.embeddedMode) return;

    const slug = link.getAttribute('data-slug')?.trim();
    const kbId = wikiKnowledgeBaseId();
    if (!slug || !kbId) {
        MessagePlugin.warning(t('agentStream.citation.noKbForWiki'));
        return;
    }
    const location = pageLinkLocation({
        display_type: 'open_page', page: 'wiki', label: link.textContent || slug,
        knowledge_base_id: kbId, wiki_slug: slug,
    });
    if (location) window.open(router.resolve(location).href, '_blank', 'noopener,noreferrer');
};

function wikiKnowledgeBaseId(): string | undefined {
    // A later change to the composer selection must not retarget an old answer.
    // Use this message's sources and the outgoing request captured for this turn.
    const request = props.session.debugRequest;
    if (request && (!props.sessionId || request.sessionId !== props.sessionId)) return;
    const body = request?.method === 'POST' ? request.body : null;
    const { knowledge_base_ids: bases = [], tag_ids: tags = [], knowledge_ids: files = [],
        mentioned_items: mentions = [] } = body || {};
    if (!Array.isArray(bases) || !Array.isArray(tags) || !Array.isArray(files) || !Array.isArray(mentions)) return;

    const ids = new Set<string>();
    const addId = (id: unknown): boolean => {
        if (typeof id !== 'string' || !id.trim()) return false;
        ids.add(id.trim());
        return true;
    };
    for (const ref of props.session.knowledge_references || []) {
        if (ref.chunk_type !== 'web_search' && !addId(ref.knowledge_base_id)) return;
    }
    if (!bases.every(addId)) return;

    // File and tag scopes are independent of whole-library selections. Every
    // selected ID needs a mention of the same kind with a known owner.
    const pending = { file: new Set<unknown>(files), tag: new Set<unknown>(tags) };
    const items: unknown[] = [...mentions, ...(props.session.mentioned_items || [])];
    for (const item of items) {
        if (!item || typeof item !== 'object' || !('type' in item)) return;
        if (item.type === 'kb') {
            if (!('id' in item) || !addId(item.id)) return;
        } else if (item.type === 'file' || item.type === 'tag') {
            if (!('id' in item) || typeof item.id !== 'string' || !item.id.trim()) return;
            if (!('kb_id' in item) || !addId(item.kb_id)) return;
            pending[item.type].delete(item.id);
        }
    }
    if (pending.file.size || pending.tag.size || ids.size !== 1) return;
    return ids.values().next().value;
}

// 处理 markdown-content 中图片的点击事件
const handleMarkdownImageClick = (e: MouseEvent) => {
    const target = e.target;
    const artifactIndex = artifactIndexFromEventTarget(target);
    if (artifactIndex !== null) {
        e.preventDefault();
        e.stopPropagation();
        openArtifactDrawer(artifactIndex);
        return;
    }
    if (target instanceof Element && target.tagName === 'IMG') {
        const src = target.getAttribute('src');
        if (src) {
            e.preventDefault();
            e.stopPropagation();
            preview(src);
        }
    }
};

watch(renderedHTML, () => {
    nextTick(() => {
        rebindCitations();
    });
});

// 渲染 Mermaid 图表的函数
onUpdated(() => {
    nextTick(async () => {
        await hydrateProtectedFileImages(parentMd.value, protectedFileAccess.value);
        await hydrateArtifactImages(parentMd.value, artifactRefContext.value);
        refreshMarkdownEnhancements(parentMd.value);
        if (props.session?.is_completed) {
            await renderMermaidInContainer(parentMd.value);
        }
    });
});

onMounted(async () => {
    // 为 markdown-content 中的图片添加点击事件
    nextTick(async () => {
        if (parentMd.value) {
            parentMd.value.addEventListener('click', handleMarkdownImageClick, true);
        }
        rebindCitations();
        await hydrateProtectedFileImages(parentMd.value, protectedFileAccess.value);
        await hydrateArtifactImages(parentMd.value, artifactRefContext.value);
        await enhanceMarkdownContainer(parentMd.value);
    });
});

onBeforeUnmount(() => {
    if (parentMd.value) {
        parentMd.value.removeEventListener('click', handleMarkdownImageClick, true);
    }
});
</script>
<style lang="less" scoped>
@import '../../../components/css/chat-markdown.less';
@import '../../../components/css/chat-message-shared.less';
@import '../../../components/css/chat-citations.less';

.bot_msg {
    &.is-embedded {
        width: 100%;

        :deep(.agent-stream-display) {
            width: 100%;
        }
    }
}

.rag-answer-stack {
    display: flex;
    flex-direction: column;
    gap: 0;
}

// 内容包装器 - 与 Agent 模式的 answer 样式一致
.content-wrapper {
    padding: 2px 0;
}

.markdown-content {
    // Chat Markdown visual styles are centralized in chat-markdown.less.
    // Do not add element-level Markdown rules here; update the shared mixin.
    .chat-markdown-typography();
    .chat-citation-pills();
}

.mentioned_items {
    .chat-mentioned-items();
}

.mentioned_tag {
    .chat-mentioned-tag();
}

.fallback-icon-btn {
    color: var(--td-text-color-disabled) !important;
    border-color: var(--td-component-stroke) !important;

    &:hover {
        color: var(--td-text-color-placeholder) !important;
        border-color: var(--td-component-border) !important;
    }
}

@keyframes fadeInUp {
    from {
        opacity: 0;
        transform: translateY(8px);
    }

    to {
        opacity: 1;
        transform: translateY(0);
    }
}

.ai-markdown-img {
    max-width: 80%;
    max-height: 300px;
    width: auto;
    height: auto;
    border-radius: var(--app-radius-md);
    display: block;
    cursor: pointer;
    object-fit: contain;
    margin: 8px 0 8px 16px;
    border: 0.5px solid var(--td-component-stroke);
    transition: transform var(--app-motion-base) ease;

    &:hover {
        transform: scale(1.02);
    }
}

.bot_msg {
    // background: var(--td-bg-color-container);
    border-radius: var(--app-radius-xs);
    color: var(--td-text-color-primary);
    font-size: var(--app-text-xl);
    // padding: 10px 12px;
    margin-right: auto;
    width: 100%;
    min-width: 0;
    max-width: 100%;
    box-sizing: border-box;
}

.botanswer_laoding_gif {
    width: 24px;
    height: 18px;
    margin-left: 16px;
}

.img_loading {
    background: var(--td-bg-color-container-hover);
    height: 230px;
    width: 230px;
    color: var(--td-text-color-placeholder);
    display: flex;
    align-items: center;
    justify-content: center;
    flex-direction: column;
    font-size: var(--app-text-sm);
    gap: 4px;
    margin-left: 16px;
    border-radius: var(--app-radius-md);
}

:deep(.t-loading__gradient-conic) {
    background: conic-gradient(from 90deg at 50% 50%, #fff 0deg, #676767 360deg) !important;

}
</style>
