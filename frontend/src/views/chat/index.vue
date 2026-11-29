<template>
    <div class="chat" :class="{
        'is-embedded': embeddedMode,
        'has-references-panel': referencesDrawerVisible,
        'has-sandbox-panel': sandboxPanel.visible.value,
    }" :style="{
        '--sandbox-panel-width': `${sandboxPanel.width.value}px`,
        '--references-panel-width': `${referencesPanelWidth}px`,
    }">
        <div v-if="!embeddedMode" class="chat-topbar">
            <ChatHeader :session="currentSession" />
            <div v-if="!sandboxPanel.visible.value" class="sandbox-header-toggle">
                <t-tooltip placement="bottom">
                    <template #content>{{ t('chatHeader.toggleSandboxPanel') }}</template>
                    <button type="button" class="sandbox-header-toggle__btn"
                        :aria-label="t('chatHeader.toggleSandboxPanel')" @click="sandboxPanel.open()">
                        <svg viewBox="0 0 20 20" width="16" height="16" fill="none" xmlns="http://www.w3.org/2000/svg"
                            aria-hidden="true">
                            <rect x="1.5" y="1.5" width="17" height="17" rx="3" stroke="currentColor" stroke-width="1.2" />
                            <line x1="12.5" y1="1.5" x2="12.5" y2="18.5" stroke="currentColor" stroke-width="1.2" />
                            <line x1="16" y1="7.5" x2="16" y2="12.5" stroke="currentColor" stroke-width="1.2"
                                stroke-linecap="round" />
                        </svg>
                    </button>
                </t-tooltip>
            </div>
        </div>
        <ChildAgentTabBar v-if="!inheritedChildTabs && childTabs.tabs.value.length" :tabs="childTabs.tabs.value"
            :active-id="childTabs.activeId.value" :attention="promptDock.prompts.value.length > 0" @select="childTabs.select" @close="childTabs.close" />
        <div v-show="!childTabs.activeId.value" class="chat_thread" :style="{ '--chat-composer-height': `${composerHeight}px`, '--chat-scrollbar-gutter': `${scrollbarGutter}px` }">
            <div ref="scrollContainer" class="chat_scroll_box" @scroll="handleScroll">
                <div class="chat_scroll_content">
                    <div class="msg_list" :class="{ 'is-embedded': embeddedMode }">
                        <!-- 消息列表骨架屏 -->
                        <div v-if="historyLoading && messagesList.length === 0" class="msg-skeleton-list">
                            <div class="msg-skeleton msg-skeleton-user">
                                <t-skeleton animation="gradient"
                                    :row-col="[{ width: '45%', height: '36px', type: 'rect' }]" />
                            </div>
                            <div class="msg-skeleton msg-skeleton-bot">
                                <t-skeleton animation="gradient"
                                    :row-col="[{ width: '80%', height: '16px' }, { width: '100%', height: '16px' }, { width: '60%', height: '16px' }]" />
                            </div>
                            <div class="msg-skeleton msg-skeleton-user">
                                <t-skeleton animation="gradient"
                                    :row-col="[{ width: '35%', height: '36px', type: 'rect' }]" />
                            </div>
                            <div class="msg-skeleton msg-skeleton-bot">
                                <t-skeleton animation="gradient"
                                    :row-col="[{ width: '70%', height: '16px' }, { width: '90%', height: '16px' }]" />
                            </div>
                        </div>
                        <!-- 推荐问题卡片 - 仅在新会话（无消息）时展示 -->
                        <div v-if="!embeddedMode && currentSession && !isAutomationSession && messagesList.length === 0 && !loading"
                            class="suggested-questions-container"
                            :class="{ 'has-questions': suggestedQuestions.length > 0 || suggestedQuestionsLoading }">
                            <!-- 骨架屏占位 -->
                            <div v-if="suggestedQuestionsLoading && suggestedQuestions.length === 0"
                                class="suggested-questions-inner">
                                <div class="suggested-questions-title"><t-skeleton animation="gradient"
                                        :row-col="[{ width: '120px', height: '14px' }]" /></div>
                                <div class="suggested-questions-grid">
                                    <div v-for="n in 6" :key="'sq-skel-' + n"
                                        class="suggested-question-card sq-card-skeleton">
                                        <t-skeleton animation="gradient"
                                            :row-col="[{ width: '100%', height: '14px', type: 'rect' }]" />
                                    </div>
                                </div>
                            </div>
                            <transition v-else appear name="sq-fade">
                                <div v-if="suggestedQuestions.length > 0" class="suggested-questions-inner">
                                    <div class="suggested-questions-title-row">
                                        <p class="suggested-questions-caption">
                                            <span class="suggested-questions-title">{{ t('chat.suggestedQuestions')
                                                }}</span>
                                            <button type="button" class="suggested-questions-refresh"
                                                :disabled="suggestedQuestionsLoading"
                                                :title="t('chat.refreshSuggestedQuestions')"
                                                :aria-label="t('chat.refreshSuggestedQuestions')"
                                                @click="fetchSuggestedQuestionsIfNeeded">
                                                <t-icon :name="suggestedQuestionsLoading ? 'loading' : 'refresh'"
                                                    :class="{ 'sq-refresh-spin': suggestedQuestionsLoading }" />
                                            </button>
                                        </p>
                                    </div>
                                    <div class="suggested-questions-grid">
                                        <div v-for="(item, index) in suggestedQuestions" :key="item.question"
                                            class="suggested-question-card"
                                            @click="handleSuggestedQuestionClick(item)">
                                            <span class="suggested-question-text">{{ item.question }}</span>
                                            <span v-if="item.source === 'faq'"
                                                class="suggested-question-badge faq">FAQ</span>
                                        </div>
                                    </div>
                                </div>
                            </transition>
                        </div>
                        <!--
                      关键：必须用 session.id 作为 key，不能用 v-for 的索引。
                      向上滚动加载历史时会插入一批消息（push/unshift）到列表，
                      若用索引作 key 会让所有已渲染消息的 key 漂移，触发整个列表的销毁重建
                      （botmsg / AgentStreamDisplay 全部重新挂载、markdown 重新渲染），
                      这是历史加载时白屏 + layout shift 蔓延到 session 列表的根因。
                      仅对极少数尚未拿到 id 的本地占位消息 fallback 到 role+created_at+index。
                    -->
                        <div v-for="(session, index) in messagesList"
                            :key="session.id || `${session.role}-${session.created_at}-${index}`" class="msg-item-wrapper"
                            :class="{ 'is-steer-prefix': session.steerForked, 'is-empty-segment': session.role === 'assistant' && !shouldRenderAssistantMessage(session) }">
                            <MessageTimestamp v-if="shouldShowConversationTimestamp(messagesList, index)"
                                :value="session.created_at" />

                            <div v-if="session.role == 'user'" class="message-row"
                                :data-message-id="session.id || undefined">
                                <usermsg :content="session.content" :mentioned_items="session.mentioned_items"
                                    :images="session.images" :attachments="session.attachments" :embeddedMode="embeddedMode"
                                    :session-id="session_id"
                                    :message-id="session.id"
                                    :created-at="session.created_at"
                                    :can-fork="!embeddedMode && forkAffordanceOf(session.id).canFork"
                                    :can-rewind="canRewindMessage(session.id)"
                                    :steer-failed="Boolean(session._steerFailed)"
                                    @retry-steer="handleRetrySteer(session.steer_id)"
                                    @remove-steer="handleRemoveSteer(session.steer_id)"
                                    @fork="handleFork"
                                    @rewind="handleRewind">
                                </usermsg>
                            </div>
                            <div v-if="session.role == 'assistant' && shouldRenderAssistantMessage(session)"
                                class="message-row"
                                :data-message-id="session.id || undefined">
                                <botmsg :content="session.content" :session="session" :session-id="session_id"
                                    :user-query="getUserQuery(index)" @scroll-bottom="scrollToBottom"
                                    :isFirstEnter="isFirstEnter" :embeddedMode="embeddedMode"
                                    :follow-up-loading="Boolean(session.suggestionLoading && !session.suggestionSet?.questions?.length)"
                                    :can-fork="!embeddedMode && forkAffordanceOf(session.id).canFork"
                                    :can-rewind="canRewindMessage(session.id)"
                                    :can-ask-assistant="!embeddedMode"
                                    @fork="handleFork"
                                    @rewind="handleRewind"
                                    @ask-assistant="handleAskAssistant"
                                    @render-complete-change="(ready) => handleAnswerRenderComplete(session, ready)">
                                </botmsg>
                                <FollowUpSuggestions v-if="!isAutomationSession && session.answerFullyRendered && !session.steerForked && !session.suggestionsDismissed"
                                    :suggestion-set="session.suggestionSet"
                                    :loading="session.suggestionLoading"
                                    :allow-regenerate="session.suggestionSet?.allow_regenerate"
                                    @select="(item) => handleFollowUpSelect(session, item)"
                                    @regenerate="loadFollowUpSuggestions(session, true, true)"
                                    @impression="(set) => recordSuggestionEvent(session, set, 'impression')"
                                    @dismiss="(set) => dismissSuggestions(session, set)" />
                            </div>
                        </div>
                        <div v-if="showGlobalTypingIndicator" class="chat-global-wait" role="status"
                            :aria-label="t('chat.thinkingAlt')">
                            <span class="chat-global-wait__spinner" aria-hidden="true"></span>
                        </div>
                    </div>
                </div>
            </div>
            <div ref="composerElement" class="chat_composer">
                <div v-if="composerApprovals.length" class="host-approval-pop">
                    <HostApprovalCard v-for="approval in composerApprovals" :key="approval.pending_id"
                        :pending-id="approval.pending_id"
                        :host="approval.host || { reason: approval.kind === 'host_command' ? 'delete' : '' }"
                        :timeout-seconds="approval.timeout_seconds"
                        :requested-at="approval.requested_at"
                        :resolved="approval.resolved"
                        :approved="approval.approved"
                        :resolve-reason="approval.resolve_reason"
                        :resolve-scope="approval.resolve_scope" />
                </div>
                <div class="input-container" :class="{ 'is-embedded': embeddedMode }">
                    <transition name="scroll-btn-fade">
                        <div v-show="userHasScrolledUp" class="scroll-to-bottom-btn" @click="onClickScrollToBottom">
                            <t-icon name="chevron-down" size="18px" />
                        </div>
                    </transition>
                    <PendingPromptDock :embedded-mode="embeddedMode" />
                    <div v-if="isAutomationSession" class="automation-session-notice" role="note">
                        <t-icon name="time" size="14px" />
                        <span>{{ t('automation.conversationNotice') }}</span>
                    </div>
                    <div v-if="sessionLoadFailed && !embeddedMode" class="quick-chat-scope-notice" role="status">
                        {{ t('chat.sessionLoadFailed') }}
                        <button type="button" :disabled="retryingSessionLoad" @click="retrySessionEntry">{{ t('common.retry') }}</button>
                    </div>
                    <div v-if="quickChatEntry?.error" class="quick-chat-scope-notice" role="status">
                        {{ t(quickChatEntry.error) }}
                        <button type="button" :disabled="quickChatEntry.checking" @click="retryQuickChatScope">{{ t('common.retry') }}</button>
                    </div>
                    <div v-if="agentEntry?.error" class="quick-chat-scope-notice" role="status">
                        {{ t(agentEntry.error) }}
                        <button type="button" :disabled="agentEntry.checking" @click="retryAgentEntry">{{ t('common.retry') }}</button>
                    </div>
                    <InputField v-if="!isAutomationSession && (embeddedMode || currentSession) && (!agentEntry || agentEntry.agent)" ref="inputFieldRef" :auto-focus="focusComposerOnMount" compact
                        @send-msg="(query, modelId, mentionedItems, imageFiles, attachmentFiles, options) => sendMsg(query, modelId, mentionedItems, imageFiles, attachmentFiles, options)"
                        @steer-msg="(query, mentionedItems, delivery) => handleSteerMsg(query, mentionedItems, delivery)"
                        @promote-steer="handlePromoteSteer"
                        @remove-steer="handleRemoveSteer"
                        @retry-steer="handleRetrySteer"
                        @stop-generation="handleStopGeneration"
                        @stop-confirmed="handleStopConfirmed"
                        @stop-failed="handleStopFailed" :isReplying="isReplying" :composer-locked="composerLocked" :sessionId="session_id"
                        :assistantMessageId="currentAssistantMessageId" :embeddedMode="embeddedMode"
                        :initial-quick-chat="Boolean(quickChatEntry)"
                        :initial-knowledge-base="quickChatEntry?.knowledgeBase"
                        :initial-agent-selection="Boolean(agentEntry)" :entry-agent="agentEntry?.agent"
                        :before-send="agentEntry ? validateAgentBeforeSend : quickChatEntry ? validateQuickChatBeforeSend : undefined"
                        :model-id="modelId" :default-model-id="defaultModelId"
                        @update:model-id="(id) => emit('update:modelId', id)"
                        :queuedSteers="steerQueue.filter(item => item.delivery === 'after')" :canSteer="isAgentStreamSession()">
                        <template v-if="$slots['composer-chips']" #chips>
                            <slot name="composer-chips" />
                        </template>
                        <template v-if="backgroundItems.length" #background-work>
                            <BackgroundWorkChip :items="backgroundItems" :cancel-work="onCancelWork" @view="openWorkOutput" />
                        </template>
                        <template v-if="$slots['composer-controls']" #controls><slot name="composer-controls" /></template>
                    </InputField>
                </div>
            </div>
            <div v-if="!embeddedMode" class="chat_overlays">
                <BrowserTaskPreview v-if="session_id" :key="session_id" :session-id="session_id" />
                <ChatQuestionMinimap :scroll-container="scrollContainer" :messages="messagesList"
                    @jump="jumpToQuestion" />
            </div>
        </div>
        <div v-for="tab in childTabs.tabs.value" :key="tab.id" v-show="childTabs.activeId.value === tab.id" class="chat-child-detail" role="tabpanel" :aria-label="tab.task.displayName">
            <ChildAgentStream :key="tab.task.sessionId + ':' + tab.task.runId" :task="tab.task" :active="childTabs.activeId.value === tab.id" />
        </div>
    </div>
    <KnowledgeBaseEditorModal v-if="!embeddedMode" :visible="uiStore.showKBEditorModal" :mode="uiStore.kbEditorMode"
        :kb-id="uiStore.currentKBId || undefined" :initial-type="uiStore.kbEditorType"
        @update:visible="(val) => val ? null : uiStore.closeKBEditor()" @success="handleKBEditorSuccess" />
    <ChatReferencesDrawer />
    <ChatAttachmentPreviewDrawer />
    <SandboxSidePanel v-if="!embeddedMode" :session-id="session_id"
        :agent-id="useSettingsStoreInstance.selectedAgentId"
        :agent-source-tenant-id="useSettingsStoreInstance.selectedAgentSourceTenantId"
        :shifted="referencesDrawerVisible"
        :shift-width="referencesPanelWidth"
        :artifacts="sessionArtifacts" :artifacts-collecting="sessionArtifactsCollecting"
        @artifact-deleted="handleArtifactDeleted" />
    <t-dialog v-model:visible="workOutputVisible" :header="viewingWorkTitle" :footer="false" width="720px">
        <BackgroundWorkResults v-if="workOutputVisible && viewingWorkId && session_id" :session-id="String(session_id)"
            :work-id="viewingWorkId" />
    </t-dialog>
</template>
<script setup>
import ChildAgentTabBar from './components/ChildAgentTabBar.vue';
import ChildAgentStream from './components/ChildAgentStream.vue';
import { createChildAgentTabs, childAgentTabsKey, childAgentTaskLookupKey, findChildAgentTask } from '@/composables/useChildAgentTabs';
import { makeSteerClientId } from '@/utils/steerId';
import { inject, ref, onMounted, onBeforeMount, onUnmounted, nextTick, watch, reactive, computed, provide } from 'vue';
import { useRoute, useRouter, onBeforeRouteLeave, onBeforeRouteUpdate } from 'vue-router';
import InputField from '../../components/Input-field.vue';
import HostApprovalCard from './components/HostApprovalCard.vue';
import {
    clearComposerApproval,
    isHostApprovalEvent,
    pendingComposerApprovals,
} from './components/hostApproval';
import botmsg from './components/botmsg.vue';
import usermsg from './components/usermsg.vue';
import { getMessageList, getSession, forkSession, rewindSession } from "@/api/chat/index";
import { resolveForkAffordance } from './forkPoint';
import { rewindSkipMessage } from './rewindNotice';
import { rewindPrefillText, rewindBlockedByOutgoingWork, canReplaceRewindTranscript, shouldApplyRewindLocally, rewindHistoryHasMore, keepMessagesThroughRewindPoint, rewindableMessageIds, rewindHttpConflictCode, rewindConflictI18nKey } from './rewindView';
import { getSuggestedQuestions } from "@/api/agent/index";
import { questionOriginFromSuggestion } from '@/utils/questionOrigin';
import { deleteTemporaryAttachment, uploadTemporaryAttachment } from '@/api/chat/temporary-attachments';
import { useStream } from '../../api/chat/streame'
import { listSteerSession, promoteSteerSession, removeSteerSession, steerSession } from '@/api/chat/steer';
import { persistedAssistantId, previewSteerMessage, discardSteerPreview, reconcileSteerMessageId } from '@/utils/steerStreamFork';
import { resumeSuspendedRunKey } from '@/utils/suspendedRun';
import { useMenuStore } from '@/stores/menu';
import { useSettingsStore } from '@/stores/settings';
import { useAgentQuickUse } from '@/composables/useAgentQuickUse';
import { agentChatRoute } from '@/utils/agentQuickUse';
import { isAgentStreamAgentId } from '@/utils/agent-mode';
import { cloneSettings } from '@/stores/settingsStorage';
import { batchQueryKnowledge, getKnowledgeBaseById, listKnowledgeTags } from '@/api/knowledge-base';
import { isKbModelReady, useChatResourcesStore } from '@/stores/chatResources';
import { useAuthStore } from '@/stores/auth';
import { BUILTIN_QUICK_ANSWER_ID } from '@/api/agent';
import { knowledgeBaseQuickChatContext } from '@/composables/useKnowledgeBaseQuickChat';
import { useBrowserConnectionStore } from '@/stores/browserConnection';
import { MessagePlugin } from 'tdesign-vue-next';
import { useI18n } from 'vue-i18n';
import { useUIStore } from '@/stores/ui';
import KnowledgeBaseEditorModal from '@/views/knowledge/KnowledgeBaseEditorModal.vue';
import { useKnowledgeBaseCreationNavigation } from '@/hooks/useKnowledgeBaseCreationNavigation';
import { useChatStreamHandler, isAwaitingInput, isPromptCard } from '@/composables/useChatStreamHandler';
import { useChatScrollFollow } from '@/composables/useChatScrollFollow';
import { clearCitationChunkCache } from '@/utils/citationChunkCache';
import ChatReferencesDrawer from '@/components/ChatReferencesDrawer.vue';
import ChatAttachmentPreviewDrawer from '@/components/ChatAttachmentPreviewDrawer.vue';
import FollowUpSuggestions from '@/components/chat/FollowUpSuggestions.vue';
import MessageTimestamp from '@/components/chat/MessageTimestamp.vue';
import ChatQuestionMinimap from '@/components/chat/ChatQuestionMinimap.vue';
import { shouldShowConversationTimestamp } from '@/utils/messageTimestamp';
import { historyHasMoreAfterAttempt } from '@/utils/historyPagination';
import ChatHeader from '@/components/ChatHeader.vue';
import {
    notifySessionMutation,
    SESSION_MUTATION_EVENT,
} from '@/components/sessionMutations';
import {
    ensureMessageSuggestions,
    getMessageSuggestions,
    recordMessageSuggestionEvent,
} from '@/api/message-suggestion';
import { provideChatReferencesDrawer } from '@/composables/useChatReferencesDrawer';
import { provideChatAttachmentPreviewDrawer } from '@/composables/useChatAttachmentPreviewDrawer';
import { useSessionActivityStore } from '@/stores/sessionActivity';
import { useAssistantStore } from '@/stores/assistant';
import { useAssistantPageContext } from '@/composables/useAssistantPageContext';
import { respondToPageAction } from '@/utils/pageActionResponder';
import { provideChatSandboxPanel } from '@/composables/useChatSandboxPanel';
import SandboxSidePanel from '@/components/chat/SandboxSidePanel.vue';
import BrowserTaskPreview from './components/BrowserTaskPreview.vue';
import PendingPromptDock from './components/PendingPromptDock.vue';
import BackgroundWorkChip from './components/BackgroundWorkChip.vue';
import BackgroundWorkResults from './components/BackgroundWorkResults.vue';
import { cancelBackgroundWork, listBackgroundWork } from '@/api/chat/background-work';
import { createBackgroundWorkPoller, mergeBackgroundWork } from '@/utils/backgroundWork';
import { providePromptDock } from '@/composables/usePromptDock';
import { collectSessionArtifacts, markSessionArtifactDeleted } from '@/utils/sessionArtifacts';
import { isCollectingSkillArtifacts } from '@/utils/skillArtifacts';
const inheritedChildTabs = inject(childAgentTabsKey, null);
const childTabs = inheritedChildTabs || createChildAgentTabs();
provide(childAgentTabsKey, childTabs);
const referencesDrawer = provideChatReferencesDrawer();
provideChatAttachmentPreviewDrawer();
const sandboxPanel = provideChatSandboxPanel();
const { visible: referencesDrawerVisible, panelWidth: referencesPanelWidth } = referencesDrawer;

const props = defineProps({
    session_id: { type: String, default: '' },
    agentId: { type: String, default: '' },
    embeddedMode: { type: Boolean, default: false },
    // Embedded only: sent once on mount, instead of the menu store's firstQuery
    // that belongs to the main chat.
    initialQuery: { type: String, default: '' },
    // Embedded only: returns { knowledgeBaseIds, pageContext } for each send,
    // read at send time so the host can follow the page the user is on.
    hostScope: { type: Function, default: null },
    // Embedded only: the host's model choice (v-model:model-id), '' to
    // follow defaultModelId.
    modelId: { type: String, default: '' },
    defaultModelId: { type: String, default: '' },
});
const emit = defineEmits(['update:modelId']);

const usemenuStore = useMenuStore();
const useSettingsStoreInstance = useSettingsStore();

// Whether the active chat session is using the Agent pipeline (not quick-answer).
const isAgentStreamSession = () => {
    if (props.embeddedMode) {
        return !!(props.agentId && props.agentId !== 'builtin-quick-answer');
    }
    return useSettingsStoreInstance.isAgentStreamMode;
};

const uiStore = useUIStore();
const { navigateToKnowledgeBaseList } = useKnowledgeBaseCreationNavigation();
const { t } = useI18n();
const { onChunk, error, isStreaming, startStream, stopStream, lastStreamRequest } = useStream();
/** Snapshot of the in-flight HTTP request for attaching to the next assistant message. */
const pendingStreamDebug = ref(null);

const buildStreamDebugPayload = () => {
    const meta = lastStreamRequest.value;
    if (!meta) return null;
    return {
        requestId: meta.requestId,
        url: meta.url,
        method: meta.method,
        body: meta.body,
        sentAt: meta.sentAt,
        sessionId: session_id.value,
    };
};

const attachStreamDebugToMessage = (message) => {
    if (!message) return;
    const payload = pendingStreamDebug.value || buildStreamDebugPayload();
    if (!payload) return;
    if (payload.requestId && !message.request_id) {
        message.request_id = payload.requestId;
    }
    message.debugRequest = payload;
};
const route = useRoute();
const router = useRouter();
const session_id = ref(props.session_id || route.params.chatid);
const firstQuery = computed(() => usemenuStore.firstChatDrafts.get(session_id.value)?.query || '');
// Capture before the initial send consumes firstQuery; the child focuses after mounting.
const focusComposerOnMount = Boolean(props.embeddedMode ? props.initialQuery : firstQuery.value);
const sessionLoadFailed = ref(false);
const retryingSessionLoad = ref(false);
const authStore = useAuthStore();
const quickChatContext = () => knowledgeBaseQuickChatContext(authStore.user?.id, authStore.effectiveTenantId);
const quickChatEntry = ref(null);
const agentEntry = ref(null);
const checkAgentEntry = useAgentQuickUse();
const chatResources = useChatResourcesStore();
let initialSessionLoad;
watch(session_id, () => childTabs.reset(), { flush: 'sync' });
const currentSession = ref(null);
// A session ID can be revisited while requests from its previous visit are still pending.
let chatLoadVersion = 0;
const isAutomationSession = computed(() => currentSession.value?.kind === 'automation');
const backgroundItems = ref([]);
const viewingWorkId = ref('');
const workOutputVisible = ref(false);
const viewingWorkTitle = computed(() => {
    const item = backgroundItems.value.find((row) => row.work_id === viewingWorkId.value);
    return item?.title || viewingWorkId.value || '';
});

function replaceBackgroundItems(incoming) {
    const merged = mergeBackgroundWork(backgroundItems.value, incoming);
    const ids = new Set(incoming.map((item) => item.work_id));
    const next = merged.filter((item) => ids.has(item.work_id));
    if (
        next.length === backgroundItems.value.length
        && next.every((item, index) => item === backgroundItems.value[index])
    ) {
        return;
    }
    backgroundItems.value = next;
}

const backgroundPoller = createBackgroundWorkPoller({
    sessionId: () => String(session_id.value || ''),
    list: (id, signal) => listBackgroundWork(id, signal),
    onUpdate: replaceBackgroundItems,
});

function startBackgroundWork() {
    if (!session_id.value) {
        backgroundItems.value = [];
        return;
    }
    backgroundPoller.start();
}

async function refreshBackgroundWork() {
    if (!session_id.value) return;
    await backgroundPoller.refresh();
}

function openWorkOutput(workId) {
    viewingWorkId.value = workId;
    workOutputVisible.value = true;
}

async function onCancelWork(workId) {
    const id = String(session_id.value || '');
    if (!id || !workId) return;
    try {
        await cancelBackgroundWork(id, workId);
    } catch {
        // Refresh anyway so a rejected stop can leave the row running.
    }
    try {
        if (String(session_id.value || '') === id) await refreshBackgroundWork();
    } catch {
        // Keep the last chip. A non-empty list is still on the 5s poller.
    }
}

watch(session_id, (id) => {
    backgroundPoller.stop();
    backgroundItems.value = [];
    viewingWorkId.value = '';
    workOutputVisible.value = false;
    if (id) backgroundPoller.start();
});

async function refreshQuickChatScope(entry) {
    if (entry.checking) return false;
    const version = chatLoadVersion;
    const context = quickChatContext();
    const isCurrent = () => quickChatEntry.value === entry && version === chatLoadVersion && context === quickChatContext();
    entry.checking = true;
    try {
        const [knowledgeBase, agents] = await Promise.allSettled([
            getKnowledgeBaseById(entry.id),
            chatResources.ensureAgents(true),
        ]);
        if (!isCurrent()) return false;
        const kb = knowledgeBase.status === 'fulfilled' ? knowledgeBase.value?.data : null;
        entry.knowledgeBase = kb?.id === entry.id && isKbModelReady(kb) ? kb : null;
        if (knowledgeBase.status === 'rejected') {
            const status = knowledgeBase.reason?.status;
            entry.error = status === 403 || status === 404 ? 'knowledgeList.quickChat.unavailable' : 'knowledgeList.quickChat.retry';
        } else if (!entry.knowledgeBase) {
            entry.error = 'knowledgeList.quickChat.unavailable';
        } else if (agents.status === 'rejected') {
            entry.error = 'knowledgeList.quickChat.retry';
        } else if (chatResources.disabledOwnAgentIds.includes(BUILTIN_QUICK_ANSWER_ID)) {
            entry.error = 'knowledgeList.quickChat.agentDisabled';
        } else {
            entry.error = '';
        }
        return !entry.error;
    } finally {
        entry.checking = false;
    }
}

async function retryQuickChatScope() {
    const entry = quickChatEntry.value;
    if (entry && await refreshQuickChatScope(entry)) {
        applyQuickChatEntry(entry.id);
    }
}

function quickChatHasSelectedScope(entry) {
    if (chatResources.disabledOwnAgentIds.includes(BUILTIN_QUICK_ANSWER_ID)) {
        entry.error = 'knowledgeList.quickChat.agentDisabled';
        return false;
    }
    const selected = useSettingsStoreInstance.getSelectedKnowledgeBases();
    if (selected.length !== 1 || selected[0] !== entry.id ||
        useSettingsStoreInstance.selectedAgentId !== BUILTIN_QUICK_ANSWER_ID ||
        useSettingsStoreInstance.selectedAgentSourceTenantId || useSettingsStoreInstance.isAgentStreamMode) {
        entry.error ||= 'knowledgeList.quickChat.sourceRequired';
        return false;
    }
    return Boolean(entry.knowledgeBase && !entry.error);
}

async function quickChatTagsBelongToKnowledgeBase(kbId, tags) {
    if (tags.some(tag => tag.kbId !== kbId)) return false;
    const remaining = new Set(tags.map(tag => tag.id));
    const pageSize = 50;
    for (let page = 1; remaining.size; page++) {
        const response = await listKnowledgeTags(kbId, { page, page_size: pageSize });
        const result = response?.data;
        if (!Array.isArray(result?.data)) return false;
        for (const tag of result.data) remaining.delete(tag.id);
        if (!result.data.length || page * pageSize >= result.total) break;
    }
    return remaining.size === 0;
}

async function validateQuickChatBeforeSend() {
    const entry = quickChatEntry.value;
    if (!entry) return true;
    if (!await refreshQuickChatScope(entry) || !quickChatHasSelectedScope(entry)) return false;
    const settings = useSettingsStoreInstance.settings;
    const files = [...(settings.selectedFiles || [])];
    const tags = [...(settings.selectedTags || [])];
    const version = chatLoadVersion;
    const context = quickChatContext();
    const isCurrent = () => quickChatEntry.value === entry && version === chatLoadVersion && context === quickChatContext();
    entry.checking = true;
    try {
        const [fileChecks, tagsBelong] = await Promise.all([
            Promise.all(Array.from({ length: Math.ceil(files.length / 40) }, async (_, index) => {
                const ids = files.slice(index * 40, (index + 1) * 40);
                const query = new URLSearchParams();
                ids.forEach(id => query.append('ids', id));
                const response = await batchQueryKnowledge(query.toString(), entry.id);
                const allowed = new Set((response?.data || []).filter(file => file.knowledge_base_id === entry.id).map(file => file.id));
                return ids.every(id => allowed.has(id));
            })),
            quickChatTagsBelongToKnowledgeBase(entry.id, tags),
        ]);
        if (!isCurrent()) return false;
        if (fileChecks.includes(false) || !tagsBelong) {
            entry.error = 'knowledgeList.quickChat.referenceOutsideScope';
            return false;
        }
        const current = useSettingsStoreInstance.settings;
        return JSON.stringify(current.selectedFiles || []) === JSON.stringify(files) &&
            JSON.stringify(current.selectedTags || []) === JSON.stringify(tags) &&
            quickChatHasSelectedScope(entry);
    } catch {
        if (isCurrent()) entry.error = 'knowledgeList.quickChat.retry';
        return false;
    } finally {
        entry.checking = false;
    }
}

function applyQuickChatEntry(kbId) {
    useSettingsStoreInstance.hydrateSessionInputState({
        agent_id: BUILTIN_QUICK_ANSWER_ID,
        agent_enabled: false,
        model_id: '',
        knowledge_base_ids: kbId ? [kbId] : [],
        web_search_enabled: false,
    });
}

function agentSelectionMatches(entry) {
    return useSettingsStoreInstance.selectedAgentId === entry.id &&
        useSettingsStoreInstance.selectedAgentSourceTenantId === entry.sourceTenantId;
}

function applyAgentEntry(entry) {
    useSettingsStoreInstance.snapshotAsDefaultsIfNeeded();
    useSettingsStoreInstance.selectAgent(entry.id, entry.sourceTenantId);
    syncEntryAgentMode(entry.agent);
}

function syncEntryAgentMode(agent) {
    const mode = isAgentStreamAgentId(agent.id, agent.config?.agent_mode === 'smart-reasoning');
    if (mode !== useSettingsStoreInstance.isAgentStreamMode) useSettingsStoreInstance.toggleAgent(mode);
}

async function refreshAgentEntry(entry) {
    if (entry.checking) return false;
    const version = chatLoadVersion;
    const context = quickChatContext();
    const isCurrent = () => entry === agentEntry.value && version === chatLoadVersion && context === quickChatContext();
    entry.checking = true;
    try {
        const result = await checkAgentEntry(entry);
        if (!isCurrent()) return false;
        entry.error = result.problem ? `agent.quickUse.${result.problem}` : '';
        if (!result.agent) return false;
        entry.agent = result.agent;
        return true;
    } catch {
        if (isCurrent()) entry.error = 'agent.quickUse.retry';
        return false;
    } finally {
        entry.checking = false;
    }
}

async function retryAgentEntry() {
    const entry = agentEntry.value;
    if (entry && await refreshAgentEntry(entry) && entry === agentEntry.value) {
        if (!agentSelectionMatches(entry)) applyAgentEntry(entry);
        else syncEntryAgentMode(entry.agent);
    }
}

async function validateAgentBeforeSend() {
    const entry = agentEntry.value;
    if (!entry) return true;
    if (!await refreshAgentEntry(entry) || entry !== agentEntry.value) return false;
    if (!agentSelectionMatches(entry)) {
        entry.error = 'agent.quickUse.retry';
        return false;
    }
    syncEntryAgentMode(entry.agent);
    return true;
}

// Restore the last submitted request, or the server-persisted initial scope
// of an empty quick chat. Embedded views manage their own scope.
const loadSessionAndHydrate = async (sid) => {
    if (!sid || props.embeddedMode) return;
    const context = quickChatContext();
    const draft = usemenuStore.firstChatDrafts.get(sid);
    const version = chatLoadVersion;
    try {
        const sessionRes = await getSession(sid);
        const isCurrent = () => version === chatLoadVersion && sid === session_id.value && context === quickChatContext();
        if (!isCurrent()) return;
        if (!sessionRes?.data) {
            sessionLoadFailed.value = true;
            return;
        }
        sessionLoadFailed.value = false;
        const lastState = sessionRes.data.last_request_state;
        const kbId = sessionRes.data.initial_knowledge_base_id;
        const routeIdentity = route.params?.chatid === sid ? agentChatRoute(route.query) : null;
        const initialAgent = sessionRes.data.initial_agent;
        const identity = initialAgent ? {
            id: initialAgent.agent_id,
            sourceTenantId: initialAgent.agent_source_tenant_id ? String(initialAgent.agent_source_tenant_id) : null,
        } : routeIdentity;
        const isInitialQuickChat = kbId && !lastState;
        const needsQuickChatEntry = isInitialQuickChat && !quickChatEntry.value;
        if (needsQuickChatEntry) {
            quickChatEntry.value = { id: kbId, knowledgeBase: null, error: '', checking: false };
            await refreshQuickChatScope(quickChatEntry.value);
            if (!isCurrent()) return;
            applyQuickChatEntry(quickChatEntry.value.knowledgeBase ? kbId : null);
        } else if (!isInitialQuickChat) {
            quickChatEntry.value = null;
            if (!lastState && identity && !draft) {
                const entry = { ...identity, agent: null, error: '', checking: false };
                agentEntry.value = entry;
                const activeEntry = agentEntry.value;
                const selectable = await refreshAgentEntry(activeEntry);
                if (!isCurrent()) return;
                if (selectable) applyAgentEntry(activeEntry);
            } else if (!lastState && draft) {
                useSettingsStoreInstance.snapshotAsDefaultsIfNeeded();
                useSettingsStoreInstance.settings = cloneSettings(draft.settings);
            } else {
                useSettingsStoreInstance.hydrateSessionInputState(lastState);
                if (lastState && lastState.agent_source_tenant_id === undefined &&
                    routeIdentity && lastState.agent_id === routeIdentity.id) {
                    useSettingsStoreInstance.settings.selectedAgentSourceTenantId = routeIdentity.sourceTenantId;
                }
            }
        }
        currentSession.value = sessionRes.data;
        if (!historyLoading.value) debouncedFetchSuggestions();
        if (needsQuickChatEntry || agentEntry.value) {
            void nextTick(() => {
                if (isCurrent()) inputFieldRef.value?.focusInput?.();
            });
        }
    } catch (error) {
        if (version !== chatLoadVersion || sid !== session_id.value || context !== quickChatContext()) return;
        sessionLoadFailed.value = true;
        console.error('Failed to load session data:', error);
    }
};
const inputFieldRef = ref();
const created_at = ref('');
const limit = ref(20);
const messagesList = reactive([]);
provide(childAgentTaskLookupKey, task => findChildAgentTask(messagesList, task));
const promptDock = providePromptDock(messagesList);
watch(promptDock.focusRequest, () => childTabs.select(''), { flush: 'sync' });
watch(promptDock.prompts, prompts => { childTabs.attention.value = prompts.length > 0; }, { immediate: true });

// The answer the user asked the assistant about, until they leave the session.
const assistant = useAssistantStore();
const askedMessage = ref({ sessionId: '', messageId: '' });
useAssistantPageContext(() => {
    const asked = askedMessage.value;
    if (props.embeddedMode || !asked.messageId || asked.sessionId !== props.session_id) return null;
    return { page: 'chat', chatSessionId: asked.sessionId, messageId: asked.messageId };
});
function handleAskAssistant(messageId) {
    askedMessage.value = { sessionId: props.session_id, messageId };
    assistant.restorePageContext();
    assistant.open();
}

const backgroundWorkStamp = computed(() => messagesList.map((message) => {
    const work = message?.background_work;
    if (!work || typeof work !== 'object') return '';
    return Object.entries(work).map(([id, row]) => `${id}:${row?.state || ''}`).join(',');
}).join('|'));
watch(backgroundWorkStamp, (stamp, previous) => {
    if (!stamp || stamp === previous) return;
    refreshBackgroundWork().catch(() => {});
});

function forkAffordanceOf(messageId) {
    if (isAutomationSession.value || !messageId) return { canFork: false }
    return resolveForkAffordance(messagesList, messageId)
}

// One pass over the transcript per render instead of two per rendered row:
// the template asks this for every message and re-asks on every streamed token.
const rewindableIds = computed(() => rewindableMessageIds(messagesList, {
    embeddedMode: props.embeddedMode,
    outgoingWork: outgoingWorkBlocksRewind.value,
}))

function canRewindMessage(messageId) {
    return !isAutomationSession.value && Boolean(messageId) && rewindableIds.value.has(String(messageId))
}

const FORK_PREFILL_KEY = 'weknora:fork-prefill'
let forkInFlight = false
const rewindInFlight = ref(false)
const rewindLockSessionId = ref('')
const composerApprovals = computed(() =>
    pendingComposerApprovals.value.filter((item) => item && !item.resolved && isHostApprovalEvent(item))
)

const composerLocked = computed(() =>
    isAutomationSession.value || (rewindInFlight.value && String(session_id.value || '') === rewindLockSessionId.value)
)

function stashForkLanding(sessionId, text) {
    const payload = JSON.stringify({ sessionId, text })
    try {
        sessionStorage.setItem(FORK_PREFILL_KEY, payload)
    } catch {
        // sessionStorage can throw in private mode; landing still navigates.
    }
}

function readForkLanding() {
    try {
        const raw = sessionStorage.getItem(FORK_PREFILL_KEY)
        if (!raw) return null
        const parsed = JSON.parse(raw)
        if (!parsed || typeof parsed !== 'object') return null
        return {
            sessionId: String(parsed.sessionId || ''),
            text: String(parsed.text || ''),
        }
    } catch {
        return null
    }
}

function clearForkLanding() {
    try {
        sessionStorage.removeItem(FORK_PREFILL_KEY)
    } catch {
        // ignore
    }
}

function applyForkLanding() {
    const landed = readForkLanding()
    if (!landed || landed.sessionId !== String(session_id.value || '')) {
        return false
    }
    clearForkLanding()
    inputFieldRef.value?.prefill(landed.text)
    return true
}

async function handleFork(messageId) {
    if (props.embeddedMode) return
    if (forkInFlight || composerLocked.value) return
    if (!messageId || !session_id.value) return
    const source = messagesList.find((m) => m.id === messageId)
    if (!source) return
    const sourceSessionId = session_id.value

    forkInFlight = true
    try {
        const res = await forkSession(sourceSessionId, { message_id: messageId })
        const data = res?.data
        if (!data?.session_id) return

        // Carry the question across navigation in sessionStorage: the chat view
        // is reused across chat/:chatid, and history reload / composer reset
        // would clobber an in-memory prefill if we applied it too early.
        const prefill = source.role === 'user' ? String(source.content ?? '') : ''
        stashForkLanding(data.session_id, prefill)

        const now = new Date().toISOString()
        const sourceTitle = currentSession.value?.title || t('menu.newSession')
        usemenuStore.updataMenuChildren({
            id: data.session_id,
            path: `chat/${data.session_id}`,
            title: `${sourceTitle}（分支）`,
            parent_session_id: sourceSessionId,
            isMore: false,
            isNoTitle: false,
            created_at: now,
            updated_at: now,
        })

        await router.push(`/platform/chat/${data.session_id}`)
    } catch (err) {
        if (err?.status === 409 || err?.$httpStatus === 409) {
            MessagePlugin.warning('请等本轮回答结束后再分叉')
            return
        }
        MessagePlugin.error('分叉失败，请重试')
    } finally {
        forkInFlight = false
    }
}

async function handleRewind(messageId) {
    if (props.embeddedMode) return
    if (forkInFlight || composerLocked.value) return
    if (rewindBlockedByOutgoingWork({
        isReplying: isReplying.value,
        isStreaming: isStreaming.value,
        isRecovering: isImRecovering.value,
    })) return
    if (!messageId || !session_id.value) return
    const source = messagesList.find((m) => m.id === messageId || persistedAssistantId(m) === messageId)
    if (!source) return
    const sourceSessionId = session_id.value
    const sourceRole = source.role
    const sourceContent = source.content

    rewindInFlight.value = true
    rewindLockSessionId.value = sourceSessionId
    try {
        const res = await rewindSession(sourceSessionId, { message_id: messageId })
        const data = res?.data
        if (!data) return
        if (!shouldApplyRewindLocally(String(session_id.value || ''), sourceSessionId)) return

        let batch
        let reloadFailed = false
        try {
            const history = await fetchMessageList({
                session_id: sourceSessionId,
                created_at: '',
                limit: limit.value,
            })
            batch = history?.data
            if (!Array.isArray(batch)) {
                throw new Error('rewind history reload returned no list')
            }
        } catch {
            reloadFailed = true
        }
        if (!shouldApplyRewindLocally(String(session_id.value || ''), sourceSessionId)) return

        steerQueue.value = []
        historyLoading.value = false
        if (reloadFailed) {
            const kept = keepMessagesThroughRewindPoint(
                [...messagesList],
                messageId,
                sourceRole,
                (m) => m.id === messageId || persistedAssistantId(m) === messageId,
            )
            messagesList.splice(0, messagesList.length, ...kept)
            // created_at still points at the oldest message we actually hold.
            // Clearing it here would send the next scroll-up back to the newest
            // page, which this prefix already contains, instead of older ones.
            MessagePlugin.warning(t('chat.rewind.reloadFailed'))
        } else {
            if (!canReplaceRewindTranscript(String(session_id.value || ''), sourceSessionId, undefined)) return
            messagesList.splice(0)
            created_at.value = ''
            if (batch.length) {
                created_at.value = batch[0].created_at
                hasMoreHistory.value = rewindHistoryHasMore(batch.length, limit.value)
                await handleMsgList(batch, false)
            } else {
                hasMoreHistory.value = false
            }
        }

        const prefill = rewindPrefillText(sourceRole, sourceContent)
        if (prefill) {
            inputFieldRef.value?.prefill(prefill)
        }

        if (reloadFailed) {
            return
        }
        if (data.workspace_reset) {
            MessagePlugin.success(t('chat.rewind.success'))
            return
        }
        const skip = rewindSkipMessage(String(data.reason || ''), t)
        if (skip) {
            MessagePlugin.info(skip)
        }
    } catch (err) {
        const conflictCode = rewindHttpConflictCode(err)
        if (conflictCode || err?.status === 409 || err?.$httpStatus === 409) {
            MessagePlugin.warning(t(rewindConflictI18nKey(conflictCode)))
            return
        }
        MessagePlugin.error(t('chat.rewind.failed'))
    } finally {
        rewindInFlight.value = false
        rewindLockSessionId.value = ''
    }
}

const sessionArtifacts = computed(() => collectSessionArtifacts(messagesList));
// The panel already deleted the file server side; flag it in the loaded
// history so the computed drops it without reloading the conversation.
function handleArtifactDeleted({ messageId, index }) {
    markSessionArtifactDeleted(messagesList, messageId, index);
}
const sessionArtifactsCollecting = computed(() =>
    messagesList.some((message) => isCollectingSkillArtifacts(message)),
);
const steerQueue = ref([]);
const isReplying = ref(false);
const currentAssistantMessageId = ref(''); // 当前正在生成的 assistant message ID
// True only while attaching to an in-flight *IM-originated* reply via continue-stream.
// Such replies are generated on the IM side and never stream through this server, so
// continue-stream always fails even though the answer is coming — recover by polling
// instead of erroring. Web/api replies are left on the original error path.
const isAttachingImStream = ref(false);

// A session change drops the stack; continue-stream replay adds back the
// cards that are still waiting. Clearing on every isReplying change hid a
// card that replay had just restored.
watch(session_id, () => {
    clearComposerApproval();
});
watch(isReplying, (replying) => {
    if (!replying) clearComposerApproval();
});
let recoverPollTimer = null;
// True while polling to recover an in-flight IM reply we couldn't stream. Drives
// the same "generating" typing indicator the normal reply path shows, so the wait
// isn't a silent gap. IM-only: false everywhere else, so other flows are unchanged.
const isImRecovering = ref(false);
const outgoingWorkBlocksRewind = computed(() => rewindBlockedByOutgoingWork({
    isReplying: isReplying.value,
    isStreaming: isStreaming.value,
    isRecovering: isImRecovering.value,
}))
const scrollLock = ref(false);
const isFirstEnter = ref(true);
const loading = ref(false);
const sessionActivity = useSessionActivityStore();
const activitySessionId = ref('');
watch([activitySessionId, isReplying, isImRecovering, currentAssistantMessageId], () => {
    if (props.embeddedMode || !activitySessionId.value) return;
    // SSE may stay connected after a stop/complete event. The sidebar tracks
    // generation, not the transport, just like the composer's Stop button.
    sessionActivity.update(activitySessionId.value, isReplying.value || isImRecovering.value, currentAssistantMessageId.value);
}, { flush: 'sync' });
const historyLoading = ref(true);
watch(activitySessionId, (id) => {
    if (!props.embeddedMode) sessionActivity.setViewing(id);
}, { flush: 'sync' });
const historyLoadingMore = ref(false);
const hasMoreHistory = ref(true);

// Prefill after THIS session's history load settles. A messagesList watch
// would fire on the splice-to-empty that starts a session switch and then
// get clobbered by composer reset / history mount.
watch(historyLoading, (loading) => {
    if (loading) return
    applyForkLanding()
}, { flush: 'post' })
let fullContent = ref('')
const scrollContainer = ref(null)
const composerElement = ref(null)
const composerHeight = ref(0)
const scrollbarGutter = ref(0)
// Reserve space for the independent composer and keep it aligned with the
// message column when drawers, multiline input or attachments change its size.
watch([composerElement, scrollContainer], ([element, scroller], _, onCleanup) => {
    if (!element || !scroller) return
    const measure = () => {
        composerHeight.value = element.offsetHeight
        scrollbarGutter.value = scroller.offsetWidth - scroller.clientWidth
    }
    measure()
    const observer = new ResizeObserver(measure)
    observer.observe(element)
    observer.observe(scroller)
    onCleanup(() => observer.disconnect())
}, { flush: 'post' })
const userHasScrolledUp = ref(false)
const SCROLL_BOTTOM_THRESHOLD = 80


const jumpToQuestion = (id) => {
    const root = scrollContainer.value
    if (!root || !id) return
    const el = root.querySelector(`[data-message-id="${CSS.escape(id)}"]`)
    if (!el) return

    const offset = el.getBoundingClientRect().top - root.getBoundingClientRect().top + root.scrollTop
    const nearEnd = root.scrollHeight - offset < root.clientHeight + SCROLL_BOTTOM_THRESHOLD
    userHasScrolledUp.value = !nearEnd

    el.scrollIntoView({ block: 'start', behavior: 'smooth' })

}

const handleKBEditorSuccess = (kbId) => {
    navigateToKnowledgeBaseList(kbId)
}

// ===== 推荐问题 =====
const suggestedQuestions = ref([]);
const suggestedQuestionsLoading = ref(false);
let suggestedQuestionsController = null;
let suggestedDebounceTimer = null;
let pendingSuggestionAttribution = null;
let pendingSuggestionKnowledgeBaseIds = [];

const cancelSuggestedQuestionsFetch = () => {
    suggestedQuestionsController?.abort();
    suggestedQuestionsController = null;
    suggestedQuestionsLoading.value = false;
    suggestedQuestions.value = [];
    if (suggestedDebounceTimer) {
        clearTimeout(suggestedDebounceTimer);
        suggestedDebounceTimer = null;
    }
};

const fetchSuggestedQuestionsIfNeeded = async () => {
    const agentId = useSettingsStoreInstance.selectedAgentId;
    // Suggestions resolve agents only in the current workspace.
    if (props.embeddedMode || !currentSession.value || historyLoading.value || messagesList.length ||
        !agentId || useSettingsStoreInstance.selectedAgentSourceTenantId || agentEntry.value?.sourceTenantId ||
        agentEntry.value?.error || (quickChatEntry.value && (!quickChatEntry.value.knowledgeBase || quickChatEntry.value.error))) {
        cancelSuggestedQuestionsFetch();
        return;
    }
    suggestedQuestionsController?.abort();
    const controller = new AbortController();
    suggestedQuestionsController = controller;
    suggestedQuestionsLoading.value = true;
    try {
        const res = await getSuggestedQuestions(agentId, useSettingsStoreInstance.getSuggestedQuestionsParams(), controller.signal);
        if (!controller.signal.aborted) suggestedQuestions.value = res?.data?.questions || [];
    } catch (err) {
        if (!controller.signal.aborted) {
            console.warn('[SuggestedQuestions] Failed to fetch:', err);
            suggestedQuestions.value = [];
        }
    } finally {
        if (suggestedQuestionsController === controller) {
            suggestedQuestionsController = null;
            suggestedQuestionsLoading.value = false;
        }
    }
};

// The suggestion's source rides with this send only, as a retrieval hint.
const handleSuggestedQuestionClick = (item) => {
    const options = { questionOrigin: questionOriginFromSuggestion(item) };
    if (inputFieldRef.value?.triggerSend) {
        inputFieldRef.value.triggerSend(item.question, options);
    } else {
        sendMsg(item.question, '', [], [], [], options);
    }
};

const resolveAssistantMessageId = (message) => message?.assistant_message_id || message?.id;

const handleAnswerRenderComplete = (message, ready) => {
    message.answerFullyRendered = Boolean(ready);
};

const loadFollowUpSuggestions = async (message, ensure = false, regenerate = false) => {
    if (isAutomationSession.value) return;
    const messageId = resolveAssistantMessageId(message);
    const targetSessionId = session_id.value;
    if (!messageId || !targetSessionId || message.suggestionsDismissed) return;
    if (isAwaitingInput(message)) return;
    message.suggestionLoading = true;
    try {
        let response = ensure
            ? await ensureMessageSuggestions(targetSessionId, messageId, regenerate)
            : await getMessageSuggestions(targetSessionId, messageId);
        let set = response?.data;
        for (let attempt = 0; set?.status === 'generating' && attempt < 120; attempt++) {
            await new Promise((resolve) => setTimeout(resolve, 1000));
            if (session_id.value !== targetSessionId || message.suggestionsDismissed) return;
            response = await getMessageSuggestions(targetSessionId, messageId);
            set = response?.data;
        }
        message.suggestionSet = set?.status === 'ready' ? set : null;
    } catch (error) {
        if (ensure) console.warn('[FollowUpSuggestions] Failed to generate:', error);
        message.suggestionSet = null;
    } finally {
        message.suggestionLoading = false;
    }
};

const recordSuggestionEvent = (message, set, eventType, questionId = '') => {
    if (!set?.id) return;
    void recordMessageSuggestionEvent(session_id.value, set.id, eventType, questionId).catch(() => undefined);
};

const handleFollowUpSelect = (message, item) => {
    recordSuggestionEvent(message, message.suggestionSet, 'click', item.id);
    pendingSuggestionAttribution = {
        suggestion_set_id: message.suggestionSet.id,
        question_id: item.id,
    };
    // Knowledge-backed follow-ups are generated from a specific KB. Keep that
    // authorized retrieval anchor for the immediate next request; model-backed
    // suggestions intentionally do not inherit transient @file/@tag/MCP/Skill scope.
    pendingSuggestionKnowledgeBaseIds = [...new Set(item.knowledge_base_ids || [])];
    if (inputFieldRef.value?.triggerSend) inputFieldRef.value.triggerSend(item.text);
    else sendMsg(item.text);
};

const dismissSuggestions = (message, set) => {
    message.suggestionsDismissed = true;
    recordSuggestionEvent(message, set, 'dismiss');
};

// 防抖包装，切换知识库/文件时300ms内不重复请求
const debouncedFetchSuggestions = () => {
    if (historyLoading.value || messagesList.length > 0) return;
    if (suggestedDebounceTimer) clearTimeout(suggestedDebounceTimer);
    suggestedDebounceTimer = setTimeout(() => { fetchSuggestedQuestionsIfNeeded(); }, 300);
};

// 监听 Agent / 知识库 / 文件 / 标签 / MCP / Skill @mention，重新获取推荐问题
watch(
    () => ({
        agentId: useSettingsStoreInstance.selectedAgentId,
        source: useSettingsStoreInstance.selectedAgentSourceTenantId,
        kbs: useSettingsStoreInstance.settings.selectedKnowledgeBases,
        files: useSettingsStoreInstance.settings.selectedFiles,
        tags: useSettingsStoreInstance.settings.selectedTags,
        mcps: useSettingsStoreInstance.settings.selectedMCPServices,
        skills: useSettingsStoreInstance.settings.selectedSkills,
    }),
    debouncedFetchSuggestions,
    { deep: true },
);

function fileToBase64(file) {
    return new Promise((resolve, reject) => {
        const reader = new FileReader();
        reader.onload = () => resolve(reader.result);
        reader.onerror = reject;
        reader.readAsDataURL(file);
    });
}

const getUserQuery = (index) => {
    if (index <= 0) {
        return '';
    }
    const previous = messagesList[index - 1];
    if (previous && previous.role === 'user') {
        return previous.content || '';
    }
    return '';
};

watch([() => route.params], async (newvalue) => {
    // The host owns an embedded view's session; the route belongs to the page behind it.
    if (props.embeddedMode) return;
    isFirstEnter.value = true;
    if (newvalue[0].chatid) {
        if (!firstQuery.value) {
            scrollLock.value = false;
        }
        messagesList.splice(0);
        steerQueue.value = [];
        session_id.value = newvalue[0].chatid;
        cancelSuggestedQuestionsFetch();
        currentSession.value = null;
        sessionLoadFailed.value = false;
        quickChatEntry.value = null;
        agentEntry.value = null;
        const version = ++chatLoadVersion;
        const sid = session_id.value;
        clearCitationChunkCache();

        // 切换会话时，重置状态
        historyLoading.value = true;
        historyLoadingMore.value = false;
        hasMoreHistory.value = true;
        created_at.value = '';
        loading.value = false;
        isReplying.value = false;
        currentAssistantMessageId.value = '';
        userHasScrolledUp.value = false;

        // 跨会话切换：先把旧会话覆盖前的全局默认还原，再让新会话重新拍快照
        // 并应用自己的 last_request_state（在 loadSessionAndHydrate 内部完成）。
        useSettingsStoreInstance.restoreDefaultsIfSnapshotted();

        await loadSessionAndHydrate(sid);
        if (version !== chatLoadVersion) return;
        enterLoadedSession(sid);
    }
});
const scrollFollow = useChatScrollFollow(scrollContainer, userHasScrolledUp, computed(() => !childTabs.activeId.value));
const scrollToBottom = scrollFollow.scrollToBottom;
const onClickScrollToBottom = scrollFollow.resume;

let parentTabScrollTop = 0;
watch(childTabs.activeId, (active, previous) => {
    if (!previous && active) parentTabScrollTop = scrollContainer.value?.scrollTop || 0;
    if (!active) nextTick(() => {
        if (scrollContainer.value) {
            scrollContainer.value.scrollTop = parentTabScrollTop;
            scrollFollow.rememberPosition();
        }
    });
});

const debounce = (fn, delay) => {
    let timer
    return (...args) => {
        clearTimeout(timer)
        timer = setTimeout(() => fn(...args), delay)
    }
}
const onChatScrollTop = () => {
    if (childTabs.activeId.value) return;
    if (scrollLock.value || historyLoadingMore.value || !hasMoreHistory.value) return;
    if (!scrollContainer.value) return;
    const { scrollTop, scrollHeight } = scrollContainer.value;
    isFirstEnter.value = false
    if (scrollTop <= 0) {
        let data = {
            session_id: session_id.value,
            created_at: created_at.value,
            limit: limit.value
        }
        getmsgList(data, true, scrollHeight);
    }
}
const debouncedScrollTop = debounce(onChatScrollTop, 500);
const handleScroll = () => {
    if (childTabs.activeId.value) return;
    scrollFollow.onScroll();
    debouncedScrollTop();
};

const fetchMessageList = (data) => getMessageList(data);

// The server is the source of truth for what is still queued. `onlyWhenLive`
// guards the hand-off window: a follow-up run publishes itself a moment before
// its carried-over queue is readable, and treating that gap as "queue is
// empty" would wipe messages the user can still see.
const hydrateSteerQueue = async ({ onlyWhenLive = false } = {}) => {
    const sid = session_id.value;
    const version = chatLoadVersion;
    if (!sid) return;
    try {
        const res = await listSteerSession(sid);
        if (version !== chatLoadVersion || sid !== session_id.value) return;
        if (onlyWhenLive && !res?.assistant_message_id) return;
        const items = Array.isArray(res?.items) ? res.items : [];
        steerQueue.value = items.map((item) => ({
            steer_id: item.steer_id,
            content: item.content || '',
            delivery: item.delivery === 'inject' ? 'inject' : 'after',
            mentioned_items: item.mentioned_items || [],
            expected_assistant_message_id: res.assistant_message_id,
        })).concat(steerQueue.value.filter(item => item.failed && !items.some(remote => remote.steer_id === item.steer_id)));
        for (const item of steerQueue.value) {
            if (item.delivery === 'inject') previewSteerMessage(messagesList, item);
        }
    } catch (e) {
        if (version !== chatLoadVersion || sid !== session_id.value) return;
        console.warn('[Steer] Failed to restore queue:', e);
    }
};

const {
    findLastMessage,
    shouldRenderAssistantMessage,
    shouldShowGlobalTypingIndicator,
    handleMsgList,
    processStreamChunk,
    prepareForNewOutgoingMessage,
    prepareResumedMessage,
    markInFlightAssistantStopped,
} = useChatStreamHandler({
    messagesList,
    loading,
    isReplying,
    currentAssistantMessageId,
    fullContent,
    isAgentStreamSession,
    scrollToBottom,
    onError: (msg) => MessagePlugin.error(msg),
    onPageAction: (prompt) => void respondToPageAction(
        prompt,
        !props.embeddedMode ? 'unavailable' : assistant.pageAccess ? 'enabled' : 'disabled',
        { current: () => router.currentRoute.value.fullPath, push: (location) => router.push(location) },
    ),
    preserveIncompleteStreamReactive: true,
    isFirstEnter,
    scrollContainer,
    debug: import.meta.env.DEV,
    onAfterMsgList: async () => {
        const version = chatLoadVersion;
        activitySessionId.value = String(session_id.value);
        for (const message of messagesList) {
            if (message.role === 'assistant' && message.is_completed && message.suggestionSet === undefined) {
                void loadFollowUpSuggestions(message, false);
            }
        }
        if (!steerQueue.value.length) {
            await hydrateSteerQueue();
        }
        if (version !== chatLoadVersion) return;
        // Resume the trailing *assistant*, not simply the last row: a turn
        // that absorbed a mid-run message ends with the injected user bubble
        // in some orderings, and keying off that row would skip the resume
        // entirely, leaving a running agent with no visible output.
        const lastMessage = findLastMessage(
            (message) => message.role === 'assistant' && !message.is_completed
        );
        const locallyRunning = isReplying.value || isImRecovering.value;
        // History reload can finish after sendMsg already marked this session
        // running. Do not clear that marker just because the snapshot's last
        // message still looks completed. A scanned incomplete assistant counts: a
        // turn that absorbed a mid-run message leaves such a row in history even
        // when the tail row is a user bubble.
        if (!props.embeddedMode && !locallyRunning && !lastMessage) {
            sessionActivity.update(activitySessionId.value, false);
        }
        if (lastMessage) {
            isReplying.value = true;
            // Such a turn renders as several assistant segments; only the
            // persisted id addresses the row continue-stream and stop
            // actually operate on.
            const resumeId = persistedAssistantId(lastMessage);
            currentAssistantMessageId.value = resumeId;
            console.log('[Continue Stream] Set assistant message ID:', resumeId);
            // Only IM-originated replies (channel === 'im') get the quiet poll-to-recover
            // path: their answer is generated on the IM side and never streams through
            // this server, so continue-stream always 404s even though the reply *is*
            // coming. Web/api replies keep the original behaviour (a real failure to
            // resume the stream still surfaces as an error) — we don't touch them.
            isAttachingImStream.value = lastMessage.channel === 'im';
            await startStream({
                session_id: session_id.value,
                query: resumeId,
                method: 'GET',
                url: '/api/v1/sessions/continue-stream',
            });
            // On success the stream resumed normally; on failure the error watcher
            // already took over (quiet recovery for IM), so only clear the flag here.
            if (version === chatLoadVersion && !error.value) isAttachingImStream.value = false;
        }
    },
    onAgentQuery: (data, existingMessage) => {
        pendingStreamDebug.value = buildStreamDebugPayload();
        if (existingMessage) attachStreamDebugToMessage(existingMessage);
    },
    onMessageCreated: (message) => attachStreamDebugToMessage(message),
    onMessageUpdated: (message, payload) => {
        attachStreamDebugToMessage(message);
        if (payload?.is_completed) pendingStreamDebug.value = null;
    },
    onAgentAnswerDone: (message) => {
        attachStreamDebugToMessage(message);
        pendingStreamDebug.value = null;
    },
    onAgentChunkBound: (message) => {
        attachStreamDebugToMessage(message);
        pendingStreamDebug.value = null;
    },
    onUserMessageInjected: (steerId) => {
        dropSteerQueueItem(steerId);
    },
    onGenerationStopped: () => {
        for (const item of steerQueue.value) discardSteerPreview(messagesList, item.steer_id);
        steerQueue.value = [];
    },
    onTurnComplete: (message) => {
        void loadFollowUpSuggestions(message, true);
        void flushSteerAfterTurn(persistedAssistantId(message));
    },
});

const showGlobalTypingIndicator = computed(() =>
    shouldShowGlobalTypingIndicator(messagesList, loading.value, isImRecovering.value),
);

const getmsgList = (data, isScrollType = false, scrollHeight) => {
    const sid = String(data?.session_id || session_id.value || '');
    const version = chatLoadVersion;
    const isCurrent = () => version === chatLoadVersion && sid === String(session_id.value || '');
    if (!isCurrent()) return;
    if (isScrollType) {
        if (historyLoadingMore.value || !hasMoreHistory.value) return;
        historyLoadingMore.value = true;
    }
    return fetchMessageList(data).then(async (res) => {
        if (!isCurrent()) {
            return
        }
        const batch = res?.data;
        if (!batch?.length) {
            if (isScrollType) {
                hasMoreHistory.value = historyHasMoreAfterAttempt(hasMoreHistory.value, {
                    status: 'loaded',
                    itemCount: 0,
                    pageSize: limit.value,
                    cursorAdvanced: false,
                });
            }
            return;
        }
        if (!isScrollType) {
            cancelSuggestedQuestionsFetch();
        }
        const nextCursor = batch[0].created_at;
        const cursorAdvanced = !(isScrollType && created_at.value && nextCursor === created_at.value);
        hasMoreHistory.value = historyHasMoreAfterAttempt(hasMoreHistory.value, {
            status: 'loaded',
            itemCount: batch.length,
            pageSize: limit.value,
            cursorAdvanced,
        });
        if (!cursorAdvanced) {
            return;
        }
        created_at.value = nextCursor;
        await handleMsgList(batch, isScrollType, scrollHeight);
    }).catch((err) => {
        if (!isCurrent()) return;
        console.error('Failed to load messages:', err);
        if (isScrollType) {
            hasMoreHistory.value = historyHasMoreAfterAttempt(hasMoreHistory.value, {
                status: 'failed',
            });
        }
    }).finally(() => {
        if (!isCurrent()) return;
        historyLoading.value = false;
        historyLoadingMore.value = false;
        if (!isScrollType && messagesList.length === 0) {
            fetchSuggestedQuestionsIfNeeded();
        }
    })
}

// 发送消息
// 处理停止生成事件 - 立即清除 loading 状态
const handleStopGeneration = () => {
    console.log('[Stop Generation] Immediately clearing loading state');
    stopStream();
    loading.value = false;
    isReplying.value = false;
    if (recoverPollTimer) { clearTimeout(recoverPollTimer); recoverPollTimer = null; }
    isImRecovering.value = false;
    markInFlightAssistantStopped(currentAssistantMessageId.value);
};

const handleStopConfirmed = () => {
    for (const item of steerQueue.value) discardSteerPreview(messagesList, item.steer_id);
    steerQueue.value = [];
};

const handleStopFailed = () => {
    isReplying.value = true;
    loading.value = true;
};

const dropSteerQueueItem = (steerId) => {
    if (!steerId) return;
    const idx = steerQueue.value.findIndex((item) => item.steer_id === steerId);
    if (idx >= 0) steerQueue.value.splice(idx, 1);
};

const findSteerQueueItem = (steerId) =>
    steerQueue.value.find((item) => item.steer_id === steerId);

// Enter queues a follow-up; an explicit inject appears in the transcript immediately.
const handleSteerMsg = async (value, mentionedItems = [], delivery = 'after', retryId = '') => {
    if (composerLocked.value) return
    if (!session_id.value || !value?.trim()) return;
    if (!isReplying.value && !retryId) {
        // 空闲时没有运行中的 turn 可排队：直接走正常发送，而不是把
        // steering（服务端为 handleSteer/指定事务）当隐形 sendMsg 用。
        await sendMsg(value, '', mentionedItems);
        return;
    }
    const requestSessionId = session_id.value;
    const clientId = retryId || makeSteerClientId();
    const retryItem = retryId ? findSteerQueueItem(retryId) : null;
    const expectedId = retryItem?.expected_assistant_message_id || currentAssistantMessageId.value;
    if (retryItem) { retryItem.pending = true; retryItem.failed = false; }
    else steerQueue.value.push({
        steer_id: clientId,
        client_id: clientId,
        expected_assistant_message_id: expectedId,
        content: value,
        delivery,
        mentioned_items: mentionedItems,
        pending: true,
    });
    if (delivery === 'inject') {
        const preview = previewSteerMessage(messagesList, findSteerQueueItem(clientId));
        delete preview._steerFailed;
        scrollToBottom(true);
    }
    try {
        const res = await steerSession(requestSessionId, value, mentionedItems, delivery, expectedId, clientId);
        if (session_id.value !== requestSessionId) return;
        const serverId = res?.steer_id || clientId;
        const received = reconcileSteerMessageId(messagesList, clientId, serverId);
        const queued = findSteerQueueItem(clientId);
        if (received && !received._steerPending) {
            // The SSE receipt can arrive before the HTTP response, including
            // when an older backend generated a different steer ID.
            dropSteerQueueItem(clientId);
        } else if (queued) {
            queued.steer_id = serverId;
        }
        if (res?.status === 'already_injected') {
            dropSteerQueueItem(serverId);
            const preview = messagesList.find(m => m.steer_id === serverId);
            if (preview) delete preview._steerPending;
            MessagePlugin.info(t('input.messages.steerAlreadyInjected'));
            return;
        }
        if (res?.status === 'new_run') {
            const item = findSteerQueueItem(serverId);
            // Still attached to a stream: aborting it to POST AgentQA races the
            // finishing turn and can start a second engine. Keep the message and
            // send once the current SSE completes.
            if (isReplying.value || isStreaming.value) {
                if (item) {
                    item.pending = false;
                    item.awaitingIdleSend = true;
                }
                return;
            }
            dropSteerQueueItem(serverId);
            discardSteerPreview(messagesList, serverId);
            await sendMsg(value, '', mentionedItems);
            return;
        }
        const item = findSteerQueueItem(serverId);
        if (item) {
            item.pending = false;
        }
    } catch (e) {
        console.error('[Steer] Failed to queue message:', e);
        if (session_id.value !== requestSessionId) return;
        const item = findSteerQueueItem(clientId);
        if (!item) return; // The delivery receipt may have already consumed it.
        item.pending = false;
        item.failed = true;
        const preview = messagesList.find(m => m.steer_id === clientId && m._steerPending);
        if (preview) preview._steerFailed = true;
        if (e?.status === 409) item.expected_assistant_message_id = currentAssistantMessageId.value;
        MessagePlugin.error(e?.message || t('input.messages.steerFailed'));
    }
};

const handleRetrySteer = async (steerId) => {
    const item = findSteerQueueItem(steerId);
    if (!item || item.pending) return;
    await handleSteerMsg(item.content, item.mentioned_items || [], item.delivery, steerId);
};

const handlePromoteSteer = async (steerId) => {
    if (!session_id.value || !steerId) return;
    const item = findSteerQueueItem(steerId) || steerQueue.value.find((entry) => entry.client_id === steerId);
    if (!item || item.delivery === 'inject') return;
    if (item.pending || item.promoting || item.failed) return;
    const requestSessionId = session_id.value;
    item.promoting = true;
    item.delivery = 'inject';
    previewSteerMessage(messagesList, item);
    scrollToBottom(true);
    try {
        const res = await promoteSteerSession(requestSessionId, item.steer_id);
        if (session_id.value !== requestSessionId) return;
        if (res?.status === 'already_injected') {
            dropSteerQueueItem(item.steer_id);
            const preview = messagesList.find(m => m.steer_id === item.steer_id);
            if (preview) delete preview._steerPending;
            MessagePlugin.info(t('input.messages.steerAlreadyInjected'));
            return;
        }
        if (res?.status === 'new_run') {
            if (isReplying.value || isStreaming.value) {
                item.awaitingIdleSend = true;
                return;
            }
            const content = item.content;
            const mentions = item.mentioned_items || [];
            dropSteerQueueItem(steerId);
            discardSteerPreview(messagesList, steerId);
            await sendMsg(content, '', mentions);
            return;
        }
        item.delivery = 'inject';
    } catch (e) {
        console.error('[Steer] Failed to promote queued message:', e);
        if (session_id.value !== requestSessionId) return;
        if (!findSteerQueueItem(steerId)) return;
        item.delivery = 'after';
        discardSteerPreview(messagesList, steerId);
        MessagePlugin.error(e?.message || t('input.messages.steerPromoteFailed'));
    } finally {
        item.promoting = false;
    }
};

const handleRemoveSteer = async (steerId) => {
    if (!steerId) return;
    const item = findSteerQueueItem(steerId);
    if (!item) return;
    if (item.pending) return;
    item.promoting = true;
    try {
        if (session_id.value) {
            const res = await removeSteerSession(session_id.value, item.steer_id);
            if (res?.status === 'already_injected') {
                MessagePlugin.info(t('input.messages.steerAlreadyInjected'));
                dropSteerQueueItem(steerId);
                return;
            }
            if (res?.status === 'gone') {
                discardSteerPreview(messagesList, steerId);
                dropSteerQueueItem(steerId);
                return;
            }
            if (res && res.removed === false && !item.failed) {
                MessagePlugin.error(t('input.messages.steerRemoveFailed'));
                return;
            }
        }
        discardSteerPreview(messagesList, steerId);
        dropSteerQueueItem(steerId);
    } catch (e) {
        console.error('[Steer] Failed to remove queued message:', e);
        MessagePlugin.error(e?.message || t('input.messages.steerRemoveFailed'));
    } finally {
        if (findSteerQueueItem(steerId)) item.promoting = false;
    }
};

let attachingSteerFollowUp = false;

const flushSteerAfterTurn = async (completedAssistantId) => {
    const awaiting = steerQueue.value.filter((item) => item.awaitingIdleSend);
    if (awaiting.length) {
        const batch = awaiting.slice();
        for (const item of batch) discardSteerPreview(messagesList, item.steer_id);
        steerQueue.value = steerQueue.value.filter((item) => !item.awaitingIdleSend);
        const first = batch[0];
        await sendMsg(first.content, '', first.mentioned_items || []);
        for (const rest of batch.slice(1)) {
            await handleSteerMsg(rest.content, rest.mentioned_items || [], rest.delivery || 'after');
        }
        return;
    }
    void attachSteerFollowUp(completedAssistantId);
};

const attachSteerFollowUp = async (completedAssistantId) => {
    const queued = steerQueue.value.filter(item => !item.failed);
    if (!queued.length || attachingSteerFollowUp || !session_id.value) return;
    const sessionId = session_id.value;
    attachingSteerFollowUp = true;
    isReplying.value = true;
    loading.value = true;
    let attached = false;
    let attachedAssistantId = '';
    const sessionChanged = () => session_id.value !== sessionId;
    try {
        for (let attempt = 0; attempt < 40; attempt++) {
            if (sessionChanged()) return;
            const res = await getMessageList({ session_id: sessionId, limit: 30, created_at: '' });
            if (sessionChanged()) return;
            const batch = res?.data || [];
            const newAssistant = [...batch].reverse().find((m) =>
                m.role === 'assistant' && !m.is_completed && !isAwaitingInput(m) && m.id && m.id !== completedAssistantId
            );
            if (newAssistant) {
                // The follow-up run persists its query under its own
                // request_id, so the new user rows are identified exactly.
                // Matching on message text instead would attach the wrong
                // bubble whenever the user sends the same thing twice.
                const claimed = new Set();
                for (const persisted of batch) {
                    if (persisted.role !== 'user' || !persisted.id) continue;
                    if (persisted.request_id !== newAssistant.request_id) continue;
                    if (messagesList.some((existing) => existing.id === persisted.id)) continue;
                    const queuedMatch = queued.find(
                        (q) => q.content === persisted.content && !claimed.has(q.steer_id)
                    );
                    if (queuedMatch) claimed.add(queuedMatch.steer_id);
                    const userRow = {
                        ...persisted,
                        mentioned_items: queuedMatch?.mentioned_items?.length
                            ? queuedMatch.mentioned_items
                            : persisted.mentioned_items,
                    };
                    const preview = queuedMatch && messagesList.find(m => m.steer_id === queuedMatch.steer_id && m._steerPending);
                    if (preview) {
                        delete preview._steerPending;
                        delete preview._steerFailed;
                        delete preview.isSteer;
                        Object.assign(preview, userRow);
                    } else messagesList.push(userRow);
                }
                // Rows that made it into the transcript are no longer queued.
                for (const steerId of claimed) dropSteerQueueItem(steerId);
                if (sessionChanged()) return;
                // Then reconcile with the server, which owns the backlog that
                // moved to the new run — but only once that run is visible.
                await hydrateSteerQueue({ onlyWhenLive: true });
                if (sessionChanged()) return;

                currentAssistantMessageId.value = newAssistant.id;
                attachedAssistantId = newAssistant.id;
                await startStream({
                    session_id: sessionId,
                    query: newAssistant.id,
                    method: 'GET',
                    url: '/api/v1/sessions/continue-stream',
                });
                attached = true;
                return;
            }
            await new Promise((r) => setTimeout(r, 200));
        }
    } catch (e) {
        console.error('[Steer] Failed to attach follow-up run:', e);
    } finally {
        attachingSteerFollowUp = false;
        if (sessionChanged()) {
            // The session we started on is gone; do not touch the new chat's
            // loading / isReplying, and do not chain another attach there.
        } else if (!attached) {
            loading.value = false;
            isReplying.value = false;
            MessagePlugin.error(t('input.messages.steerFollowUpTimeout'));
        } else if (steerQueue.value.some(item => !item.failed)) {
            // startStream awaits the whole SSE. The follow-up's onTurnComplete
            // therefore runs while attachingSteerFollowUp is still true and
            // no-ops. Chain remaining after-items once that guard drops.
            void attachSteerFollowUp(attachedAssistantId);
        }
    }
};

const sendMsg = async (value, modelId = '', mentionedItems = [], imageFiles = [], attachmentFiles = [], options = {}) => {
    if (!props.embeddedMode && !currentSession.value) {
        const version = chatLoadVersion;
        await loadSessionAndHydrate(session_id.value);
        if (version !== chatLoadVersion || !currentSession.value) return;
    }
    if (composerLocked.value) return
    const initialAgent = props.embeddedMode ? null : agentEntry.value;
    if (initialAgent && (!initialAgent.agent || initialAgent.error || !agentSelectionMatches(initialAgent))) return;
    const quickChat = props.embeddedMode ? null : quickChatEntry.value;
    if (quickChat && !quickChatHasSelectedScope(quickChat)) return;
    // Capture the explicit scope before attachment work can yield.
    const quickChatKbIds = quickChat ? [...useSettingsStoreInstance.getSelectedKnowledgeBases()] : null;
    const quickChatSessionId = session_id.value;
    const quickChatVersion = chatLoadVersion;
    const context = quickChat || initialAgent ? quickChatContext() : '';
    const quickChatIsCurrent = () => quickChatVersion === chatLoadVersion && quickChatSessionId === session_id.value && context === quickChatContext();
    const reasoningEffort = props.embeddedMode ? undefined : (useSettingsStoreInstance.reasoningEffortOverride || undefined);
    stopStream();
    prepareForNewOutgoingMessage();
    activitySessionId.value = String(session_id.value);
    isReplying.value = true;
    loading.value = true;
    const selectedAgentId = props.embeddedMode ? props.agentId : (useSettingsStoreInstance.selectedAgentId || '');
    const selectedAgentSourceTenantId = props.embeddedMode
        ? undefined
        : (useSettingsStoreInstance.selectedAgentSourceTenantId || undefined);

    // Images are unified with the attachment pipeline: on the authenticated web
    // client they upload as temporary documents (understood in the background by
    // the VLM) and are sent as attachment_ids. The inline base64 `images`
    // payload is kept only for the embedded/public API path. A base64 fallback
    // is used per-image if the async upload fails.
    let imageAttachments = [];
    let userImages = [];
    const imageAttachmentIds = [];
    if (imageFiles && imageFiles.length > 0) {
        for (const file of imageFiles) {
            let dataURI;
            try {
                dataURI = await fileToBase64(file);
            } catch (e) {
                console.error('[Image] Failed to read images:', e);
                loading.value = false;
                isReplying.value = false;
                return;
            }
            userImages.push({ url: dataURI });
            if (props.embeddedMode) {
                imageAttachments.push({ data: dataURI });
                continue;
            }
            try {
                const upload = await uploadTemporaryAttachment(
                    session_id.value, file, selectedAgentId, selectedAgentSourceTenantId, 'auto'
                );
                imageAttachmentIds.push(upload.data.id);
            } catch (e) {
                console.error('[Image] Temporary image upload failed, falling back to inline:', e);
                imageAttachments.push({ data: dataURI });
            }
        }
    }

    // The create-chat page cannot upload before its session exists. Once it
    // navigates here, move those local files through the same asynchronous
    // upload/parse flow before starting the first stream.
    const localAttachments = (attachmentFiles || []).filter(attachment => !attachment.documentId);
    if (!props.embeddedMode && localAttachments.length > 0) {
        try {
            // Only upload to obtain a document ID; parsing continues in the
            // background and is awaited by the backend (shown on the timeline).
            await Promise.all(localAttachments.map(async (attachment) => {
                attachment.status = 'uploading';
                const upload = await uploadTemporaryAttachment(
                    session_id.value, attachment.file, selectedAgentId, selectedAgentSourceTenantId, 'auto'
                );
                attachment.documentId = upload.data.id;
                attachment.status = upload.data.status;
            }));
        } catch (error) {
            console.error('[Attachment] Temporary document upload failed:', error);
            await Promise.all(localAttachments
                .filter(attachment => attachment.documentId)
                .map(attachment => deleteTemporaryAttachment(session_id.value, attachment.documentId).catch(() => undefined)));
            MessagePlugin.error(error?.message || t('chat.attachmentParseFailed'));
            loading.value = false;
            isReplying.value = false;
            return;
        }
    }

    // Send any successfully uploaded attachment (parsing may still be running);
    // the backend waits for readiness and reports progress on the timeline.
    const attachmentIds = (attachmentFiles || [])
        .filter(attachment => attachment.documentId && attachment.status !== 'failed')
        .map(attachment => attachment.documentId);
    attachmentIds.push(...imageAttachmentIds);
    // Embedded public routes do not expose the authenticated session upload API;
    // keep their existing inline payload for compatibility.
    const legacyAttachmentFiles = props.embeddedMode
        ? (attachmentFiles || []).filter(attachment => !attachment.documentId)
        : [];
    let attachmentUploads = [];
    if (legacyAttachmentFiles.length > 0) {
        try {
            for (const attachment of legacyAttachmentFiles) {
                const reader = new FileReader();
                const base64Promise = new Promise((resolve, reject) => {
                    reader.onload = () => {
                        const result = reader.result;
                        // Extract base64 content (remove data:...;base64, prefix)
                        const base64 = result.split(',')[1];
                        resolve(base64);
                    };
                    reader.onerror = reject;
                    reader.readAsDataURL(attachment.file);
                });
                const base64Data = await base64Promise;
                attachmentUploads.push({
                    data: base64Data,
                    file_name: attachment.name,
                    file_size: attachment.size
                });
            }
        } catch (e) {
            console.error('[Attachment] Failed to read attachments:', e);
            loading.value = false;
            isReplying.value = false;
            return;
        }
    }

    if ((quickChat || initialAgent) && !quickChatIsCurrent()) return;
    if (initialAgent && !agentSelectionMatches(initialAgent)) {
        loading.value = false;
        isReplying.value = false;
        initialAgent.error = 'agent.quickUse.retry';
        return;
    }

    // 将@提及的知识库和文件信息存入用户消息
    messagesList.push({ content: value, role: 'user', mentioned_items: mentionedItems, images: userImages, attachments: attachmentFiles.map(a => ({ id: a.documentId, file_name: a.name, file_size: a.size, file_type: '.' + a.name.split('.').pop()?.toLowerCase() })), channel: 'web', created_at: new Date().toISOString() });
    userHasScrolledUp.value = false;
    scrollToBottom(true);

    // Get agent mode status from settings store (prefer selectedAgentId for builtins)
    const agentEnabled = props.embeddedMode
        ? (props.agentId && props.agentId !== 'builtin-quick-answer')
        : useSettingsStoreInstance.isAgentStreamMode;

    // Get web search status from settings store. The embedded assistant has no
    // toggle of its own; its agent config decides on the server.
    const webSearchEnabled = props.embeddedMode ? true : useSettingsStoreInstance.isWebSearchEnabled;

    // Get knowledge_base_ids from settings store (selected by user via KnowledgeBaseSelector)
    // Merge @mentioned KB/file IDs so retrieval uses the same targets user @mentioned (including shared KBs)
    const hostScope = props.embeddedMode && props.hostScope ? props.hostScope() : null;
    const sidebarKbIds = props.embeddedMode ? (hostScope?.knowledgeBaseIds || []) : (useSettingsStoreInstance.settings.selectedKnowledgeBases || []);
    const sidebarFileIds = props.embeddedMode ? [] : (useSettingsStoreInstance.settings.selectedFiles || []);
    const kbIdSet = new Set(quickChatKbIds ?? sidebarKbIds);
    const fileIdSet = new Set(sidebarFileIds);
    for (const kbId of pendingSuggestionKnowledgeBaseIds) {
        if (kbId) kbIdSet.add(kbId);
    }
    for (const item of mentionedItems || []) {
        if (!item?.id) continue;
        if (item.type === 'kb' && !kbIdSet.has(item.id)) {
            kbIdSet.add(item.id);
        } else if (item.type === 'file' && !fileIdSet.has(item.id)) {
            fileIdSet.add(item.id);
        }
    }
    const kbIds = [...kbIdSet];
    const knowledgeIds = [...fileIdSet];
    const tagIds = [...new Set((mentionedItems || []).filter(item => item.type === 'tag' && item.id).map(item => item.id))];
    const mcpServiceIds = [...new Set((mentionedItems || []).filter(item => item.type === 'mcp' && item.id).map(item => item.id))];
    const skillNames = [...new Set((mentionedItems || []).filter(item => item.type === 'skill' && item.id).map(item => item.skill_name || item.id))];

    const endpoint = agentEnabled ? '/api/v1/agent-chat' : '/api/v1/knowledge-chat';

    const requestMcpServiceIds = agentEnabled ? mcpServiceIds : [];
    const requestSkillNames = agentEnabled ? skillNames : [];

    const suggestionAttribution = pendingSuggestionAttribution;
    pendingSuggestionAttribution = null;
    pendingSuggestionKnowledgeBaseIds = [];
    await startStream({
        session_id: session_id.value,
        knowledge_base_ids: kbIds,
        knowledge_ids: knowledgeIds,
        agent_enabled: agentEnabled,
        agent_id: selectedAgentId,
        agent_source_tenant_id: selectedAgentSourceTenantId,
        web_search_enabled: webSearchEnabled,
        local_browser_enabled: !props.embeddedMode && agentEnabled && useSettingsStoreInstance.isLocalBrowserEnabled && !useBrowserConnectionStore().knownOffline,
        summary_model_id: modelId,
        reasoning_effort: reasoningEffort,
        mcp_service_ids: requestMcpServiceIds,
        skill_names: requestSkillNames,
        tag_ids: tagIds,
        mentioned_items: mentionedItems,
        images: imageAttachments.length > 0 ? imageAttachments : undefined,
        attachment_uploads: attachmentUploads.length > 0 ? attachmentUploads : undefined,
        attachment_ids: attachmentIds.length > 0 ? attachmentIds : undefined,
        query: value,
        suggestion_attribution: suggestionAttribution || undefined,
        question_origin: options?.questionOrigin,
        page_context: agentEnabled ? (hostScope?.pageContext || undefined) : undefined,
        assistant_access: agentEnabled ? (hostScope?.assistantAccess || undefined) : undefined,
        method: 'POST',
        url: endpoint,
    });
    if ((quickChat || initialAgent) && quickChatIsCurrent()) {
        // Keep the entry bound when the server did not accept a first turn.
        try {
            const session = await getSession(quickChatSessionId);
            if (session?.data?.last_request_state && quickChatIsCurrent()) {
                quickChatEntry.value = null;
                agentEntry.value = null;
            } else if (initialAgent && quickChatIsCurrent()) {
                await refreshAgentEntry(initialAgent);
                if (quickChatIsCurrent()) initialAgent.error ||= 'agent.quickUse.retry';
            }
        } catch {
            // A later send or reload can confirm the persisted request.
        }
    }
}

// Quietly recover an in-flight IM reply we couldn't attach to (it's generated on
// the IM side, so it never streamed through this server). Poll until it completes,
// then reload the thread so it renders via the normal path. Bounded so an IM reply
// that genuinely died (e.g. the bot crashed) doesn't spin forever — on timeout we
// surface the original error so the failure isn't hidden.
const RECOVER_POLL_INTERVAL = 2500;
const RECOVER_POLL_MAX_ATTEMPTS = 48; // ~2 min
const recoverIncompleteMessage = () => {
    const targetSession = session_id.value;
    const targetMessageId = currentAssistantMessageId.value;
    if (recoverPollTimer) { clearTimeout(recoverPollTimer); recoverPollTimer = null; }
    if (!targetMessageId) { isReplying.value = false; isImRecovering.value = false; return; }
    isImRecovering.value = true; // show the "generating" indicator while we poll
    let attempts = 0;
    const poll = async () => {
        recoverPollTimer = null;
        if (session_id.value !== targetSession) { isReplying.value = false; isImRecovering.value = false; return; } // navigated away
        attempts++;
        try {
            const res = await getMessageList({ session_id: targetSession, limit: limit.value, created_at: '' });
            const target = (res?.data || []).find((m) => m.id === targetMessageId);
            if (target && target.is_completed) {
                created_at.value = '';
                messagesList.splice(0);
                getmsgList({ session_id: targetSession, limit: limit.value, created_at: '' });
                isReplying.value = false;
                isImRecovering.value = false;
                currentAssistantMessageId.value = '';
                return;
            }
        } catch (e) {
            console.warn('[Continue Stream] recovery poll failed:', e);
        }
        if (attempts >= RECOVER_POLL_MAX_ATTEMPTS) {
            // The IM reply never completed — don't hide it; surface the standard
            // stream-failure message (reuses the existing i18n key, no raw HTTP code).
            MessagePlugin.error(t('error.streamFailed'));
            isReplying.value = false;
            isImRecovering.value = false;
            currentAssistantMessageId.value = '';
            return;
        }
        recoverPollTimer = setTimeout(poll, RECOVER_POLL_INTERVAL);
    };
    recoverPollTimer = setTimeout(poll, RECOVER_POLL_INTERVAL);
};

// Watch for stream errors and show message
// Answering a suspended prompt resumes its run on the server; follow it on
// the same assistant message. The resumed stream may not exist yet when the
// answer returns, so attaching retries briefly.
let attachingResumedRun = false;
const resumeSuspendedRun = async (pendingId) => {
    const sessionId = session_id.value;
    const message = findLastMessage((m) => m.role === 'assistant' && (m.agentEventStream || []).some(
        (e) => isPromptCard(e) && e.pending_id === pendingId,
    ));
    if (!message || !sessionId || isReplying.value) return;
    const resumeId = persistedAssistantId(message);
    prepareResumedMessage(message, pendingId);
    isReplying.value = true;
    currentAssistantMessageId.value = resumeId;
    attachingResumedRun = true;
    try {
        for (let attempt = 0; attempt < 60; attempt++) {
            await new Promise((resolve) => setTimeout(resolve, 500));
            if (session_id.value !== sessionId) return;
            await startStream({
                session_id: sessionId,
                query: resumeId,
                method: 'GET',
                url: '/api/v1/sessions/continue-stream',
                resume_pending_id: pendingId,
            });
            if (!error.value) return;
        }
    } finally {
        attachingResumedRun = false;
    }
    if (error.value && session_id.value === sessionId) {
        MessagePlugin.error(error.value);
        isReplying.value = false;
        loading.value = false;
        currentAssistantMessageId.value = '';
    }
};
provide(resumeSuspendedRunKey, resumeSuspendedRun);

// The assistant panel's conversation takes messages asked from the page (the
// selection bubble, the editor toolbar) once its history is in.
if (props.embeddedMode) {
    watch([() => assistant.queuedMessage, historyLoading], ([message, pending]) => {
        if (!message || pending) return;
        assistant.takeQueuedMessage();
        if (isReplying.value || loading.value) {
            // Mid-reply it waits in the input box for the user to send.
            inputFieldRef.value?.prefill?.(message.query);
            return;
        }
        sendMsg(message.query, inputFieldRef.value?.getComposerModelId?.() || props.modelId);
    }, { immediate: true });
    watch(() => assistant.focusRequest, () => {
        inputFieldRef.value?.focusInput?.();
    });
}

watch(error, (newError) => {
    if (!newError) return;
    if (attachingResumedRun) return;
    // A failed attach to an in-flight IM reply isn't a real error — the answer is
    // produced on the IM side and never streams here. Recover quietly by polling to
    // completion instead of flashing a "stream failed" toast. Web/api replies fall
    // through to the normal error toast below, unchanged.
    if (isAttachingImStream.value) {
        isAttachingImStream.value = false;
        recoverIncompleteMessage();
        return;
    }
    MessagePlugin.error(newError);
    isReplying.value = false;
    loading.value = false;
    // 清空当前 assistant message ID
    currentAssistantMessageId.value = '';
});

onChunk((data) => {
    if (data.response_type === 'session_title') {
        const title = data.content || data.data?.title;
        if (title && data.data?.session_id) {
            console.log('[Session Title Update]', {
                session_id: data.data.session_id,
                title: title,
            });
            usemenuStore.updatasessionTitle(data.data.session_id, title);
            usemenuStore.changeIsFirstSession(false);
            notifySessionMutation({
                sessionId: data.data.session_id,
                patch: { title },
            });
        }
        return;
    }
    processStreamChunk(data);
});

const handleSessionMutation = (event) => {
    const detail = event.detail;
    if (detail?.sessionId !== session_id.value) return;

    if (detail.patch) {
        currentSession.value = {
            ...(currentSession.value || { id: session_id.value }),
            ...detail.patch,
        };
    }
    if (detail.messagesCleared) {
        chatLoadVersion++;
        historyLoading.value = false;
        messagesList.splice(0);
        steerQueue.value = [];
        created_at.value = '';
        hasMoreHistory.value = true;
        historyLoadingMore.value = false;
        fetchSuggestedQuestionsIfNeeded();
    }
};

function enterLoadedSession(sid) {
    if (!currentSession.value || sid !== session_id.value) {
        historyLoading.value = false;
        return;
    }
    const draft = usemenuStore.firstChatDrafts.get(sid);
    if (draft && !quickChatEntry.value && !currentSession.value.last_request_state) {
        usemenuStore.firstChatDrafts.delete(sid);
        scrollLock.value = true;
        historyLoading.value = false;
        if (draft.modelId) {
            useSettingsStoreInstance.updateConversationModels({
                summaryModelId: draft.modelId,
                selectedChatModelId: draft.modelId,
                rerankModelId: '',
            });
        }
        void sendMsg(draft.query, draft.modelId, draft.mentionedItems, draft.imageFiles, draft.attachmentFiles,
            { questionOrigin: draft.questionOrigin });
        return;
    }
    scrollLock.value = false;
    getmsgList({ session_id: sid, created_at: '', limit: limit.value });
}

async function retrySessionEntry() {
    if (retryingSessionLoad.value) return;
    retryingSessionLoad.value = true;
    const sid = session_id.value;
    const version = chatLoadVersion;
    try {
        await loadSessionAndHydrate(sid);
        if (version === chatLoadVersion) enterLoadedSession(sid);
    } finally {
        retryingSessionLoad.value = false;
    }
}

onBeforeMount(async () => {
    // 嵌入式的 agent / 知识库由宿主随请求传入，不能写进主对话的 settings store。
    if (props.embeddedMode) return;
    // 必须在 Input-field onMounted 之前完成：按 session.last_request_state 恢复输入栏
    initialSessionLoad = loadSessionAndHydrate(session_id.value);
});

onMounted(async () => {
    window.addEventListener(SESSION_MUTATION_EVENT, handleSessionMutation);
    messagesList.splice(0);
    steerQueue.value = [];

    // 初始化状态：加载历史消息时不应显示loading
    loading.value = false;
    isReplying.value = false;
    startBackgroundWork();

    if (props.embeddedMode) {
        if (props.initialQuery) {
            scrollLock.value = true;
            historyLoading.value = false;
            sendMsg(props.initialQuery, inputFieldRef.value?.getComposerModelId?.() || props.modelId);
        } else {
            getmsgList({ session_id: session_id.value, created_at: '', limit: limit.value });
        }
        return;
    }
    const sid = session_id.value;
    const version = chatLoadVersion;
    await initialSessionLoad;
    if (version === chatLoadVersion) enterLoadedSession(sid);
})
const clearData = () => {
    cancelSuggestedQuestionsFetch();
    chatLoadVersion++;
    if (!props.embeddedMode) sessionActivity.detach(activitySessionId.value);
    activitySessionId.value = '';
    stopStream();
    referencesDrawer.close();
    isReplying.value = false;
    fullContent.value = '';
    // Stop any IM-reply recovery poll for the session we're leaving/switching.
    if (recoverPollTimer) { clearTimeout(recoverPollTimer); recoverPollTimer = null; }
    isImRecovering.value = false;
}
onUnmounted(() => {
    cancelSuggestedQuestionsFetch();
    chatLoadVersion++;
    if (!props.embeddedMode) sessionActivity.detach(activitySessionId.value);
    activitySessionId.value = '';
    window.removeEventListener(SESSION_MUTATION_EVENT, handleSessionMutation);
    if (recoverPollTimer) { clearTimeout(recoverPollTimer); recoverPollTimer = null; }
    backgroundPoller.dispose();
    clearComposerApproval();
});
// An embedded view outlives the page behind it: a route change must not stop
// its stream or restore the main chat's defaults.
onBeforeRouteLeave((to, from, next) => {
    if (props.embeddedMode) return next()
    clearData()
    // 离开聊天会话 → 还原"用户全局默认"，避免旧会话的请求态泄漏到新建对话。
    useSettingsStoreInstance.restoreDefaultsIfSnapshotted();
    next()
})
onBeforeRouteUpdate((to, from, next) => {
    if (props.embeddedMode) return next()
    clearData()
    // 仅"会话 → 会话"会落到这里；跨会话覆盖的还原放到 route.params 的 watch 里，
    // 因为新会话的 getSession 也在那边触发，便于保证 restore→snapshot→apply 顺序。
    next()
})
</script>
<style lang="less" scoped>
@import '../../components/css/chat-scrollbar.less';

.quick-chat-scope-notice {
    color: var(--td-text-color-secondary);
    margin-bottom: 8px;

    button {
        margin-inline-start: 8px;
        color: var(--td-brand-color);
    }
}
.chat {
    // 水平方向不留 padding，让滚动条贴到内容区最右缘；
    // 消息列与输入列各自用 --chat-content-inset 做左右对称的留白（窄屏时才可见）。
    padding: 0;
    --chat-content-inset: 20px;
    box-sizing: border-box;
    flex: 1;
    // The parent .platform-route-outlet is a flex column with min-height:0
    // and overflow:hidden — we also need min-height:0 here so that our
    // own flex:1 child (.chat_thread) can shrink below its content height.
    min-height: 0;
    position: relative;
    display: flex;
    flex-direction: column;
    align-items: center;
    max-width: 100%;
    min-width: 400px;

    &.is-embedded {
        max-width: 100%;
        min-width: 100%;
        padding: 0;
        overflow-x: hidden;
    }

    &:not(.is-embedded) {
        @media (min-width: 960px) {
            transition: padding-right var(--app-motion-slow) cubic-bezier(0.22, 0.61, 0.36, 1);
        }
    }

    &.has-references-panel:not(.is-embedded) {
        @media (min-width: 960px) {
            padding-right: var(--references-panel-width, 420px);
            box-sizing: border-box;

            .chat_scroll_box {
                padding-top: 0;
            }
        }
    }

    // 沙箱可视化右侧面板：宽度可拖拽调整（--sandbox-panel-width 由
    // composable 持久化），聊天区 padding 跟随面板宽度让位。
    &.has-sandbox-panel:not(.is-embedded) {
        @media (min-width: 960px) {
            padding-right: var(--sandbox-panel-width, 420px);
            box-sizing: border-box;
        }
    }

    &.has-sandbox-panel.has-references-panel:not(.is-embedded) {
        @media (min-width: 1400px) {
            padding-right: calc(var(--references-panel-width, 420px) + var(--sandbox-panel-width, 420px));
        }

        @media (max-width: 1399.98px) and (min-width: 960px) {
            padding-right: var(--sandbox-panel-width, 420px);
        }
    }

    &.is-embedded :deep(.answers-input) {
        position: relative;
        transform: translateX(0);
        width: 100%;
        left: 0;
        bottom: auto;
        display: flex;
        justify-content: center;
    }

    &.is-embedded :deep(.control-bar) {
        justify-content: flex-end;
    }

    &:not(.is-embedded) :deep(.answers-input) {
        position: static;
        transform: translateX(0);

        .t-textarea__inner {
            width: 100% !important;
        }
    }

    &.is-embedded :deep(.answers-input) .t-textarea__inner {
        width: 100% !important;
    }
}

.chat-child-detail { flex: 1; min-height: 0; width: 100%; overflow: hidden; }

.chat_thread {
    position: relative;
    flex: 1;
    min-height: 0;
    width: 100%;
    display: flex;
    flex-direction: column;
    overflow: hidden;
}

.chat-topbar {
    display: flex;
    align-items: center;
    gap: 12px;
    flex: 0 0 var(--app-chat-header-height);
    width: 100%;
    min-width: 0;
    padding: 0 12px 0 var(--chat-content-inset, 20px);
    box-sizing: border-box;
    border-bottom: 1px solid var(--td-component-stroke);
    background: var(--td-bg-color-container);
}

.sandbox-header-toggle {
    display: inline-flex;
    align-items: center;
    flex-shrink: 0;
    margin-left: auto;
}

.sandbox-header-toggle__btn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 24px;
    height: 24px;
    padding: 0;
    border: 0;
    border-radius: 5px;
    color: var(--td-text-color-placeholder);
    background: transparent;
    cursor: pointer;
    transition: background-color var(--app-motion-fast) ease, color var(--app-motion-fast) ease;

    &:hover {
        color: var(--td-text-color-primary);
        background: var(--td-bg-color-container-hover);
    }

    &:active {
        background: var(--td-bg-color-container-active);
    }
}

.chat_scroll_box {
    flex: 1;
    min-height: 0;
    width: 100%;
    padding: 8px 0 0;
    box-sizing: border-box;
    overflow-y: auto;
    // Keep native message bounce without chaining scroll to the outer page.
    overscroll-behavior-y: contain;
    scroll-padding-bottom: var(--chat-composer-height, 0px);
    .chat-scrollbar();
}

// Keep the full-height message scrollbar and reserve space below the last
// message for the composer, which sits outside the bouncing scroll viewport.
.chat_scroll_content {
    display: flex;
    flex-direction: column;
    min-height: 100%;

    // Use an in-flow spacer so the content ResizeObserver also detects composer
    // height changes and keeps the last message visible when following replies.
    &::after {
        content: '';
        flex: 0 0 var(--chat-composer-height, 0px);
    }
}

.host-approval-pop {
    width: 100%;
    max-width: 800px;
    margin: 0 auto 8px;
    padding: 0 16px;
    box-sizing: border-box;
}

.chat_composer {
    position: absolute;
    bottom: 0;
    left: 0;
    right: var(--chat-scrollbar-gutter, 0px);
    z-index: 12;
    padding: 16px 0 max(8px, env(safe-area-inset-bottom));
    background: var(--td-bg-color-container);
}

.is-embedded .chat_composer {
    padding: 0;
}

.chat_overlays {
    position: absolute;
    inset: 0 0 var(--chat-composer-height, 0px);
    pointer-events: none;

    :deep(.browser-task-preview) {
        pointer-events: auto;
    }
}

.scroll-to-bottom-btn {
    position: absolute;
    left: 50%;
    transform: translateX(-50%);
    bottom: calc(100% + 8px);
    z-index: 10;
    width: 32px;
    height: 32px;
    border-radius: 50%;
    background: var(--td-bg-color-container);
    border: 1px solid var(--td-component-stroke);
    box-shadow: 0 2px 8px rgba(0, 0, 0, 0.1);
    display: flex;
    align-items: center;
    justify-content: center;
    cursor: pointer;
    color: var(--td-text-color-secondary);
    transition: background-color var(--app-motion-base) ease, color var(--app-motion-base) ease, box-shadow var(--app-motion-base) ease;

    &:hover {
        background: var(--td-bg-color-container-hover);
        color: var(--td-text-color-primary);
        box-shadow: 0 4px 12px rgba(0, 0, 0, 0.15);
    }

    &:active {
        transform: translateX(-50%) scale(0.92);
    }
}

.scroll-btn-fade-enter-active,
.scroll-btn-fade-leave-active {
    transition: opacity var(--app-motion-base) ease, transform var(--app-motion-base) ease;
}

.scroll-btn-fade-enter-from,
.scroll-btn-fade-leave-to {
    opacity: 0;
    transform: translateX(-50%) translateY(8px);
}

@keyframes contentFadeIn {
    from {
        opacity: 0;
        transform: translateY(6px);
    }

    to {
        opacity: 1;
        transform: translateY(0);
    }
}

.msg-skeleton-list {
    display: flex;
    flex-direction: column;
    gap: 20px;
    max-width: 960px;
    padding: 16px 0;
    animation: contentFadeIn 0.3s ease-out;
}

.msg-skeleton-user {
    display: flex;
    justify-content: flex-end;
}

.msg-skeleton-bot {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding-left: 4px;
}

.input-container {
    min-height: 0;
    flex-shrink: 0;
    margin: 0 auto;
    width: 100%;
    max-width: 960px;
    box-sizing: border-box;
    position: relative;

    &:not(.is-embedded) {
        padding: 0 var(--chat-content-inset, 20px);
        max-width: calc(960px + 2 * var(--chat-content-inset, 20px));
    }

    &.is-embedded {
        max-width: 100%;
        width: 100%;
        margin: 0;
        padding: 12px 16px 16px;
        min-height: auto;
        box-sizing: border-box;
        overflow-x: clip;
    }
}

.automation-session-notice {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 8px;
    padding: 16px 0;
    color: var(--td-text-color-secondary);
    font-size: var(--app-text-sm);
    line-height: 1.6;

    > .t-icon { flex-shrink: 0; }
}

.msg_list {
    display: flex;
    flex-direction: column;
    gap: 16px;
    max-width: 960px;
    flex: 1;
    margin: 0 auto;
    width: 100%;
    box-sizing: border-box;

    &:not(.is-embedded) {
        padding: 0 var(--chat-content-inset, 20px);
        max-width: calc(960px + 2 * var(--chat-content-inset, 20px));
    }

    // Matches the composer's inset, and keeps text clear of the scrollbar,
    // which overlays content where the platform uses overlay scrollbars.
    &.is-embedded {
        padding: 0 16px;
    }

    /*
      给每条消息加 layout/style containment：
      - 一条消息的内部布局变化不再让浏览器去 invalidate 整个文档，
        这是修掉"hover 到 session 列表也变白"那个问题的关键。
      - 不要再用 content-visibility: auto / contain-intrinsic-size：
        agent 消息真实高度差异巨大（几百 ~ 数千 px），估的占位高度会让消息进入视口时
        反复发生"占位 -> 真实高度"的大幅 layout shift + 首次 paint 滞后，
        反而在向上滚动时制造"未画完"的白屏闪烁。
        当前 handleMsgList 全流程 ~50ms，根本无需跳过渲染，老老实实正常渲染最稳。
      - 不开 contain: paint：AgentStreamDisplay 里有 tooltip / popover 等会溢出的浮层，
        paint containment 会把它们裁掉。
    */
    .msg-item-wrapper {
        contain: layout style;
        &.is-empty-segment { display: none; }
        &.is-steer-prefix { margin-bottom: -4px; }
    }

    .message-row {
        display: flex;
        flex-direction: column;
        width: 100%;

    }

    .botanswer_laoding_gif {
        width: 24px;
        height: 18px;
        margin-left: 16px;
    }

    .chat-global-wait {
        display: flex;
        align-items: center;
        min-height: 28px;
        padding-left: 4px;
    }

    .chat-global-wait__spinner {
        width: 12px;
        height: 12px;
        box-sizing: border-box;
        border: 1.5px solid var(--td-component-stroke);
        border-top-color: var(--td-text-color-secondary);
        border-radius: 50%;
        animation: wk-spin 0.8s linear infinite;
    }
}

@media (prefers-reduced-motion: reduce) {
    .chat-global-wait__spinner {
        animation: none;
    }
}

@import '../../components/css/suggested-questions.less';

.suggested-questions-container {
    transition: min-height var(--app-motion-slow) @suggested-ease;
}

.suggested-questions-inner {
    animation: contentFadeIn 0.3s ease-out;
}

.sq-fade-enter-active,
.sq-fade-leave-active {
    transition: opacity 0.25s @suggested-ease;
}

.sq-fade-enter-from,
.sq-fade-leave-to {
    opacity: 0;
}
</style>

<style lang="less">
.chat-rewind-popconfirm {
    .t-popconfirm__content {
        width: 280px;
        max-width: calc(100vw - 24px);
        padding: 14px 16px 12px;
        box-sizing: border-box;
    }

    .t-popconfirm__body {
        gap: 8px;
    }

    .t-popconfirm__body > .t-icon {
        flex-shrink: 0;
        margin: 0;
        padding: 3px 0 0;
        font-size: var(--app-text-xl);
    }

    .t-popconfirm__inner {
        flex: 1;
        min-width: 0;
        max-width: none;
        white-space: normal;
    }

    .chat-rewind-confirm__title {
        font-size: var(--app-text-base);
        font-weight: 500;
        line-height: 22px;
        color: var(--td-text-color-primary);
    }

    .chat-rewind-confirm__body {
        margin-top: 2px;
        font-size: var(--app-text-md);
        line-height: 20px;
        color: var(--td-text-color-secondary);
    }

    .t-popconfirm__buttons {
        display: flex;
        justify-content: flex-end;
        gap: 8px;
        margin-top: 12px;

        .t-popconfirm__confirm {
            margin-left: 0;
        }
    }
}
</style>
