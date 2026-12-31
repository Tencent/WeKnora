<template>
  <div ref="rootElement" class="agent-stream-display" :class="{ 'is-embedded': embeddedMode, 'is-rag-mode': ragMode, 'is-steer-prefix': session?.steerForked }">

    <t-drawer v-if="selectedChild && !childAgentTabs" attach="body" :close-btn="true" :z-index="2000" :visible="true" :header="selectedChild.displayName" size="min(680px, 95vw)" :footer="false" @close="selectedChildId = ''">
      <ChildAgentStream :key="selectedChild.id + ':' + selectedChild.runId" :task="selectedChild" />
    </t-drawer>

    <!-- Collapsed intermediate steps (tree root) -->
    <div v-if="shouldShowCollapsedSteps" class="tree-container">
      <div class="tool-event">
        <div class="action-card tree-root" @click="toggleIntermediateSteps">
          <div class="action-header">
            <div class="action-title">
              <ChatTimelineIcon class="action-title-icon" name="agent" />
              <span class="action-name tree-root-summary" v-html="intermediateStepsSummaryHtml"></span>
              <div class="action-show-icon">
                <ChatTimelineIcon width="14" height="14" :name="showIntermediateSteps ? 'chevron-down' : 'chevron-right'" />
              </div>
            </div>
          </div>
        </div>
      </div>
      <!-- Tree children (intermediate steps) -->
      <div v-if="showIntermediateSteps" class="tree-children">
        <ChatMemoryStep
          v-if="hasMemory"
          :memories="memoryItems"
          :expanded="memoryExpanded"
          :forgetting-id="memoryForgettingId"
          @toggle="toggleMemory"
          @forget="forgetMemory"
        />
        <template v-for="(event, index) in visibleIntermediateEvents" :key="getEventKey(event, index)">
          <div v-if="event && event.type" class="tree-child"
            :class="{ 'tree-child-last': !isSegmentDone && index === visibleIntermediateEvents.length - 1, 'tree-child-progress': event.type === 'child_task' }">
            <div class="tree-branch"></div>
            <div class="tree-child-content">
              <CollaborationTasks v-if="event.type === 'child_task'" :task="event.task" :motion-paused="isSegmentDone" :disabled="!!embedToken" :tool-label="getLocalizedToolName" @open="openChildTask" />

              <!-- Plan Task Change Event -->
              <div v-if="event.type === 'plan_task_change'" class="plan-task-change-event">
                <div class="plan-task-change-card">
                  <div class="plan-task-change-content">
                    <strong>{{ $t('agent.taskLabel') }}</strong> {{ event.task }}
                  </div>
                </div>
              </div>

              <!-- Context Compaction -->
              <div v-if="event.type === 'context_compacted'" class="tool-event">
                <div class="action-card">
                  <div class="action-header" @click="toggleEvent(event.event_id)">
                    <div class="action-title">
                      <ChatTimelineIcon class="action-title-icon" name="compaction" />
                      <span class="action-name">{{ $t('agent.contextCompacted') }}</span>
                      <span class="action-summary">{{ compactionSummaryText(event) }}</span>
                    </div>
                  </div>
                  <div v-if="event.summary && isEventExpanded(event.event_id)" class="action-details">
                    <div class="thinking-detail-content markdown-content">
                      <div v-html="renderMarkdownContent(event.summary)"></div>
                    </div>
                  </div>
                </div>
              </div>

              <!-- Thinking Event (streaming / merged). When a round's retracted
                   preamble was folded in, it becomes the card title and the
                   reasoning is the expandable body. -->
              <ProgressUpdates v-if="event.type === 'progress' && event.content"
                :content="event.content" :history="event.progress_history" />

              <div v-if="event.type === 'thinking'" class="tool-event">
                <div class="action-card thinking-event-card"
                  :class="{ 'action-pending': isThinkingActive(event.event_id) }">
                  <div class="action-header" @click="toggleThinking(event.event_id)">
                    <div class="action-title" :class="{
                      'thinking-inline-title': !event.title && isEventExpanded(event.event_id),
                    }">
                      <ChatTimelineIcon class="action-title-icon" name="lightbulb" :active="!isSegmentDone && isThinkingActive(event.event_id)" />
                      <span v-if="event.title" class="action-name action-preamble-title">{{ event.title }}</span>
                      <div v-else-if="event.content && isEventExpanded(event.event_id)"
                        class="thinking-inline-content markdown-content"
                        :class="{ 'thinking-live-window': isLiveThinking(event.event_id) }">
                        <div class="thinking-inline-markdown" v-html="renderMarkdownContent(event.content)"></div>
                      </div>
                      <span v-else-if="getThinkingSummary(event)" class="action-summary">{{ getThinkingSummary(event)
                        }}</span>
                    </div>
                  </div>
                  <div v-if="event.title && event.content && isEventExpanded(event.event_id)" class="action-details">
                    <div class="thinking-detail-content markdown-content"
                      :class="{ 'thinking-live-window': isLiveThinking(event.event_id) }">
                      <div v-html="renderMarkdownContent(event.content)"></div>
                    </div>
                  </div>
                </div>
              </div>

              <!-- Thinking Tool Call -->
              <div v-else-if="event.type === 'tool_call' && event.tool_name === 'thinking'" class="tool-event">
                <div class="action-card"
                  :class="{ 'action-pending': event.pending || isThinkingActive(event.tool_call_id) }">
                  <div class="action-header" @click="toggleEvent(event.tool_call_id)">
                    <div class="action-title">
                      <ChatTimelineIcon class="action-title-icon" name="lightbulb" :active="!isSegmentDone && (event.pending || isThinkingActive(event.tool_call_id))" />
                      <span class="action-name">{{ $t('agent.think') }}</span>
                      <span v-if="event.tool_data?.thought_number" class="action-badge">{{
                        event.tool_data.thought_number }}/{{ event.tool_data.total_thoughts }}</span>
                      <span v-if="getThinkingSummary(event) && !isEventExpanded(event.tool_call_id)"
                        class="action-summary">{{ getThinkingSummary(event) }}</span>
                    </div>
                  </div>
                  <div v-if="event.tool_data?.thought && isEventExpanded(event.tool_call_id)" class="action-details">
                    <div class="thinking-detail-content markdown-content">
                      <div v-html="renderMarkdownContent(event.tool_data.thought)"></div>
                    </div>
                  </div>
                </div>
              </div>

              <!-- MCP tool human approval (issue #1173) -->
              <div v-else-if="event.type === 'tool_approval_required' && showInlineToolApproval(event)" class="tool-event">
                <ToolApprovalCard :pending-id="event.pending_id" :delegated-task="event.delegated_task" :service-name="event.service_name || ''"
                  :mcp-tool-name="event.mcp_tool_name || ''" :description="event.description"
                  :args-json="event.args_json" :grant-scope="event.grant_scope" :grant-lapsed="event.grant_lapsed" :timeout-seconds="event.timeout_seconds"
                  :requested-at="event.requested_at" :resolved="event.resolved" :approved="event.approved" :canceled="event.canceled"
                  :resolve-reason="event.resolve_reason" :suspendable="event.suspendable"
                  :hot-wait-seconds="event.hot_wait_seconds" :suspended="event.suspended"
                  :expires-at="event.expires_at" :abandoned="event.abandoned" v-bind="embedAuthProps" />
              </div>

              <!-- Question the agent asked the user (ask_user) -->
              <div v-else-if="event.type === 'agent_prompt_required' && event.kind === 'ask_user'" class="tool-event">
                <AskUserCard :pending-id="event.pending_id" :request="event.request"
                  :timeout-seconds="event.timeout_seconds" :hot-wait-seconds="event.hot_wait_seconds"
                  :suspendable="event.suspendable" :suspended="event.suspended" :expires-at="event.expires_at"
                  :requested-at="event.requested_at" :resolved="event.resolved" :answered="event.answered"
                  :response="event.response" :resolve-reason="event.resolve_reason" :timed-out="event.timed_out"
                  :canceled="event.canceled" :abandoned="event.abandoned" v-bind="embedAuthProps" />
              </div>

              <div v-else-if="event.type === 'agent_prompt_required' && event.kind === 'secure_form'" class="tool-event">
                <SecureFormCard :pending-id="event.pending_id" :request="event.request"
                  :timeout-seconds="event.timeout_seconds" :hot-wait-seconds="event.hot_wait_seconds"
                  :suspendable="event.suspendable" :suspended="event.suspended" :expires-at="event.expires_at"
                  :requested-at="event.requested_at" :resolved="event.resolved" :answered="event.answered"
                  :resolve-reason="event.resolve_reason" :timed-out="event.timed_out"
                  :canceled="event.canceled" :abandoned="event.abandoned" />
              </div>

              <!-- MCP OAuth in-conversation authorization prompt -->
              <div v-else-if="event.type === 'mcp_oauth_required'" class="tool-event">
                <McpOAuthCard :pending-id="event.pending_id" :service-id="event.service_id || ''"
                  :service-name="event.service_name || ''" :mcp-tool-name="event.mcp_tool_name || ''"
                  :timeout-seconds="event.timeout_seconds" :requested-at="event.requested_at"
                  :resolved="event.resolved" :authorized="event.authorized"
                  :resolve-reason="event.resolve_reason" :timed-out="event.timed_out" :canceled="event.canceled"
                  v-bind="embedAuthProps" />
              </div>

              <div v-else-if="showInlineHostApproval(event)" class="tool-event">
                <HostReviewRecord v-if="isModelReview(event)" :host="event.host"
                  :resolved="event.resolved" :approved="event.approved" :resolve-reason="event.resolve_reason" />
                <HostApprovalCard v-else :pending-id="event.pending_id"
                  :host="event.host || { reason: event.kind === 'host_command' ? 'delete' : '' }"
                  :timeout-seconds="event.timeout_seconds" :requested-at="event.requested_at"
                  :resolved="event.resolved" :approved="event.approved"
                  :resolve-reason="event.resolve_reason" :resolve-scope="event.resolve_scope" />
              </div>

              <div v-else-if="showInlineToolApproval(event)" class="tool-event">
                <ToolApprovalCard :pending-id="event.pending_id" :service-name="event.service_name || ''"
                  :mcp-tool-name="event.mcp_tool_name || ''" :description="event.description"
                  :args-json="event.args_json" :timeout-seconds="event.timeout_seconds"
                  :requested-at="event.requested_at" :resolved="event.resolved" :approved="event.approved"
                  :resolve-reason="event.resolve_reason" v-bind="embedAuthProps" />
              </div>

              <!-- Tool Call Event (non-thinking) -->
              <div v-else-if="event.type === 'tool_call'" class="tool-event">
                <div class="action-card" :class="{
                  'action-pending': event.pending,
                  'action-error': event.success === false,
                  'reference-trigger': canOpenToolReferences(event)
                }"
                  :role="canOpenToolReferences(event) ? 'button' : undefined"
                  :tabindex="canOpenToolReferences(event) ? 0 : undefined"
                  @click="handleActionCardClick(event)"
                  @keydown.enter="handleActionCardClick(event)"
                  @keydown.space.prevent="handleActionCardClick(event)"
                >
                  <div class="action-header" @click.stop="handleActionHeaderClick(event)"
                    :class="{ 'no-results': !hasActionResult(event) }">
                    <div class="action-title">
                      <ChatTimelineIcon v-if="event.tool_name" class="action-title-icon"
                        :name="getToolIconName(event.tool_name)" :active="!isSegmentDone && event.pending" />
                      <t-tooltip v-if="event.tool_name === 'todo_write' && event.tool_data?.steps"
                        :content="t('agent.updatePlan')" placement="top">
                        <span class="action-name">{{ $t('agent.updatePlan') }}</span>
                      </t-tooltip>
                      <t-tooltip v-else :content="getToolTitle(event)" placement="top">
                        <span class="action-name">{{ getToolTitle(event) }}</span>
                      </t-tooltip>
                      <span v-if="getSandboxDiffStat(event)" class="sandbox-diff-stat">
                        <span v-if="getSandboxDiffStat(event)?.added" class="diff-add">+{{ getSandboxDiffStat(event)?.added }}</span>
                        <span v-if="getSandboxDiffStat(event)?.removed" class="diff-del">-{{ getSandboxDiffStat(event)?.removed }}</span>
                      </span>
                      <button v-if="event.reasoning" type="button" class="action-reasoning-toggle"
                        :class="{ 'is-open': isEventExpanded(event.reasoning.id) }"
                        :title="t('agent.viewReasoning')" :aria-label="t('agent.viewReasoning')"
                        :aria-expanded="isEventExpanded(event.reasoning.id)"
                        @click.stop="toggleEvent(event.reasoning.id)" @keydown.enter.stop @keydown.space.stop>
                        <ChatTimelineIcon name="lightbulb" width="14" height="14" />
                      </button>
                    </div>
                  </div>

                  <div v-if="event.reasoning && isEventExpanded(event.reasoning.id)"
                    class="action-reasoning thinking-detail-content markdown-content" @click.stop>
                    <div v-html="renderMarkdownContent(event.reasoning.content)"></div>
                  </div>

                  <div v-if="event.pending && getSandboxFilePreview(event)" class="sandbox-file-preview">
                    <pre>{{ getSandboxFilePreview(event) }}</pre>
                    <div v-if="sandboxPreviewRemaining(event) > 0" class="sandbox-file-preview-more">
                      {{ t('agentStream.sandboxFiles.moreLines', { count: sandboxPreviewRemaining(event) }) }}
                    </div>
                  </div>

                  <div v-if="!event.pending && event.tool_name === 'todo_write' && event.tool_data?.steps"
                    class="plan-status-summary-fixed">
                    <div class="plan-status-text">
                      <template v-for="(part, partIndex) in getPlanStatusItems(event)" :key="partIndex">
                        <ChatTimelineIcon width="14" height="14" :name="part.icon" :class="['status-icon', part.class]" />
                        <span>{{ part.label }} {{ part.count }}</span>
                        <span v-if="partIndex < getPlanStatusItems(event).length - 1" class="separator">·</span>
                      </template>
                    </div>
                  </div>

                  <div
                    v-if="!event.pending && (event.tool_name === 'search_knowledge' || event.tool_name === 'knowledge_search') && event.tool_data"
                    class="search-results-summary-fixed">
                    <div class="results-summary-text" v-html="getSearchResultsSummary(event)"></div>
                  </div>

                  <div v-if="!event.pending && event.tool_name === 'web_search' && event.tool_data"
                    class="search-results-summary-fixed">
                    <div class="results-summary-text"
                      v-html="t('agent.webSearchFound', { count: getResultsCount(event.tool_data) })">
                    </div>
                  </div>

                  <div v-if="!event.pending && event.tool_name === 'grep_chunks' && event.tool_data"
                    class="search-results-summary-fixed grep-summary">
                    <div class="results-summary-text" v-html="getGrepResultsSummary(event.tool_data)"></div>
                  </div>

                  <div v-if="!event.pending && (event.tool_name === 'read_document' || event.tool_name === 'list_knowledge_chunks') && event.tool_data"
                    class="search-results-summary-fixed knowledge-chunks-summary">
                    <div class="results-summary-text" v-html="getKnowledgeChunksSummary(event.tool_data)"></div>
                  </div>

                  <OpenPageCard v-if="showPageLinkInStep(event)" :link="event.tool_data" />
                  <PageEditCard v-if="showPageEditInStep(event)" :fill="event.tool_data" :tool-call-id="event.tool_call_id" />
                  <div v-if="isPageReadEvent(event)" class="search-results-summary-fixed">
                    <div class="results-summary-text">{{ t('agentStream.pageAccess.viewed', { location: event.tool_data.location }) }}</div>
                  </div>

                  <SandboxCommandProgress
                    v-if="showLiveShellOutput(event)"
                    :progress="event.command_output"
                  />

                  <div v-if="!event.pending && event.tool_name === 'attachment_parsing'"
                    class="search-results-summary-fixed attachment-parsing-summary">
                    <div class="results-summary-text" v-html="getAttachmentParsingSummary(event)"></div>
                  </div>

                    <div v-if="isEventExpanded(event.tool_call_id) && !event.pending && hasExpandableResults(event)"
                    class="action-details">
                    <BrowserToolDetails v-if="event.tool_name === 'local_browser'" :event="event" />
                    <div v-else-if="resolveToolDisplayType(event)" class="tool-result-wrapper">
                      <ToolResultRenderer :display-type="resolveToolDisplayType(event)" :tool-data="event.tool_data"
                        :output="toolResultOutput(event)" :arguments="event.arguments" :success="event.success" />
                    </div>
                    <div v-else-if="event.output" class="tool-output-wrapper">
                      <div class="fallback-header">
                        <span class="fallback-label">{{ $t('chat.rawOutputLabel') }}</span>
                      </div>
                      <div class="detail-output-wrapper">
                        <div class="detail-output">{{ event.output }}</div>
                      </div>
                    </div>
                    <!-- Raw arguments hidden for user-friendly display -->
                  </div>
                </div>
              </div>
            </div>
          </div>
        </template>
        <div v-if="isConversationDone" class="tree-child tree-child-last agent-step-done">
          <div class="tree-branch"></div>
          <div class="tree-child-content">
            <div class="action-card">
              <div class="action-header no-results">
                <div class="action-title">
                  <ChatTimelineIcon class="action-title-icon" :name="truncatedAnswer ? 'minus-circle' : 'check-circle'" />
                  <span v-if="truncatedAnswer" class="action-name">{{ t('chat.truncatedLabel') }}</span>
                  <span v-else class="action-name">{{ t(wasUserStopped ? 'input.messages.stopSuccess' : 'common.finish') }}</span>
                </div>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>

    <!-- Event Stream (non-tree mode: before answer starts, or answer events) -->
    <div v-if="displayEvents.length > 0 || showMemoryRow || showAgentActivityIndicator || childActivity"
      class="streaming-steps-container" :class="{
        'is-streaming-timeline': showStreamingTimeline
      }">
      <!-- Recalled memory leads the timeline: it is what the turn knew before it
           started, so it belongs on the same line as the steps that follow it
           rather than in a card of its own above them. -->
      <ChatMemoryStep
        v-if="showMemoryRow"
        class="event-item"
        :memories="memoryItems"
        :expanded="memoryExpanded"
        :is-last="memoryIsLast"
        :forgetting-id="memoryForgettingId"
        @toggle="toggleMemory"
        @forget="forgetMemory"
      />
      <div v-if="earlierStepsCount > 0" class="event-item tree-child earlier-steps-node">
        <div class="tree-branch"></div>
        <div class="tree-child-content">
          <div class="action-card">
            <div class="action-header" role="button" tabindex="0" :aria-expanded="earlierStepsExpanded"
              @click="earlierStepsExpanded = !earlierStepsExpanded"
              @keydown.enter.prevent="earlierStepsExpanded = !earlierStepsExpanded"
              @keydown.space.prevent="earlierStepsExpanded = !earlierStepsExpanded">
              <div class="action-title">
                <ChatTimelineIcon class="action-title-icon" name="ellipsis" />
                <span class="action-name">{{ t('agent.earlierSteps', { count: earlierStepsCount }) }}</span>
                <div class="action-show-icon">
                  <ChatTimelineIcon width="14" height="14" :name="earlierStepsExpanded ? 'chevron-down' : 'chevron-right'" />
                </div>
              </div>
            </div>
          </div>
        </div>
      </div>
      <template v-for="(event, index) in timelineEvents" :key="getEventKey(event, index)">
        <div v-if="event && event.type && !foldedStepKeys.has(getEventKey(event, index))" class="event-item" :class="{
          'event-answer': event.type === 'answer',
          'tree-child': isStreamingTimelineEvent(event),
          'tree-child-progress': event.type === 'child_task',
          'tree-child-last': isStreamingTimelineEvent(event) && !showAgentActivityIndicator && !childActivity && index === lastStreamingTimelineEventIndex
        }">
          <div v-if="isStreamingTimelineEvent(event)" class="tree-branch"></div>
          <div :class="{ 'tree-child-content': isStreamingTimelineEvent(event) }">

            <CollaborationTasks v-if="event.type === 'child_task'" :task="event.task" :motion-paused="isSegmentDone" :disabled="!!embedToken" :tool-label="getLocalizedToolName" @open="openChildTask" />

              <!-- Plan Task Change Event -->
            <div v-if="event.type === 'plan_task_change'" class="plan-task-change-event">
              <div class="plan-task-change-card">
                <div class="plan-task-change-content">
                  <strong>{{ $t('agent.taskLabel') }}</strong> {{ event.task }}
                </div>
              </div>
            </div>

            <!-- Context Compaction -->
            <div v-if="event.type === 'context_compacted'" class="tool-event">
              <div class="action-card">
                <div class="action-header" @click="toggleEvent(event.event_id)">
                  <div class="action-title">
                    <ChatTimelineIcon class="action-title-icon" name="compaction" />
                    <span class="action-name">{{ $t('agent.contextCompacted') }}</span>
                    <span class="action-summary">{{ compactionSummaryText(event) }}</span>
                  </div>
                </div>
                <div v-if="event.summary && isEventExpanded(event.event_id)" class="action-details">
                  <div class="thinking-detail-content markdown-content">
                    <div v-html="renderMarkdownContent(event.summary)"></div>
                  </div>
                </div>
              </div>
            </div>

            <!-- Thinking Event (streaming / merged). A folded preamble (retracted
             from the answer area) is shown as the card title; the reasoning is
             the expandable body. -->
            <ProgressUpdates v-if="event.type === 'progress' && event.content"
                :content="event.content" :history="event.progress_history" />

            <div v-if="event.type === 'thinking'" class="tool-event">
              <div class="action-card thinking-event-card"
                :class="{ 'action-pending': isThinkingActive(event.event_id) }">
                <div class="action-header" @click="toggleThinking(event.event_id)">
                  <div class="action-title" :class="{
                    'thinking-inline-title': !event.title && isEventExpanded(event.event_id),
                  }">
                    <ChatTimelineIcon class="action-title-icon" name="lightbulb" :active="!isSegmentDone && isThinkingActive(event.event_id)" />
                    <span v-if="event.title" class="action-name action-preamble-title">{{ event.title }}</span>
                    <div v-else-if="event.content && isEventExpanded(event.event_id)"
                      class="thinking-inline-content markdown-content"
                      :class="{ 'thinking-live-window': isLiveThinking(event.event_id) }">
                      <div class="thinking-inline-markdown" v-html="renderMarkdownContent(event.content)"></div>
                    </div>
                    <span v-else-if="getThinkingSummary(event) && !isEventExpanded(event.event_id)"
                      class="action-summary">{{ getThinkingSummary(event) }}</span>
                  </div>
                </div>
                <div v-if="event.title && event.content && isEventExpanded(event.event_id)" class="action-details">
                  <div class="thinking-detail-content markdown-content"
                    :class="{ 'thinking-live-window': isLiveThinking(event.event_id) }">
                    <div v-html="renderMarkdownContent(event.content)"></div>
                  </div>
                </div>
              </div>
            </div>

            <!-- MCP tool human approval -->
            <div v-else-if="event.type === 'tool_approval_required' && showInlineToolApproval(event)" class="tool-event">
              <ToolApprovalCard :pending-id="event.pending_id" :delegated-task="event.delegated_task" :service-name="event.service_name || ''"
                :mcp-tool-name="event.mcp_tool_name || ''" :description="event.description" :args-json="event.args_json"
                :grant-scope="event.grant_scope" :grant-lapsed="event.grant_lapsed" :timeout-seconds="event.timeout_seconds" :requested-at="event.requested_at" :resolved="event.resolved"
                :approved="event.approved" :canceled="event.canceled" :resolve-reason="event.resolve_reason" :suspendable="event.suspendable"
                :hot-wait-seconds="event.hot_wait_seconds" :suspended="event.suspended" :expires-at="event.expires_at"
                :abandoned="event.abandoned" v-bind="embedAuthProps" />
            </div>

            <!-- Question the agent asked the user (ask_user) -->
            <div v-else-if="event.type === 'agent_prompt_required' && event.kind === 'ask_user'" class="tool-event">
              <AskUserCard :pending-id="event.pending_id" :request="event.request"
                :timeout-seconds="event.timeout_seconds" :hot-wait-seconds="event.hot_wait_seconds"
                :suspendable="event.suspendable" :suspended="event.suspended" :expires-at="event.expires_at"
                :requested-at="event.requested_at" :resolved="event.resolved" :answered="event.answered"
                :response="event.response" :resolve-reason="event.resolve_reason" :timed-out="event.timed_out"
                :canceled="event.canceled" :abandoned="event.abandoned" v-bind="embedAuthProps" />
            </div>

            <div v-else-if="event.type === 'agent_prompt_required' && event.kind === 'secure_form'" class="tool-event">
              <SecureFormCard :pending-id="event.pending_id" :request="event.request"
                :timeout-seconds="event.timeout_seconds" :hot-wait-seconds="event.hot_wait_seconds"
                :suspendable="event.suspendable" :suspended="event.suspended" :expires-at="event.expires_at"
                :requested-at="event.requested_at" :resolved="event.resolved" :answered="event.answered"
                :resolve-reason="event.resolve_reason" :timed-out="event.timed_out"
                :canceled="event.canceled" :abandoned="event.abandoned" />
            </div>

            <!-- MCP OAuth in-conversation authorization prompt -->
            <div v-else-if="event.type === 'mcp_oauth_required'" class="tool-event">
              <McpOAuthCard :pending-id="event.pending_id" :service-id="event.service_id || ''"
                :service-name="event.service_name || ''" :mcp-tool-name="event.mcp_tool_name || ''"
                :timeout-seconds="event.timeout_seconds" :requested-at="event.requested_at" :resolved="event.resolved"
                :authorized="event.authorized" :resolve-reason="event.resolve_reason" :timed-out="event.timed_out"
                :canceled="event.canceled" v-bind="embedAuthProps" />
            </div>

            <div v-else-if="showInlineHostApproval(event)" class="tool-event">
              <HostReviewRecord v-if="isModelReview(event)" :host="event.host"
                :resolved="event.resolved" :approved="event.approved" :resolve-reason="event.resolve_reason" />
              <HostApprovalCard v-else :pending-id="event.pending_id"
                :host="event.host || { reason: event.kind === 'host_command' ? 'delete' : '' }"
                :timeout-seconds="event.timeout_seconds" :requested-at="event.requested_at"
                :resolved="event.resolved" :approved="event.approved"
                :resolve-reason="event.resolve_reason" :resolve-scope="event.resolve_scope" />
            </div>

            <div v-else-if="showInlineToolApproval(event)" class="tool-event">
              <ToolApprovalCard :pending-id="event.pending_id" :service-name="event.service_name || ''"
                :mcp-tool-name="event.mcp_tool_name || ''" :description="event.description"
                :args-json="event.args_json" :timeout-seconds="event.timeout_seconds"
                :requested-at="event.requested_at" :resolved="event.resolved" :approved="event.approved"
                :resolve-reason="event.resolve_reason" v-bind="embedAuthProps" />
            </div>

            <!-- Thinking Tool Call -->
            <div v-else-if="event.type === 'tool_call' && event.tool_name === 'thinking'" class="tool-event">
              <div class="action-card"
                :class="{ 'action-pending': event.pending || isThinkingActive(event.tool_call_id) }">
                <div class="action-header" @click="toggleEvent(event.tool_call_id)">
                  <div class="action-title">
                    <ChatTimelineIcon class="action-title-icon" name="lightbulb" :active="!isSegmentDone && (event.pending || isThinkingActive(event.tool_call_id))" />
                    <span class="action-name">{{ $t('agent.think') }}</span>
                    <span v-if="event.tool_data?.thought_number" class="action-badge">{{ event.tool_data.thought_number
                    }}/{{ event.tool_data.total_thoughts }}</span>
                    <span v-if="getThinkingSummary(event) && !isEventExpanded(event.tool_call_id)"
                      class="action-summary">{{ getThinkingSummary(event) }}</span>
                  </div>
                </div>
                <div v-if="event.tool_data?.thought && isEventExpanded(event.tool_call_id)" class="action-details">
                  <div class="thinking-detail-content markdown-content">
                    <div v-html="renderMarkdownContent(event.tool_data.thought)"></div>
                  </div>
                </div>
              </div>
            </div>

            <!-- Answer Event -->
            <div v-else-if="event.type === 'answer' && (event.done || (event.content && event.content.trim()))"
              class="answer-event">
              <div v-if="event.content && event.content.trim()" class="answer-content markdown-content">
                <div v-stable-html="renderAnswerContent(event === activeAnswerEventRef ? typedAnswer : event.content)">
                </div>
              </div>
              <div v-if="event === pinnedAnswerEvent && (pinnedPageLinks.length > 0 || pinnedPageEdits.length > 0)"
                class="answer-page-links">
                <OpenPageCard v-for="link in pinnedPageLinks" :key="link.tool_call_id" :link="link.tool_data" />
                <PageEditCard v-for="edit in pinnedPageEdits" :key="edit.tool_call_id" :fill="edit.tool_data"
                  :tool-call-id="edit.tool_call_id" />
              </div>
              <details v-if="answerFullyRendered && event === truncatedAnswer" class="answer-limit">
                <summary>
                  <t-icon name="error-circle" aria-hidden="true" />
                  {{ t('chat.truncatedSummary') }}
                  <t-icon name="chevron-down" aria-hidden="true" />
                </summary>
                <p>{{ t('chat.truncatedHint') }}</p>
              </details>
              <div v-if="answerFullyRendered && event.done && event.content && event.content.trim()"
                class="answer-toolbar" :class="{ 'answer-toolbar--persistent': hasArtifacts || artifactsCollecting }">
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
                <t-button size="small" variant="outline" shape="round" @click.stop="handleCopyAnswer(event)"
                  :title="$t('agent.copy')" :aria-label="$t('agent.copy')">
                  <ChatActionIcon name="copy" />
                </t-button>
                <t-button v-if="!embeddedMode" size="small" variant="outline" shape="round" @click.stop="handleAddToKnowledge(event)"
                  :title="$t('agent.addToKnowledgeBase')">
                  <ChatActionIcon name="bookmark-add" />
                </t-button>
                <!-- Includes files delivered by child agents. Embedded assistants
                     use the same entry and open the artifact drawer. -->
                <span v-if="hasArtifacts || artifactsCollecting" class="answer-toolbar__artifact"
                  :class="{ 'is-collecting': artifactButtonCollecting, 'is-arrived': artifactArrived }"
                  @animationend="onArtifactArriveEnd">
                  <t-button size="small" variant="outline" shape="round"
                    :disabled="artifactButtonCollecting"
                    :title="hasArtifacts ? $t('agent.artifactDrawer.buttonTitle') : $t('agent.artifactDrawer.collecting')"
                    :aria-label="hasArtifacts ? $t('agent.artifactDrawer.buttonTitle') : $t('agent.artifactDrawer.collecting')"
                    @click.stop="openArtifactDrawer()">
                    <t-icon v-if="artifactButtonCollecting" name="loading" class="answer-toolbar__artifact-spinner" />
                    <ChatActionIcon v-else name="folder" />
                  </t-button>
                  <span v-if="hasArtifacts" class="answer-toolbar__artifact-count" aria-hidden="true">{{ artifactCount }}</span>
                </span>
                <t-tooltip v-if="!embeddedMode && event.is_fallback" :content="$t('chat.fallbackHint')" placement="top">
                  <t-button size="small" variant="outline" shape="round" class="fallback-icon-btn">
                    <ChatActionIcon name="info-circle" />
                  </t-button>
                </t-tooltip>
                <ChatRequestInfoButton v-if="showRequestInfo && isConversationDone" :session="session"
                  :session-id="sessionId" />
                <transition name="follow-up-toolbar-loading">
                  <span v-if="!embeddedMode && followUpLoading" class="answer-toolbar__follow-up-loading" role="status"
                    aria-live="polite">
                    <t-icon name="lightbulb" />
                    <span class="answer-toolbar__follow-up-label">{{ t('chat.followUpQuestionsLoading') }}</span>
                  </span>
                </transition>
              </div>
            </div>

            <!-- Tool Call Event (non-thinking) -->
            <div v-else-if="event.type === 'tool_call'" class="tool-event">
              <div class="action-card" :class="{
                'action-pending': event.pending,
                'action-error': event.success === false,
                'reference-trigger': canOpenToolReferences(event)
              }"
                :role="canOpenToolReferences(event) ? 'button' : undefined"
                :tabindex="canOpenToolReferences(event) ? 0 : undefined"
                @click="handleActionCardClick(event)"
                @keydown.enter="handleActionCardClick(event)"
                @keydown.space.prevent="handleActionCardClick(event)"
              >
                <div class="action-header" @click.stop="handleActionHeaderClick(event)"
                  :class="{ 'no-results': !hasActionResult(event) }">
                  <div class="action-title">
                    <ChatTimelineIcon v-if="event.tool_name" class="action-title-icon" :name="getToolIconName(event.tool_name)" :active="!isSegmentDone && event.pending" />
                    <t-tooltip v-if="event.tool_name === 'todo_write' && event.tool_data?.steps"
                      :content="t('agent.updatePlan')" placement="top">
                      <span class="action-name">
                        {{ $t('agent.updatePlan') }}
                      </span>
                    </t-tooltip>
                    <t-tooltip v-else :content="getToolTitle(event)" placement="top">
                      <span class="action-name">{{ getToolTitle(event) }}</span>
                    </t-tooltip>
                    <span v-if="getSandboxDiffStat(event)" class="sandbox-diff-stat">
                      <span v-if="getSandboxDiffStat(event)?.added" class="diff-add">+{{ getSandboxDiffStat(event)?.added }}</span>
                      <span v-if="getSandboxDiffStat(event)?.removed" class="diff-del">-{{ getSandboxDiffStat(event)?.removed }}</span>
                    </span>
                    <button v-if="event.reasoning" type="button" class="action-reasoning-toggle"
                      :class="{ 'is-open': isEventExpanded(event.reasoning.id) }"
                      :title="t('agent.viewReasoning')" :aria-label="t('agent.viewReasoning')"
                      :aria-expanded="isEventExpanded(event.reasoning.id)"
                      @click.stop="toggleEvent(event.reasoning.id)" @keydown.enter.stop @keydown.space.stop>
                      <ChatTimelineIcon name="lightbulb" width="14" height="14" />
                    </button>
                  </div>
                </div>

                <div v-if="event.reasoning && isEventExpanded(event.reasoning.id)"
                  class="action-reasoning thinking-detail-content markdown-content" @click.stop>
                  <div v-html="renderMarkdownContent(event.reasoning.content)"></div>
                </div>

                <div v-if="event.pending && getSandboxFilePreview(event)" class="sandbox-file-preview">
                  <pre>{{ getSandboxFilePreview(event) }}</pre>
                  <div v-if="sandboxPreviewRemaining(event) > 0" class="sandbox-file-preview-more">
                    {{ t('agentStream.sandboxFiles.moreLines', { count: sandboxPreviewRemaining(event) }) }}
                  </div>
                </div>

                <div v-if="!event.pending && event.tool_name === 'todo_write' && event.tool_data?.steps"
                  class="plan-status-summary-fixed">
                  <div class="plan-status-text">
                    <template v-for="(part, partIndex) in getPlanStatusItems(event)" :key="partIndex">
                      <ChatTimelineIcon width="14" height="14" :name="part.icon" :class="['status-icon', part.class]" />
                      <span>{{ part.label }} {{ part.count }}</span>
                      <span v-if="partIndex < getPlanStatusItems(event).length - 1" class="separator">·</span>
                    </template>
                  </div>
                </div>

                <div
                  v-if="!event.pending && (event.tool_name === 'search_knowledge' || event.tool_name === 'knowledge_search') && event.tool_data"
                  class="search-results-summary-fixed">
                  <div class="results-summary-text" v-html="getSearchResultsSummary(event)"></div>
                </div>

                <div v-if="!event.pending && event.tool_name === 'web_search' && event.tool_data"
                  class="search-results-summary-fixed">
                  <div class="results-summary-text"
                    v-html="t('agent.webSearchFound', { count: getResultsCount(event.tool_data) })">
                  </div>
                </div>

                <div v-if="!event.pending && event.tool_name === 'grep_chunks' && event.tool_data"
                  class="search-results-summary-fixed grep-summary">
                  <div class="results-summary-text" v-html="getGrepResultsSummary(event.tool_data)"></div>
                </div>

                <div v-if="!event.pending && (event.tool_name === 'read_document' || event.tool_name === 'list_knowledge_chunks') && event.tool_data"
                  class="search-results-summary-fixed knowledge-chunks-summary">
                  <div class="results-summary-text" v-html="getKnowledgeChunksSummary(event.tool_data)"></div>
                </div>

                <OpenPageCard v-if="showPageLinkInStep(event)" :link="event.tool_data" />
                <PageEditCard v-if="showPageEditInStep(event)" :fill="event.tool_data" :tool-call-id="event.tool_call_id" />
                <div v-if="isPageReadEvent(event)" class="search-results-summary-fixed">
                  <div class="results-summary-text">{{ t('agentStream.pageAccess.viewed', { location: event.tool_data.location }) }}</div>
                </div>

                <SandboxCommandProgress
                  v-if="showLiveShellOutput(event)"
                  :progress="event.command_output"
                />

                <div v-if="!event.pending && event.tool_name === 'attachment_parsing'"
                  class="search-results-summary-fixed attachment-parsing-summary">
                  <div class="results-summary-text" v-html="getAttachmentParsingSummary(event)"></div>
                </div>

                <div v-if="isEventExpanded(event.tool_call_id) && !event.pending && hasExpandableResults(event)"
                  class="action-details">
                  <BrowserToolDetails v-if="event.tool_name === 'local_browser'" :event="event" />
                    <div v-else-if="resolveToolDisplayType(event)" class="tool-result-wrapper">
                    <ToolResultRenderer :display-type="resolveToolDisplayType(event)" :tool-data="event.tool_data"
                      :output="toolResultOutput(event)" :arguments="event.arguments" :success="event.success" />
                  </div>

                  <div v-else-if="event.output" class="tool-output-wrapper">
                    <div class="fallback-header">
                      <span class="fallback-label">{{ $t('chat.rawOutputLabel') }}</span>
                    </div>
                    <div class="detail-output-wrapper">
                      <div class="detail-output">{{ event.output }}</div>
                    </div>
                  </div>

                  <!-- Raw arguments hidden for user-friendly display -->
                </div>
              </div>
            </div>
          </div>
        </div>
      </template>
      <div v-if="showRequestInfo && isConversationDone && !hasDoneAnswerContent" class="answer-toolbar">
        <ChatRequestInfoButton :session="session" :session-id="sessionId" />
      </div>
      <!-- One live tail node shares the timeline trunk, icon alignment and shimmer. -->
      <div v-if="showAgentActivityIndicator || childActivity" class="tree-child tree-child-last streaming-loading-node" role="status" aria-live="polite">
        <div class="tree-branch"></div>
        <div class="tree-child-content">
          <div class="action-card action-pending">
            <div class="action-header no-results">
              <div class="action-title">
                <ChatTimelineIcon class="action-title-icon" name="lightbulb" :active="!isSegmentDone" />
                <span class="action-name">{{ t(childActivity === 'approval' ? 'agentStream.collaboration.status.waiting' : childActivity ? 'agentStream.collaboration.waiting' : 'chat.thinkingAlt') }}</span>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>

  </div>
  <!-- 引用 hover 浮层（与历史消息共用同一组件） -->
  <ChatCitationFloat :float="citationFloat" :on-enter="cancelCitationClose" :on-leave="scheduleCitationClose" />

  <!-- Image Preview -->
  <picturePreview v-if="imagePreviewVisible" :reviewImg="imagePreviewVisible" :reviewUrl="imagePreviewUrl" @closePreImg="closeImagePreview" />

  <!-- Wiki Page Detail Drawer -->
  <!-- Mount on demand: a hidden TDesign drawer steals focus when each response mounts. -->
  <t-drawer v-if="wikiDrawerVisible" v-model:visible="wikiDrawerVisible" :header="wikiDrawerPage?.title || ''" size="480px" :footer="false"
    placement="right" attach="body" :show-overlay="true" :close-btn="true" :close-on-overlay-click="true"
    class="wiki-graph-drawer">
    <template v-if="wikiDrawerPage">
      <div class="wiki-reader-meta"
        style="margin-bottom: 16px; display: flex; justify-content: space-between; align-items: center;">
        <div style="display: flex; align-items: center; gap: 12px;">
          <t-tag size="small" :theme="getTypeTheme(wikiDrawerPage.page_type)" variant="light-outline">
            {{ getTypeLabel(wikiDrawerPage.page_type) }}
          </t-tag>
          <span class="wiki-reader-meta-text">{{ $t('knowledgeEditor.wikiBrowser.version', {
            ver: wikiDrawerPage.version
              || 1
          }) }}</span>
        </div>
        <t-link
          v-if="wikiGraphHref"
          theme="primary"
          hover="color"
          :href="wikiGraphHref"
          target="_blank"
          rel="noopener noreferrer"
        >
          <template #prefixIcon><t-icon name="chart-bubble" /></template>
          {{ $t('knowledgeEditor.wikiBrowser.viewInGraph') }}
        </t-link>
      </div>
      <div ref="wikiDrawerBodyRef" class="wiki-reader-body" v-html="wikiDrawerContent" @click="handleWikiDrawerClick">
      </div>
      <WikiSourceNotes :page="wikiDrawerPage" />
    </template>
  </t-drawer>
  <ChatArtifactsDrawer
    v-if="hasArtifacts && useArtifactDrawer && sessionIdForArtifacts && messageIdForArtifacts"
    v-model:visible="showArtifactDrawer"
    :session-id="sessionIdForArtifacts"
    :message-id="messageIdForArtifacts"
    :artifacts="liveArtifacts"
    :preview-index="artifactPreviewIndex"
    :embed="embedArtifactAccess"
  />
</template>

<script setup lang="ts">
import { readDocumentReferences } from '@/utils/readDocumentReferences';
import { isAssistantTurnComplete } from '@/utils/steerStreamFork';
import { isAwaitingInput } from '@/composables/useChatStreamHandler';
import { inject, ref, computed, watch, onMounted, onBeforeUnmount, onUpdated, nextTick } from 'vue';
import { chatReadingHistoryKey, useDeferredTimelineCompletion } from '@/composables/useChatScrollFollow';
import { useStreamingHeightFloor } from '@/composables/useStreamingHeightFloor';
import { useRouter, useRoute } from 'vue-router';
import { marked } from 'marked';
import 'katex/dist/katex.min.css';
import SandboxCommandProgress from '@/components/SandboxCommandProgress.vue';
import ToolResultRenderer from './ToolResultRenderer.vue';
import CollaborationTasks from './CollaborationTasks.vue';
import { childAgentTabsKey, childAgentTaskLookupKey } from '@/composables/useChildAgentTabs';
import { useChildAgentViewer } from '@/composables/useChildAgentViewer';
import { defineAsyncComponent } from 'vue';
const ChildAgentStream = defineAsyncComponent(() => import('./ChildAgentStream.vue'));
import ProgressUpdates from './ProgressUpdates.vue';
import { attachReasoningToTools, earlierStepKeys, foldProgressIntoThinking, groupProgressUpdates } from '@/utils/agentTimelinePresentation';
import { isUnresolvedCollaborationPrompt, collaborationActivity, collaborationWaitState, collaborationTimeline, collaborationTasks, countToolCalls } from '@/utils/collaborationDisplay';
import ToolApprovalCard from './ToolApprovalCard.vue';
import McpOAuthCard from './McpOAuthCard.vue';
import OpenPageCard from './OpenPageCard.vue';
import PageEditCard from './PageEditCard.vue';
import { isAssistantPageLink } from '@/utils/assistantPageLink';
import AskUserCard from './AskUserCard.vue';
import SecureFormCard from './SecureFormCard.vue';
import ChatActionIcon from '@/components/ChatActionIcon.vue';
import ChatTimelineIcon from '@/components/ChatTimelineIcon.vue';
import HostApprovalCard from './HostApprovalCard.vue';
import HostReviewRecord from './HostReviewRecord.vue';
import { isHostApprovalEvent, isModelReview } from './hostApproval';
import ChatRequestInfoButton from '@/components/ChatRequestInfoButton.vue';
import ChatCitationFloat from '@/components/ChatCitationFloat.vue';
import picturePreview from '@/components/picture-preview.vue';
import ChatArtifactsDrawer from './ChatArtifactsDrawer.vue';
import { isCollectingSkillArtifacts } from '@/utils/skillArtifacts';
import { useArtifactArriveMotion } from '@/composables/useArtifactArriveMotion';
import { useChatSandboxPanel } from '@/composables/useChatSandboxPanel';
import { persistedAssistantId } from '@/utils/steerStreamFork';
import ChatMemoryStep from './ChatMemoryStep.vue';
import { useChatMemoryRow, type UsedMemory } from '@/composables/useChatMemoryRow';
import { countGrepDocuments, groupGrepChunkResults } from '@/utils/grepResultsGroup';
import { getKnowledgeChunksSummaryHtml } from '@/utils/knowledgeChunksDisplay';
import { getAttachmentParsingSummaryHtml } from '@/utils/attachmentParsingDisplay';
import { useChatCitationPopover } from '@/composables/useChatCitationPopover';
import { useChatReferencesDrawer } from '@/composables/useChatReferencesDrawer';
import { mergeDocumentReferences, type KnowledgeReferenceLike, type ReferenceHighlightTarget } from '@/utils/referenceSources';
import { parseCitationURL, resolveCitationChunkId } from '@/utils/citationMarkdown';
import { citationAnchorText } from '@/utils/citationAnchor';
import WikiSourceNotes from '@/views/knowledge/wiki/WikiSourceNotes.vue';
import { getWikiPage, type WikiPage } from '@/api/wiki';
import { getEmbedWikiPage } from '@/api/embed';
import { MessagePlugin } from 'tdesign-vue-next/es/message';
import { useUIStore } from '@/stores/ui';
import { useSettingsStore } from '@/stores/settings';
import { useAuthStore } from '@/stores/auth';
import { useI18n } from 'vue-i18n';
import i18n from '@/i18n';
import { hydrateProtectedFileImages, sanitizeMarkdownHTML } from '@/utils/security';
import { useProtectedImageRecovery } from '@/composables/useProtectedImageRecovery';
import {
  artifactIndexFromEventTarget,
  hydrateArtifactImages,
  renderArtifactReference,
  installArtifactLinkRenderer,
} from '@/utils/sandboxArtifactRefs';
import type { ProtectedFileAccessContext } from '@/utils/protectedFileAccess';
import type { EmbedArtifactAccess } from '@/utils/artifactDownloadRequest';
import { unwrapFinalAnswerWrappers, thinkingEqualsAnswer } from '@/utils/finalAnswer';
import { getAgentToolIconName } from '@/utils/agent-tool-icons';
import { getMcpToolDisplayType, getMcpToolTitle, mcpToolResultOutput } from '@/utils/mcpToolDisplay';
import { getCatalogToolDisplayType, getCatalogToolTitle } from '@/utils/catalogToolDisplay';
import { countSearchResultFiles, getQueryText, getWikiPageText } from '@/utils/agent-tool-display';
import {
  formatToolTitleWithDetail,
  getEventSkillName,
  getReadSkillTarget,
  getSandboxDiffStat,
  getSandboxFilePreview,
  getAttachmentReadTarget,
  getSandboxToolPath,
  sandboxPreviewRemaining,
  skillScriptTitleCommand,
} from '@/utils/skillToolDisplay';
import { previewShellCommand } from '@/utils/shellExecResult';
import { showLiveShellOutput } from '@/utils/shellProgress';
import type { DisplayType } from '@/types/tool-results';
import { parseWikiToolReferences } from '@/utils/wikiToolReferences';
import {
  buildManualMarkdown,
  formatManualTitle,
  collectManualPreferredKbIds,
  replaceIncompleteMermaidWithPlaceholder,
  prepareStreamingMermaidMarkdown,
  extractMermaidCodes,
  injectCachedMermaidSvg,
  type CachedMermaidSvgHtml,
} from '@/utils/chatMessageShared';
import { copyWithToast } from '@/utils/clipboard';
import {
  configureMarkedForChatMarkdown,
  renderChatMarkdown,
  wrapChatMarkdownTables,
} from '@/utils/chatMarkdownRenderer';
import { getChunkByIdOnly, getKnowledgeDetails } from '@/api/knowledge-base';
import { WEKNORA_ENTITY_LINK_CLASS, type WeKnoraEntityKind } from '@/utils/weknoraEntityLinks';
import {
  appendMermaidSvgCache,
  createMermaidCodeRenderer,
  enhanceMarkdownContainer,
} from '@/utils/mermaidShared';
import { attachMarkdownEnhancementListeners, refreshMarkdownEnhancements } from '@/utils/markdownEnhancements';
import { useTypewriter } from '@/composables/useTypewriter';
import { vStableHtml } from '@/directives/stableHtml';

import BrowserToolDetails from './BrowserToolDetails.vue';
import { browserToolTitle } from '@/utils/browserToolDisplay';
const getToolIconName = getAgentToolIconName;

const readingHistory = inject(chatReadingHistoryKey, ref(false));
const router = useRouter();
const route = useRoute();
const uiStore = useUIStore();
const settingsStore = useSettingsStore();
const authStore = useAuthStore();
const { t } = useI18n();

const TOOL_NAME_KEYS: Record<string, string> = {
  discover_mcp_tools: 'agentStream.mcp.discoverTools',
  call_mcp_tool: 'agentStream.mcp.callTool',
  search_knowledge: 'agentStream.tools.searchKnowledge',
  read_document: 'agentStream.tools.readDocument',
  list_documents: 'agentStream.tools.listDocuments',
  // Retired names still present in stored chat history
  knowledge_search: 'agentStream.tools.searchKnowledge',
  grep_chunks: 'agentStream.tools.grepChunks',
  web_search: 'agentStream.tools.webSearch',
  web_fetch: 'agentStream.tools.webFetch',
  get_document_info: 'agentStream.tools.getDocumentInfo',
  list_knowledge_chunks: 'agentStream.tools.listKnowledgeChunks',
  get_related_documents: 'agentStream.tools.getRelatedDocuments',
  get_document_content: 'agentStream.tools.getDocumentContent',
  wiki_search: 'agentEditor.tools.wikiSearch',
  wiki_read_page: 'agentEditor.tools.wikiReadPage',
  wiki_read_source_doc: 'agentStream.tools.wikiReadSourceDoc',
  wiki_flag_issue: 'agentEditor.tools.wikiFlagIssue',
  wiki_write_page: 'agentEditor.tools.wikiWritePage',
  wiki_replace_text: 'agentEditor.tools.wikiReplaceText',
  wiki_rename_page: 'agentEditor.tools.wikiRenamePage',
  wiki_delete_page: 'agentEditor.tools.wikiDeletePage',
  wiki_read_issue: 'agentEditor.tools.wikiReadIssue',
  wiki_update_issue: 'agentEditor.tools.wikiUpdateIssue',
  todo_write: 'agentStream.tools.todoWrite',
  ask_user: 'agentStream.tools.askUser',
  request_secure_form: 'agentStream.tools.requestSecureForm',
  browser_fill_secret: 'agentStream.tools.browserFillSecret',
  knowledge_graph_extract: 'agentStream.tools.knowledgeGraphExtract',
  thinking: 'agentStream.tools.thinking',
  attachment_parsing: 'agentStream.tools.attachmentParsing',
  image_analysis: 'agentStream.tools.imageAnalysis',
  query_understand: 'agentStream.tools.queryUnderstand',
  query_knowledge_graph: 'agentStream.tools.queryKnowledgeGraph',
  read_skill: 'agentStream.tools.readSkill',
  read_file: 'agentStream.tools.readFile',
  execute_skill_script: 'agentStream.tools.executeSkillScript',
  list_sandbox_files: 'agentStream.tools.listSandboxFiles',
  read_sandbox_file: 'agentStream.tools.readSandboxFile',
  write_sandbox_file: 'agentStream.tools.writeSandboxFile',
  edit_sandbox_file: 'agentStream.tools.editSandboxFile',
  shell_exec: 'agentStream.tools.shellExec',
  shell_exec_async: 'agentStream.tools.shellExec',
  local_browser: 'localBrowser.local',
  query_table: 'agentStream.tools.dataAnalysis',
  data_analysis: 'agentStream.tools.dataAnalysis', // Historical calls.
  data_schema: 'agentStream.tools.dataSchema',
  database_query: 'agentStream.tools.databaseQuery',
  find_operations: 'agentStream.tools.findOperations',
  run_operation: 'agentStream.tools.runOperation',
  spawn_agent: 'agentStream.tools.spawn_agent',
  list_agents: 'agentStream.tools.list_agents',
  send_message: 'agentStream.tools.send_message',
  followup_task: 'agentStream.tools.followup_task',
  interrupt_agent: 'agentStream.tools.interrupt_agent',
  wait_agent: 'agentStream.tools.wait_agent',
  open_page: 'agentStream.tools.openPage',
  view_page: 'agentStream.tools.viewPage',
  read_page: 'agentStream.tools.readPage',
  select_tab: 'agentStream.tools.selectTab',
  fill_page: 'agentStream.tools.fillPage',
  search_weknora_docs: 'agentStream.tools.searchWeKnoraDocs',
  read_weknora_doc: 'agentStream.tools.readWeKnoraDoc',
};

const getLocalizedToolName = (toolName?: string | null): string => {
  if (!toolName) return t('agent.toolFallback');
  const key = TOOL_NAME_KEYS[toolName];
  if (key) return t(key);

  // Format MCP tool names: "mcp_my_server_search_docs" → "My Server: search docs"
  if (toolName.startsWith('mcp_')) {
    return formatMCPToolName(toolName);
  }

  return toolName;
};

/**
 * Format MCP tool name for friendly display.
 * Input:  "mcp_{service_name}_{tool_name}" (all lowercase, underscores)
 * Output: "Service Name: tool name"
 */
const formatMCPToolName = (rawName: string): string => {
  // Strip "mcp_" prefix
  const rest = rawName.slice(4);

  // Try to find the tool's original name from the event's tool_data or description.
  // Since we only have the sanitized composite name, split heuristically:
  // The service name comes first, tool name second, separated by "_".
  // We look for common MCP tool name patterns at the end.
  const parts = rest.split('_');
  if (parts.length <= 1) return rest;

  // Heuristic: tool names from MCP servers are typically 1-3 words like
  // "search", "get_weather", "list_bugs". We try to find a reasonable split.
  // For now, treat everything as a readable phrase.
  const humanized = parts.map(p => p.charAt(0).toUpperCase() + p.slice(1)).join(' ');
  return humanized;
};

const UUID_RE = /[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/gi;
const ID_LABEL_RE = /\b(knowledge_base_id|knowledge_id|chunk_id|knowledge_base_ids)\s*[:=]\s*/gi;

const TOOL_NAME_ENTRIES = Object.entries(TOOL_NAME_KEYS);

const sanitizeForDisplay = (text: string): string => {
  if (!text) return text;
  let result = text;
  // This runs on every streamed frame, and `replaceAll` is a no-op when the
  // name is absent — so only pay for the i18n lookup on names that occur. Plain
  // prose mentions none of the 60+ tool names and skips every translation.
  for (const [name, i18nKey] of TOOL_NAME_ENTRIES) {
    if (!result.includes(name)) continue;
    result = result.replaceAll(name, i18n.global.t(i18nKey));
  }
  // Format any remaining mcp_ tool names inline
  result = result.replace(/\bmcp_([a-z0-9_]+)/g, (_match, rest) => {
    const parts = rest.split('_');
    return parts.map((p: string) => p.charAt(0).toUpperCase() + p.slice(1)).join(' ');
  });
  result = result.replace(ID_LABEL_RE, '');
  result = result.replace(UUID_RE, '');
  // Remove empty inline code like `` or ` ` while preserving triple-backtick
  // fenced code blocks (```). Without the lookaround the greedy pair match
  // would eat two of the three fence backticks and break code block rendering.
  result = result.replace(/(?<!`)`[ \t]*`(?!`)/g, '');
  result = result.replace(/\(\s*\)/g, '');
  return result;
};

// 根元素引用
const rootElement = ref<HTMLElement | null>(null);

function escapeHtml(value: string): string {
  return String(value)
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;');
}


// 图片预览状态
const imagePreviewVisible = ref(false);
const imagePreviewUrl = ref('');

const openImagePreview = (url: string) => {
  imagePreviewUrl.value = url;
  imagePreviewVisible.value = true;
};

const closeImagePreview = () => {
  imagePreviewVisible.value = false;
};

// Wiki Drawer 状态
const wikiDrawerVisible = ref(false);
const wikiDrawerPage = ref<WikiPage | null>(null);
const wikiDrawerBodyRef = ref<HTMLElement | null>(null);
const currentWikiKbId = ref<string>('');
let wikiDrawerRequestId = 0;

function getTypeTheme(type: string): string {
  const map: Record<string, string> = {
    summary: 'primary', entity: 'success', concept: 'warning',
    synthesis: 'primary', comparison: 'danger', index: 'default',
  };
  return map[type] || 'default';
}

function getTypeLabel(type: string): string {
  const map: Record<string, string> = {
    summary: t('knowledgeEditor.wikiBrowser.filterSummary'),
    entity: t('knowledgeEditor.wikiBrowser.filterEntity'),
    concept: t('knowledgeEditor.wikiBrowser.filterConcept'),
    synthesis: t('knowledgeEditor.wikiBrowser.filterSynthesis'),
    comparison: t('knowledgeEditor.wikiBrowser.filterComparison'),
    index: 'Index',
  };
  return map[type] || type;
}

const wikiDrawerContent = computed(() => {
  if (!wikiDrawerPage.value) return '';
  const content = wikiDrawerPage.value.content || '';

  // Pre-process wiki links [[slug|name]] to custom HTML tags for the drawer
  let preprocessed = content.replace(/\[\[([^\]]+)\]\]/g, (_, inner: string) => {
    const pipeIdx = inner.indexOf('|');
    const slug = pipeIdx > 0 ? inner.substring(0, pipeIdx).trim() : inner.trim();
    let display = slug;
    if (pipeIdx > 0) {
      display = inner.substring(pipeIdx + 1).trim();
    } else {
      const parts = slug.split('/');
      display = parts.length > 1 ? parts.slice(1).join('/') : slug;
    }
    return `<a href="#" class="wiki-content-link citation-wiki" data-slug="${escapeHtml(slug)}">${escapeHtml(display)}</a>`;
  });

  const html = marked.parse(preprocessed, { breaks: true, async: false }) as string;
  return sanitizeMarkdownHTML(wrapChatMarkdownTables(html));
});

const resolveWikiDrawerFileAccess = (): ProtectedFileAccessContext | undefined => {
  // Embed visitors must keep reading files through the embed proxy: a
  // knowledgeBase-scope override would land on a Bearer-gated proxy and 401.
  if (props.embeddedMode && props.embedChannelId && props.embedToken) {
    return { mode: 'embed', channelId: props.embedChannelId, token: props.embedToken };
  }
  const kbId = currentWikiKbId.value.trim();
  if (kbId) return { mode: 'knowledgeBase', kbId };
  return protectedFileAccess.value;
};

watch(
  [wikiDrawerVisible, wikiDrawerContent, wikiDrawerBodyRef, currentWikiKbId],
  async ([visible]) => {
    if (!visible) return;
    await nextTick();
    if (wikiDrawerBodyRef.value) {
      await hydrateProtectedFileImages(wikiDrawerBodyRef.value, resolveWikiDrawerFileAccess());
    }
  },
  { flush: 'post' },
);

const openWikiDrawer = async (kbId: string, slug: string) => {
  if (!kbId || !slug) return;
  const requestId = ++wikiDrawerRequestId;
  try {
    // Embed visitors hold no Bearer login state, so the admin wiki read
    // would always 401 for them; use the channel-scoped embed read instead.
    const res =
      props.embeddedMode && props.embedChannelId && props.embedToken
        ? await getEmbedWikiPage(props.embedChannelId, props.embedToken, kbId, slug)
        : await getWikiPage(kbId, slug);
    if (requestId !== wikiDrawerRequestId) return;
    const page = (res as any).data || (res as any);
    currentWikiKbId.value = String(page?.knowledge_base_id || kbId).trim();
    wikiDrawerPage.value = page;
    wikiDrawerVisible.value = true;
  } catch (e: any) {
    if (requestId !== wikiDrawerRequestId) return;
    console.error(`Failed to load page ${slug}:`, e);
    const status = e?.$httpStatus ?? e?.response?.status ?? e?.status;
    MessagePlugin.warning(
      status === 404 ? t('agentStream.citation.notFound') : t('agentStream.citation.loadFailed'),
    );
  }
};

const wikiGraphHref = computed(() => {
  // /platform/... needs an admin login; for an embed visitor it would only
  // redirect to /login, so the graph link is not offered in embeddedMode.
  if (props.embeddedMode) return '';
  if (!currentWikiKbId.value || !wikiDrawerPage.value?.slug) return '';
  return router.resolve({
    path: `/platform/knowledge-bases/${currentWikiKbId.value}`,
    query: { tab: 'graph', slug: wikiDrawerPage.value.slug },
  }).href;
});

const openRouteInNewTab = (path: string) => {
  const href = router.resolve(path).href;
  window.open(href, '_blank', 'noopener,noreferrer');
};

const resolveEntityRoute = async (kind: WeKnoraEntityKind, id: string) => {
  if (kind === 'kb') return { path: `/platform/knowledge-bases/${encodeURIComponent(id)}` };
  const res: any = kind === 'doc' ? await getKnowledgeDetails(id) : await getChunkByIdOnly(id);
  const data = res?.data;
  const kbId = data?.knowledge_base_id;
  const knowledgeId = kind === 'doc' ? id : data?.knowledge_id;
  if (!kbId) return null;
  return {
    path: `/platform/knowledge-bases/${encodeURIComponent(kbId)}`,
    query: knowledgeId ? { knowledge_id: knowledgeId } : {},
  };
};

// Documents and chunks need a lookup to find their knowledge base, so the tab
// is opened synchronously (keeping the click's popup permission) and pointed
// at the route once it resolves. Access is still checked by the target page.
const openWeKnoraEntity = async (el: HTMLElement) => {
  const kind = el.getAttribute('data-entity-kind') as WeKnoraEntityKind | null;
  const id = el.getAttribute('data-entity-id') || '';
  if (!kind || !id || props.embedToken) return;
  const win = kind === 'kb' ? null : window.open('about:blank', '_blank');
  try {
    const route = await resolveEntityRoute(kind, id);
    if (!route) throw new Error('entity has no knowledge base');
    const href = router.resolve(route).href;
    if (win) {
      win.opener = null;
      win.location.href = href;
    } else {
      window.open(href, '_blank', 'noopener,noreferrer');
    }
  } catch (error) {
    win?.close();
    console.error('Failed to open WeKnora entity link:', error);
    MessagePlugin.warning(t('agentStream.citation.loadFailed'));
  }
};

const entityLinkLabels = computed(() => ({
  kb: t('agentStream.entityLink.kb'),
  doc: t('agentStream.entityLink.doc'),
  chunk: t('agentStream.entityLink.chunk'),
}));

const handleWikiDrawerClick = (e: MouseEvent) => {
  const target = e.target as HTMLElement;
  if (target.closest('.citation-wiki')) {
    e.preventDefault();
    e.stopPropagation();
    const slug = target.closest('.citation-wiki')?.getAttribute('data-slug');
    if (slug) openWikiDrawer(currentWikiKbId.value, slug);
  } else if (target.tagName.toLowerCase() === 'img') {
    e.preventDefault();
    const src = target.getAttribute('src');
    if (src) openImagePreview(src);
  } else {
    // allow link navigation inside drawer
    const aEl = target.closest?.('a') as HTMLAnchorElement | null;
    // @ts-ignore
    if (aEl && aEl.href && window.runtime && window.runtime.BrowserOpenURL) {
      if (aEl.href.startsWith('http://') || aEl.href.startsWith('https://')) {
        e.preventDefault();
        // @ts-ignore
        window.runtime.BrowserOpenURL(aEl.href);
      }
    }
  }
};

import type { ChatRequestDebugInfo } from '@/utils/chatRequestDebug';

interface SessionData {
  id?: string;
  assistant_message_id?: string;
  request_id?: string;
  debugRequest?: ChatRequestDebugInfo | Record<string, unknown>;
  isAgentMode?: boolean;
  agentEventStream?: any[];
  knowledge_references?: any[];
  [key: string]: unknown;
}

const props = defineProps<{
  session: SessionData;
  sessionId?: string;
  userQuery?: string;
  embeddedMode?: boolean;
  artifactsInDrawer?: boolean;
  embedChannelId?: string;
  embedToken?: string;
  embedSessionSig?: string;
  embedVisitorId?: string;
  ragMode?: boolean;
  followUpLoading?: boolean;
  canFork?: boolean;
  canRewind?: boolean;
  // The main chat draws the approval above the composer. Embed and skill
  // install have no composer slot, so they render the MCP card inline.
  deferToolApprovals?: boolean;
}>();

const emit = defineEmits<{
  (event: 'render-complete-change', ready: boolean): void;
  (event: 'fork', messageId: string): void;
  (event: 'rewind', messageId: string): void;
}>();

const canFork = computed(() => props.canFork === true && !props.embeddedMode)
const canRewind = computed(() => props.canRewind === true && !props.embeddedMode)
const forkTooltip = computed(() => t('chat.branchFromReply'))
const rewindTooltip = computed(() => t('chat.rewind.tooltip'))
const emitFork = () => {
  const messageId = persistedAssistantId(props.session) || String(props.session?.id || '')
  if (messageId) emit('fork', messageId)
}
const emitRewind = () => {
  const messageId = persistedAssistantId(props.session) || String(props.session?.id || '')
  if (messageId) emit('rewind', messageId)
}

const embedAuthProps = computed(() => ({
  embeddedMode: props.embeddedMode,
  embedChannelId: props.embedChannelId,
  embedToken: props.embedToken,
  embedSessionId: props.sessionId,
  embedSessionSig: props.embedSessionSig,
  embedVisitorId: props.embedVisitorId,
}));

// Host command cards stay above the chat composer. MCP cards render here
// unless that composer is already showing them.
const approvalEvent = (event: { type?: string; kind?: string; host?: unknown; resolved?: boolean }) =>
  event?.type === 'tool_approval_required';

// Pending host cards sit above the composer. A resolved approval, and every
// model review (pending or not), stays in the timeline.
const showInlineHostApproval = (event: { type?: string; kind?: string; host?: any; resolved?: boolean }) =>
  approvalEvent(event) && isHostApprovalEvent(event) && (!!event.resolved || isModelReview(event));

const showInlineToolApproval = (event: { type?: string; kind?: string; host?: unknown; resolved?: boolean }) => {
  if (!approvalEvent(event) || isHostApprovalEvent(event)) return false;
  if (event.resolved) return true;
  return !props.deferToolApprovals;
};

const hideApprovalFromTimeline = (event: { type?: string; kind?: string; host?: unknown; resolved?: boolean }) => {
  if (event?.type === 'tool_approval_resolved') return true;
  if (!approvalEvent(event)) return false;
  return !showInlineHostApproval(event) && !showInlineToolApproval(event);
};

const showRequestInfo = computed(
  () => !props.embeddedMode && !!(props.session?.request_id || props.session?.id),
);

const {
  memoryItems,
  hasMemory,
  expanded: memoryExpanded,
  forgettingId: memoryForgettingId,
  toggle: toggleMemory,
  forget: forgetMemory,
} = useChatMemoryRow(() => props.session?.used_memories as UsedMemory[] | undefined);

const resolveAssistantMessageId = (session?: SessionData) =>
  String(session?.assistant_message_id || session?.id || '').trim();

// Agent answers embed exported charts and knowledge-base images as
// `resource://` handles. Embed visitors use the channel-scoped proxy. Logged-in
// users use the persisted assistant message as the authorization anchor, which
// also covers resources owned by a shared agent's source workspace.
const protectedFileAccess = computed<ProtectedFileAccessContext | undefined>(() => {
  if (props.embeddedMode && props.embedChannelId && props.embedToken) {
    return { mode: 'embed', channelId: props.embedChannelId, token: props.embedToken };
  }
  const messageId = resolveAssistantMessageId(props.session);
  if (props.sessionId && messageId) {
    return { mode: 'message', sessionId: props.sessionId, messageId };
  }
  return undefined;
});

// -----------------------------------------------------------------------------
// Skill artifact download drawer (Agent path)
// -----------------------------------------------------------------------------
// Same contract as botmsg.vue: only render the button when the persisted
// assistant message actually recorded files, then open the sandbox panel's
// artifacts tab, or a session-local drawer for embedded/child conversations.
const showArtifactDrawer = ref(false);
const sandboxPanel = useChatSandboxPanel();
// A child inherits the parent's injection, but that panel belongs to a different
// session. Use the same routing condition for opening and rendering the drawer.
const useArtifactDrawer = computed(() => props.artifactsInDrawer || props.embeddedMode || !sandboxPanel);
const artifactList = computed(() => {
  const list = ((props.session?.artifacts as any[]) || []);
  return list.map((a, i) => ({ index: i, ...a }));
});
// Deleted files stay in artifactList on purpose: the inline renderer needs the
// tombstone to tell "you deleted this" apart from "this handle belongs to some
// other message", and its position is still the download address of the files
// after it. Everything that counts or lists files uses the live view.
const liveArtifacts = computed(() => artifactList.value.filter((a) => !a.deleted_at));
const hasArtifacts = computed(() => liveArtifacts.value.length > 0);
const artifactCount = computed(() => liveArtifacts.value.length);
const { artifactArrived, onArtifactArriveEnd } = useArtifactArriveMotion(artifactCount);
const artifactsCollecting = computed(() => isCollectingSkillArtifacts(props.session as any));
const artifactButtonCollecting = computed(() => artifactsCollecting.value && !hasArtifacts.value);
const sessionIdForArtifacts = computed(() => props.sessionId ?? '');
const messageIdForArtifacts = computed(() =>
  persistedAssistantId(props.session) || String(props.session?.request_id || ''),
);
// Set when the drawer is opened from an inline artifact card in the answer, so
// it lands on that file's preview instead of the list.
const artifactPreviewIndex = ref<number | null>(null);
function openArtifactDrawer(previewIndex: number | null = null) {
  if (!hasArtifacts.value) return;
  if (sandboxPanel && !useArtifactDrawer.value) {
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

// Embed visitors have no Bearer login state, so every artifact fetch
// (drawer download, preview document, inline image hydration) must stay on the
// channel-scoped embed endpoint. Only web embed sessions carry channel+token;
// other "embedded" UI modes remain on the normal authenticated API.
const embedArtifactAccess = computed<EmbedArtifactAccess | undefined>(() => {
  const channelId = String(props.embedChannelId || '').trim();
  const token = String(props.embedToken || '').trim();
  if (!props.embeddedMode || !channelId || !token) return undefined;
  return {
    channelId,
    token,
    sessionSig: String(props.embedSessionSig || '').trim(),
    visitorId: String(props.embedVisitorId || '').trim(),
  };
});

const artifactRefContext = computed(() => {
  const sessionId = sessionIdForArtifacts.value;
  const messageId = messageIdForArtifacts.value;
  if (!sessionId || !messageId) return null;
  return embedArtifactAccess.value
    ? { sessionId, messageId, embed: embedArtifactAccess.value }
    : { sessionId, messageId };
});

const artifactRefLabels = computed(() => ({
  previewHint: t('agent.artifactDrawer.inlinePreviewHint'),
  missingHint: t('agent.artifactDrawer.inlineMissing'),
  deletedHint: t('agent.artifactDrawer.inlineDeleted'),
}));

const {
  float: citationFloat,
  rebind: rebindCitations,
  cancelClose: cancelCitationClose,
  scheduleClose: scheduleCitationClose,
} = useChatCitationPopover(rootElement, {
  getKnowledgeReferences: () => props.session?.knowledge_references,
  embedChannelId: () => (props.embeddedMode ? props.embedChannelId : undefined),
  embedToken: () => (props.embeddedMode ? props.embedToken : undefined),
  sessionId: () => props.sessionId,
});

const referencesDrawer = useChatReferencesDrawer();

const getReferencesForDrawer = (
  refsOverride?: KnowledgeReferenceLike[] | null,
): KnowledgeReferenceLike[] => {
  const messageReferences = refsOverride?.length
    ? refsOverride
    : props.session?.knowledge_references;
  if (messageReferences?.length) return messageReferences;

  // Agent answers can already contain citation tags before the aggregated
  // knowledge_references event is emitted (and some restored conversations do
  // not have that aggregate at all). The completed retrieval tool events still
  // carry the same source data, so use them to keep citation clicks in the
  // references drawer instead of falling through to KB-page navigation.
  return (props.session?.agentEventStream || []).flatMap((event) =>
    getToolReferenceItems(event),
  );
};

const openReferencesDrawer = (
  highlight?: ReferenceHighlightTarget,
  refsOverride?: KnowledgeReferenceLike[] | null,
) => {
  const refs = getReferencesForDrawer(refsOverride)
  if (!referencesDrawer || !refs?.length) return false
  referencesDrawer.open({
    references: refs,
    highlight: highlight || null,
    messageId: props.session?.id,
  })
  return true
}

const cleanToolOutputContent = (output: unknown): string => {
  const raw = typeof output === 'string' ? output : '';
  return raw
    .replace(/<\/?knowledge_chunks[^>]*>/gi, '')
    .replace(/<\/?chunk[^>]*>/gi, '')
    .trim();
};

const getToolKnowledgeBaseId = (toolData: any): string | undefined => {
  if (typeof toolData?.knowledge_base_id === 'string' && toolData.knowledge_base_id) {
    return toolData.knowledge_base_id;
  }
  const kbIds = Array.isArray(toolData?.knowledge_base_ids) ? toolData.knowledge_base_ids : [];
  if (kbIds.length === 1 && typeof kbIds[0] === 'string' && kbIds[0]) {
    return kbIds[0];
  }
  return undefined;
};

const formatToolResultContent = (value: unknown): string => {
  if (typeof value === 'string') return value.trim();
  if (value == null) return '';
  try {
    return JSON.stringify(value, null, 2);
  } catch {
    return String(value);
  }
};

const isMcpTool = (toolName?: string | null): boolean => String(toolName || '').startsWith('mcp_');

const toolResultOutput = (event: any): string | undefined => {
  if (getMcpToolDisplayType(event?.tool_name) || getCatalogToolDisplayType(event?.tool_name)) {
    return event?.output || event?.error
  }
  return mcpToolResultOutput(event)
}

const resolveToolDisplayType = (event: any): DisplayType | undefined => {
  const mcpType = getMcpToolDisplayType(event?.tool_name)
  if (mcpType) return mcpType
  const catalogType = getCatalogToolDisplayType(event?.tool_name)
  if (catalogType) return catalogType
  if (event?.display_type) return event.display_type as DisplayType
  if (event?.tool_name === 'shell_exec' || event?.tool_name === 'shell_exec_async' ||
      event?.tool_name === 'execute_skill_script') {
    return 'shell_exec'
  }
  if (event?.tool_name === 'work_wait') return 'work_wait'
  if (event?.tool_name === 'list_sandbox_files' && event?.success !== false) {
    return 'list_sandbox_files'
  }
  if (event?.tool_name === 'write_sandbox_file' && event?.success !== false) {
    return 'write_sandbox_file'
  }
  if (event?.tool_name === 'edit_sandbox_file' && event?.success !== false) {
    return 'edit_sandbox_file'
  }
  if (event?.tool_name === 'read_skill' && event?.success !== false) {
    return 'read_skill'
  }
  return undefined
};

const WIKI_EDIT_TOOL_NAMES = new Set([
  'wiki_write_page',
  'wiki_replace_text',
  'wiki_rename_page',
  'wiki_delete_page',
]);

const WIKI_ISSUE_TOOL_NAMES = new Set([
  'wiki_flag_issue',
  'wiki_read_issue',
  'wiki_update_issue',
]);

const formatWikiEditResultContent = (toolData: any): string => {
  const rows: Array<[string, unknown]> = [];
  switch (toolData?.display_type) {
    case 'wiki_write_page':
      rows.push(
        [t('chat.wikiFieldSlug'), toolData.slug],
        [t('chat.wikiFieldTitle'), toolData.title],
        [t('chat.wikiFieldPageType'), toolData.page_type],
        [t('chat.wikiFieldSummary'), toolData.summary],
      );
      break;
    case 'wiki_replace_text':
      rows.push(
        [t('chat.wikiFieldSlug'), toolData.slug],
        [t('chat.wikiFieldTitle'), toolData.title],
        [t('chat.wikiFieldOldText'), toolData.old_text],
        [t('chat.wikiFieldNewText'), toolData.new_text],
      );
      break;
    case 'wiki_rename_page':
      rows.push(
        [t('chat.wikiFieldOldSlug'), toolData.old_slug],
        [t('chat.wikiFieldNewSlug'), toolData.new_slug],
        [t('chat.wikiFieldTitle'), toolData.title],
        [t('chat.wikiFieldAffectedPages'), Array.isArray(toolData.affected_pages)
          ? toolData.affected_pages.join(', ')
          : toolData.affected_pages],
      );
      break;
    case 'wiki_delete_page':
      rows.push(
        [t('chat.wikiFieldSlug'), toolData.slug],
        [t('chat.wikiFieldTitle'), toolData.title],
        [t('chat.wikiFieldAffectedPages'), Array.isArray(toolData.affected_pages)
          ? toolData.affected_pages.join(', ')
          : toolData.affected_pages],
      );
      break;
  }
  return rows
    .filter(([, value]) => value !== undefined && value !== null && String(value).trim())
    .map(([label, value]) => `${label}: ${String(value).trim()}`)
    .join('\n');
};

const buildToolResultReference = (
  event: any,
  content: string,
): KnowledgeReferenceLike[] => {
  if (!content) return [];
  const toolName = String(event.tool_name || '');
  const title = getToolTitle(event);
  return [{
    id: event.tool_call_id || toolName,
    chunk_type: 'tool_result',
    knowledge_title: title,
    content,
    metadata: {
      title,
      source: getLocalizedToolName(toolName),
      tool: toolName,
    },
  }];
};

function getToolReferenceItems(event: any): KnowledgeReferenceLike[] {
  if (!event || event.pending) return [];
  const toolName = event.tool_name;
  const toolData = event.tool_data;

  if (isMcpTool(toolName)) {
    const output = formatToolResultContent(event.output) || formatToolResultContent(toolData);
    return buildToolResultReference(event, output);
  }

  if (WIKI_ISSUE_TOOL_NAMES.has(toolName)) {
    return buildToolResultReference(event, formatToolResultContent(event.output));
  }

  if (!toolData) return [];

  if (toolName === 'wiki_search' || toolName === 'wiki_read_page') {
    return parseWikiToolReferences(toolName, event.output, event.tool_call_id || toolName)
      .map((item) => ({
        id: item.id,
        chunk_type: 'tool_result',
        knowledge_title: item.title,
        content: item.content,
        metadata: {
          title: item.title,
          source: getLocalizedToolName(toolName),
          tool: toolName,
          ...(item.slug ? { slug: item.slug } : {}),
          ...(item.knowledgeBaseId ? { knowledge_base_id: item.knowledgeBaseId } : {}),
        },
      }));
  }

  if (WIKI_EDIT_TOOL_NAMES.has(toolName)) {
    return buildToolResultReference(
      event,
      formatWikiEditResultContent(toolData) || formatToolResultContent(event.output),
    );
  }

  if (toolName === 'web_search') {
    const results = Array.isArray(toolData.results) ? toolData.results : [];
    return results
      .filter((item: any) => item?.url)
      .map((item: any, index: number) => ({
        id: item.url,
        chunk_type: 'web_search',
        knowledge_title: item.title || item.source || item.url,
        content: item.snippet || item.content || '',
        metadata: {
          url: item.url,
          title: item.title || '',
          snippet: item.snippet || item.content || '',
        },
        chunk_index: item.result_index ?? index + 1,
      }));
  }

  if (toolName === 'web_fetch') {
    const results = Array.isArray(toolData.results) ? toolData.results : [];
    return results
      .filter((item: any) => item?.url && (!item.status || item.status === 'success'))
      .map((item: any, index: number) => ({
        id: item.url,
        chunk_type: 'web_search',
        knowledge_title: item.url,
        content: item.summary || item.raw_content || '',
        metadata: {
          url: item.url,
          title: item.url,
          snippet: item.summary || item.raw_content || '',
        },
        chunk_index: index + 1,
      }));
  }

  if (toolName === 'search_knowledge' || toolName === 'knowledge_search') {
    const results = Array.isArray(toolData.results) ? toolData.results : [];
    const fallbackKnowledgeBaseId = getToolKnowledgeBaseId(toolData);
    return mergeDocumentReferences(results
      .filter((item: any) => item?.chunk_id || item?.knowledge_id)
      .map((item: any, index: number) => ({
        id: item.chunk_id || `${item.knowledge_id}-${item.result_index ?? index + 1}`,
        knowledge_id: item.knowledge_id,
        knowledge_title: item.faq_standard_question || item.knowledge_title,
        knowledge_base_id: item.knowledge_base_id || fallbackKnowledgeBaseId,
        chunk_index: item.result_index ?? index + 1,
        chunk_type: item.chunk_type,
        content: item.content || '',
      })));
  }

  if (toolName === 'grep_chunks') {
    const chunkResults = Array.isArray(toolData.chunk_results) ? toolData.chunk_results : [];
    if (chunkResults.length) {
      return groupGrepChunkResults(chunkResults)
        .filter((group) => group.knowledge_id || group.title)
        .map((group, index) => ({
          id: group.knowledge_id || group.key,
          chunk_ids: group.chunks.map((chunk) => chunk.chunk_id).filter(Boolean),
          knowledge_id: group.knowledge_id,
          knowledge_title: group.title,
          knowledge_base_id: group.knowledge_base_id,
          chunk_index: index + 1,
          chunk_type: group.is_faq ? 'faq' : undefined,
          content: group.chunks.map((chunk) => chunk.content).filter(Boolean).slice(0, 3).join('\n\n') || group.match_snippet || '',
        }));
    }

    const knowledgeResults = Array.isArray(toolData.knowledge_results) ? toolData.knowledge_results : [];
    return mergeDocumentReferences(knowledgeResults
      .filter((item: any) => item?.knowledge_id)
      .map((item: any, index: number) => ({
        id: item.knowledge_id,
        knowledge_id: item.knowledge_id,
        knowledge_title: item.faq_question || item.knowledge_title,
        knowledge_base_id: item.knowledge_base_id,
        chunk_index: index + 1,
        content: item.match_snippet || '',
      })));
  }

  if (toolName === 'read_document' || toolName === 'list_knowledge_chunks' || toolName === 'wiki_read_source_doc') {
    return readDocumentReferences(toolData, cleanToolOutputContent(event.output), getToolDescription(event));
  }

  return [];
}

const canOpenToolReferences = (event: any): boolean => getToolReferenceItems(event).length > 0;

const openToolReferences = (event: any): boolean => {
  const refs = getToolReferenceItems(event);
  if (!referencesDrawer || !refs.length) return false;
  referencesDrawer.toggle({
    references: refs,
    highlight: null,
    messageId: props.session?.id,
    sourceKey: `tool:${props.session?.id || 'session'}:${event.tool_call_id || event.event_id || event.tool_name || 'references'}`,
  });
  return true;
};

configureMarkedForChatMarkdown();

// Event stream
const eventStream = computed(() => props.session?.agentEventStream || []);
const childAgentTabs = inject(childAgentTabsKey, null);
const lookupChildTask = inject(childAgentTaskLookupKey, null);
const openChildTask = (task: ReturnType<typeof collaborationTasks>[number]) => {
  if (childAgentTabs) childAgentTabs.open(task, () => lookupChildTask
    ? lookupChildTask(task)
    : collaborationTasks(props.session.collaborationStatus).find(item => item.id === task.id));
  else selectedChildId.value = task.id;
};
const selectedChildId = useChildAgentViewer();
const selectedChild = computed(() => collaborationTasks(props.session.collaborationStatus).find(task => task.id === selectedChildId.value));
const hasCollaborationTasks = computed(() => !props.ragMode && collaborationTasks(props.session.collaborationStatus).length > 0);

// Expanded events tracking (for tool calls and thinking events)
const expandedEvents = ref<Set<string>>(new Set());

// Defined here, before any computed that can run during setup: an initial
// non-empty event stream makes the immediate watcher evaluate
// canAttachReasoning, which reads this function. As a const declared below it,
// it would be in its temporal dead zone and crash the whole timeline render.
const isEventExpanded = (eventId: string): boolean => {
  return expandedEvents.value.has(eventId);
};

// Track IDs of thinking events that are currently "active" (latest, not yet followed by non-thinking)
const activeThinkingIds = ref<Set<string>>(new Set());
// Reactive version number to force template re-evaluation when activeThinkingIds changes
const activeThinkingVersion = ref(0);

const isThinkingActive = (eventId: string): boolean => {
  // Reference version to create reactive dependency
  void activeThinkingVersion.value;
  return activeThinkingIds.value.has(eventId);
};

const deferredThinkingFolds = new Set<string>();

// Auto-expanded reasoning streams inside a short window: letting it grow to
// full length and then folding it to one line makes the followed viewport
// jump. Reasoning the user opened is shown in full and is not auto-folded.
const userExpandedThinking = ref<Set<string>>(new Set());
const isLiveThinking = (eventId: string): boolean => !userExpandedThinking.value.has(eventId);
const toggleThinking = (eventId: string) => {
  if (expandedEvents.value.has(eventId) && !userExpandedThinking.value.has(eventId)) {
    userExpandedThinking.value.add(eventId);
    return;
  }
  toggleEvent(eventId);
  if (expandedEvents.value.has(eventId)) userExpandedThinking.value.add(eventId);
  else userExpandedThinking.value.delete(eventId);
};
const markOverflowingLiveThinking = () => {
  rootElement.value?.querySelectorAll<HTMLElement>('.thinking-live-window').forEach((el) => {
    el.classList.toggle('is-overflowing', el.scrollHeight > el.clientHeight + 1);
  });
};

// Watch event stream to auto-expand thinking events and auto-collapse when non-thinking follows
watch([eventStream, readingHistory], ([stream]) => {
  if (!stream || !Array.isArray(stream)) return;

  // Scan stream to find thinking events to expand and collapse
  const newActiveIds = new Set<string>();

  // Walk backwards to find the trailing thinking block
  let inTrailingThinking = true;
  for (let i = stream.length - 1; i >= 0; i--) {
    const event = stream[i];
    if (!event) continue;

    const isThinking = event.type === 'thinking' ||
      (event.type === 'tool_call' && event.tool_name === 'thinking');
    const id = event.type === 'thinking' ? event.event_id : event.tool_call_id;

    if (inTrailingThinking && isThinking && id) {
      newActiveIds.add(id);
      // Auto-expand if not yet known
      expandedEvents.value.add(id);
    } else if (!isThinking) {
      inTrailingThinking = false;
    }
  }

  // Collapse thinking events that were active before but are no longer trailing
  for (const oldId of activeThinkingIds.value) {
    if (!newActiveIds.has(oldId)) deferredThinkingFolds.add(oldId);
  }
  if (!readingHistory.value) {
    for (const id of deferredThinkingFolds) {
      if (!newActiveIds.has(id) && !userExpandedThinking.value.has(id)) expandedEvents.value.delete(id);
    }
    deferredThinkingFolds.clear();
  }
  activeThinkingIds.value = newActiveIds;
  activeThinkingVersion.value++;

  nextTick(async () => {
    markOverflowingLiveThinking();
    await hydrateProtectedFileImages(rootElement.value, protectedFileAccess.value);
    await enhanceMarkdownContainer(rootElement.value);
  });
}, { immediate: true, deep: true });

// State for intermediate steps collapse
const showIntermediateSteps = ref(false);

// Track whether a non-superseded answer is streaming. Plain content streams
// optimistically as an `answer` event (rendered answer-style in the answer
// area). If the round turns out to be a tool round, that event is marked
// `superseded` and retracted into the steps — so a superseded segment must NOT
// count as "answer started", otherwise the answer-only view would stick after
// the preamble was retracted.
const hasAnswerStarted = computed(() => {
  const stream = eventStream.value;
  if (!stream || !Array.isArray(stream)) return false;
  return stream.some((e: any) => e.type === 'answer' && !e.superseded && e.content && e.content.trim());
});

const agentDurationMs = ref<number>(0);
watch(eventStream, (stream) => {
  if (!stream || !Array.isArray(stream)) return;

  // Check for agent_complete event with authoritative duration from backend
  if (agentDurationMs.value === 0) {
    const completeEvent = stream.find((e: any) => e.type === 'agent_complete' && e.total_duration_ms);
    if (completeEvent) {
      agentDurationMs.value = completeEvent.total_duration_ms;
    }
  }
}, { deep: true, immediate: true });


// A steer boundary stops local animation without completing or folding the task.
// A run awaiting input keeps its steps in the timeline: the card it waits on
// must stay in view rather than fold into the collapsed steps.
const isConversationDone = computed(
  () => isAssistantTurnComplete(props.session) && !isAwaitingInput(props.session),
);
const timelineCompleted = useDeferredTimelineCompletion(isConversationDone, readingHistory);
const isSegmentDone = computed(() => Boolean(props.session?.steerForked) || isConversationDone.value);
const collaborationWait = computed(() => collaborationWaitState(eventStream.value, isSegmentDone.value));
const childActivity = computed(() => props.ragMode ? undefined : collaborationActivity(eventStream.value, props.session.collaborationStatus, isSegmentDone.value));

const streamingMermaidSvgCache = ref<string[]>([]);
useStreamingHeightFloor(rootElement, computed(() => !isSegmentDone.value));
let streamingMermaidRenderTask: Promise<void> | null = null;

const activeAnswerMarkdown = computed(() => {
  const stream = eventStream.value;
  if (!stream?.length) return '';
  const answers = stream.filter((e: any) => e.type === 'answer' && !e.superseded);
  const active = answers.find((e: any) => !e.done) ?? answers[answers.length - 1];
  return typeof active?.content === 'string' ? active.content : '';
});

// The answer event whose text is currently streaming. The template renders the
// smoothed typewriter text for this event and the raw content for any others.
const activeAnswerEventRef = computed(() => {
  const stream = eventStream.value;
  if (!stream?.length) return null;
  const answers = stream.filter((e: any) => e.type === 'answer' && !e.superseded);
  return answers.find((e: any) => !e.done) ?? answers[answers.length - 1] ?? null;
});

// Smooth the streamed answer into a steady typewriter cadence (shared with the
// non-Agent markdown path). History reloads arrive already complete and snap to
// full instead of replaying.
const { displayed: typedAnswer } = useTypewriter(
  () => activeAnswerMarkdown.value,
  () => isSegmentDone.value,
);

const cacheStreamingMermaidSvg = async () => {
  const codes = extractMermaidCodes(activeAnswerMarkdown.value);
  if (codes.length <= streamingMermaidSvgCache.value.length) return;

  if (!streamingMermaidRenderTask) {
    streamingMermaidRenderTask = (async () => {
      streamingMermaidSvgCache.value = await appendMermaidSvgCache(
        extractMermaidCodes(activeAnswerMarkdown.value),
        streamingMermaidSvgCache.value,
        'mermaid-agent-stream',
      );
    })().finally(() => {
      streamingMermaidRenderTask = null;
    });
  }

  await streamingMermaidRenderTask;

  if (extractMermaidCodes(activeAnswerMarkdown.value).length > streamingMermaidSvgCache.value.length) {
    await cacheStreamingMermaidSvg();
  }
};

watch(isSegmentDone, (done) => {
  if (!done) {
    streamingMermaidSvgCache.value = [];
    streamingMermaidRenderTask = null;
  }
});

watch(streamingMermaidSvgCache, () => {
  nextTick(() => refreshMarkdownEnhancements(rootElement.value));
});

watch(activeAnswerMarkdown, () => {
  void cacheStreamingMermaidSvg();
});

// When the turn finishes, clear the failed-fetch cooldown and re-hydrate once.
// Files referenced mid-stream (e.g. exported images) may only become available
// at completion; throttling stops the chunk-by-chunk 404 spam during streaming,
// and this final pass guarantees they load without waiting out the cooldown.
//
// Gate this on the typewriter having fully revealed the answer: when done flips,
// the smoothed text may still be catching up, so the <img> tag is not in the DOM
// yet. Hydrating too early would find nothing and leave a permanent placeholder
// (until a manual reload). Waiting for full reveal guarantees the image exists.
const answerFullyRendered = computed(
  () =>
    !props.session?.steerForked &&
    isSegmentDone.value &&
    typedAnswer.value.length >= activeAnswerMarkdown.value.length,
);
useProtectedImageRecovery(() => rootElement.value, () => protectedFileAccess.value,
  () => !props.session?.persistence_error && answerFullyRendered.value);
watch(answerFullyRendered, (ready) => {
  emit('render-complete-change', ready);
  if (!ready) return;
  nextTick(async () => {
    await enhanceMarkdownContainer(rootElement.value);
  });
}, { immediate: true });

const wasUserStopped = computed(() => eventStream.value.some((e: any) => e.type === 'stop'));

// Whether any currently visible step is actively pending (a running tool, or a
// blocking approval/OAuth prompt). A pending step shimmers on its own, so we
// don't stack a placeholder on top of it.
const hasPendingStreamingActivity = computed(() => {
  return displayEvents.value.some((event: any) => {
    if (!event) return false;
    if (event.pending === true) return true;
    if (
      event.type === 'thinking' &&
      (event.thinking === true || isThinkingActive(event.event_id))
    ) {
      return true;
    }
    return isUnresolvedCollaborationPrompt(event);
  });
});

// Before any answer text appears, keep a native timeline placeholder whenever
// nothing is currently pending. This covers both the initial wait (no events
// yet) and the gap between rounds — the previous tool finished but the model
// has not emitted the next step/answer — which would otherwise show a static,
// feedback-less timeline. Once a real pending step exists it carries its own
// shimmer, and once answer text starts the stream itself is enough feedback.
const showAgentActivityIndicator = computed(() => {
  if (isSegmentDone.value) return false;
  if (props.ragMode || hasAnswerStarted.value) return false;
  if (collaborationWait.value === 'waiting') return false;
  return !hasPendingStreamingActivity.value;
});

const isStreamingTimelineEvent = (event: any): boolean => {
  return !isConversationDone.value && event?.type && event.type !== 'answer';
};

const showStreamingTimeline = computed(() => {
  return displayEvents.value.some((event: any) => isStreamingTimelineEvent(event)) || showAgentActivityIndicator.value || Boolean(childActivity.value);
});

const lastStreamingTimelineEventIndex = computed(() => {
  if (isConversationDone.value) return -1;
  for (let i = timelineEvents.value.length - 1; i >= 0; i -= 1) {
    if (isStreamingTimelineEvent(timelineEvents.value[i])) return i;
  }
  return -1;
});

// Whether a completed answer with content is rendered (its toolbar hosts the
// request-info button inline, so the standalone toolbar should not duplicate it)
const hasDoneAnswerContent = computed(() => {
  const stream = eventStream.value;
  if (!stream || stream.length === 0) return false;
  return stream.some(
    (e: any) => e.type === 'answer' && e.done && e.content && e.content.trim()
  );
});

// Find the final content to display (last thinking or answer)
const finalContent = computed(() => {
  const stream = eventStream.value;
  if (!stream || stream.length === 0) {
    return null;
  }

  if (!isSegmentDone.value) {
    return null;
  }

  // Check if there's a (non-superseded) answer event with content. Superseded
  // preambles carry content too, but they were retracted into the steps and are
  // not the final answer, so they must not count here.
  const answerEvents = stream.filter((e: any) => e.type === 'answer' && !e.superseded);
  const hasAnswerContent = answerEvents.some((e: any) => e.content && e.content.trim());

  if (hasAnswerContent) {
    return { type: 'answer' };
  }

  // Do NOT fall back to re-rendering the last thinking event when the
  // intermediate-steps tree already shows it — that would duplicate the
  // thinking card below the tree. The fallback is only meaningful for
  // legacy conversations where the tree is absent. Also skip for
  // user-stopped conversations which have no final answer to fall back to.
  if (shouldShowCollapsedSteps.value) {
    return null;
  }
  const wasStopped = stream.some((e: any) => e.type === 'stop');
  if (wasStopped) {
    return null;
  }

  // Fallback: if no answer content (e.g. the model ended with only reasoning),
  // use last thinking as final content
  const thinkingEvents = stream.filter((e: any) => e.type === 'thinking' && e.content && e.content.trim());
  if (thinkingEvents.length > 0) {
    const lastThinking = thinkingEvents[thinkingEvents.length - 1];
    const doneAnswer = answerEvents.find((e: any) => e.done === true);
    return {
      type: 'thinking',
      event_id: lastThinking.event_id,
      showAnswerToolbar: !!doneAnswer
    };
  }

  return null;
});

// Count intermediate steps (after merging consecutive thinking events, matching what user sees in tree)
const intermediateStepsCount = computed(() => {
  if (!hasAnswerStarted.value && !isSegmentDone.value && !hasCollaborationTasks.value) return 0;
  // Count only thinking and tool_call events (exclude plan_task_change, etc.);
  // a question card stands in for its ask_user call.
  return intermediateEvents.value.filter(
    (e: any) => e.type === 'thinking' || e.type === 'progress' || e.type === 'tool_call' || e.type === 'child_task' || e.type === 'agent_prompt_required'
  ).length;
});

// Number of reasoning rounds (thinking cards) and tool invocations. We report
// these separately instead of summing them into one opaque "step" count, which
// over-counts what the user perceives as agent loops (a single loop emits one
// thinking card plus its tool calls).
const reasoningRoundsCount = computed(() => {
  if (!hasAnswerStarted.value && !isSegmentDone.value && !hasCollaborationTasks.value) return 0;
  return intermediateEvents.value.filter((e: any) => e.type === 'thinking').length;
});

const toolCallsCount = computed(() => {
  if (!hasAnswerStarted.value && !isSegmentDone.value && !hasCollaborationTasks.value) return 0;
  return countToolCalls(eventStream.value);
});

const intermediateStepsSummary = computed(() => {
  if (!eventStream.value) {
    return '';
  }

  const rounds = reasoningRoundsCount.value;
  const tools = toolCallsCount.value;
  const elapsed = agentDurationMs.value;

  const parts: string[] = [];
  if (rounds > 0) {
    parts.push(t('agent.reasoningRounds', { rounds }));
  }
  if (tools > 0) {
    parts.push(t('agent.toolCalls', { tools }));
  }
  // Fallback to a generic step count if neither bucket has anything (shouldn't
  // normally happen once the tree is shown).
  if (parts.length === 0) {
    parts.push(t('agent.stepsCompleted', { steps: intermediateStepsCount.value }));
  }

  if (elapsed > 0) {
    parts.push(t('agent.durationSuffix', { duration: formatDuration(elapsed) }));
  }

  return parts.join(t('agent.stepSummarySeparator'));
});

// HTML version of intermediate steps summary with colored numbers
const intermediateStepsSummaryHtml = computed(() => {
  return intermediateStepsSummary.value;
});

// Should show the collapsed steps indicator (tree root). Collapse ONLY once the
// conversation is done. RAG quick-answer mode never shows the tool tree —
// intermediate progress is handled by RagPipelineProgress and disappears once
// references or the answer arrive.
const shouldShowCollapsedSteps = computed(() => {
  if (props.ragMode) return false
  const hasSteps = intermediateStepsCount.value > 0;
  return hasSteps && timelineCompleted.value;
});

// Once the steps collapse, the memory row travels with them into the tree —
// showing it here as well would leave two rows saying the same thing. In
// quick-answer mode the pipeline component owns the timeline and its memory row.
const showMemoryRow = computed(
  () => !props.ragMode && hasMemory.value && !shouldShowCollapsedSteps.value,
);

// Memory leads the timeline, so it is only the last node while nothing has
// followed it yet — and a lone node has no trunk line to draw below it.
const memoryIsLast = computed(
  () => lastStreamingTimelineEventIndex.value === -1 && !showAgentActivityIndicator.value && !childActivity.value,
);

// Check if event is a "deep thinking" type (either streaming thinking or thinking tool call)
const isThinkingLikeEvent = (event: any): boolean => {
  if (event.type === 'thinking') return true;
  if (event.type === 'tool_call' && event.tool_name === 'thinking') return true;
  return false;
};

// Extract thinking content from an event
const getThinkingContent = (event: any): string => {
  if (event.type === 'thinking') return event.content || '';
  if (event.type === 'tool_call' && event.tool_name === 'thinking') {
    return event.tool_data?.thought || event.output || '';
  }
  return '';
};

// Get a short summary snippet from thinking content for display in the header
const getThinkingSummary = (event: any): string => {
  const content = getThinkingContent(event);
  if (!content) return '';
  const cleaned = sanitizeForDisplay(content)
    .replace(/^#+\s+/gm, '')
    .replace(/\*\*/g, '')
    .replace(/\*/g, '')
    .replace(/`/g, '')
    .replace(/\n+/g, ' ')
    .trim();
  if (cleaned.length <= 50) return cleaned;
  return cleaned.slice(0, 50) + '...';
};

// Helper: build the full result list with plan_task_change injections and thinking merging
const buildFullEventList = (stream: any[]) => {
  // An ask_user call is shown by its card; its tool row would repeat it.
  const askedCalls = new Set(
    stream
      .filter((e: any) => e?.type === 'agent_prompt_required' && e.tool_call_id)
      .map((e: any) => e.tool_call_id),
  );
  // Retain tool boundaries until reasoning and progress have been associated.
  const validStream = stream.filter((e: any) => e && typeof e === 'object' && e.type);
  let lastTask: string | null = null;
  const result: any[] = [];

  for (let i = 0; i < validStream.length; i++) {
    const event = validStream[i];
    if (event.type === 'tool_call' && event.tool_name === 'todo_write' && event.tool_data?.task) {
      const currentTask = event.tool_data.task;
      if (lastTask === null || currentTask !== lastTask) {
        result.push({
          type: 'plan_task_change',
          task: currentTask,
          event_id: `plan-task-change-${event.tool_call_id || i}`,
          timestamp: event.timestamp || Date.now()
        });
      }
      lastTask = currentTask;
    }

    // Merge consecutive thinking-like events
    if (isThinkingLikeEvent(event) && result.length > 0) {
      const prev = result[result.length - 1];
      if (isThinkingLikeEvent(prev)) {
        const prevContent = prev._mergedContent || getThinkingContent(prev);
        const curContent = getThinkingContent(event);

        // Deduplicate: when a tool_call thinking event's thought content was
        // already delivered via streaming thinking events (same text), skip it.
        if (curContent && prevContent && prevContent.includes(curContent)) {
          continue;
        }
        if (curContent && prevContent && curContent.includes(prevContent)) {
          // Current fully contains previous — replace instead of appending
          result[result.length - 1] = {
            type: 'thinking',
            event_id: prev.event_id,
            content: curContent,
            thinking: prev.thinking || event.thinking,
            timestamp: prev.timestamp,
            _mergedContent: curContent,
          };
          continue;
        }

        // Normal merge: combine non-overlapping content
        const merged = [prevContent, curContent].filter(Boolean).join('\n\n');
        result[result.length - 1] = {
          type: 'thinking',
          event_id: prev.event_id,
          content: merged,
          thinking: prev.thinking || event.thinking,
          timestamp: prev.timestamp,
          _mergedContent: merged,
        };
        continue;
      }
    }

    result.push(event);
  }

  // Progress is the visible label; the preceding reasoning remains expandable.
  // This projection never changes the stored event types or final answers.
  const folded = collaborationTimeline(foldProgressIntoThinking(result), props.session.collaborationStatus, isSegmentDone.value).filter(
    (e: any) =>
      !(e.type === 'tool_call' && askedCalls.has(e.tool_call_id)),
  );

  // Drop thinking cards that are entirely empty (no title and no body). Some
  // models emit "\n\n" before a tool call (e.g. qwen3 blank lines between
  // [assistant] and tool_calls), which would otherwise show an empty "思考"
  // card. Keep cards that carry a title (a relocated preamble) even with no
  // reasoning body.
  return groupProgressUpdates(folded.filter((e: any) => {
    if (e.type !== 'thinking') return true;
    const content = typeof e.content === 'string' ? e.content : '';
    const title = typeof e.title === 'string' ? e.title : '';
    return content.trim().length > 0 || title.trim().length > 0;
  }));
};

// IDs of thinking events that should NOT be rendered in the intermediate-
// steps tree because their content is already shown as the final answer.
// Two cases produce duplicates:
//   1. `promotedThinkingEventId` — agent loop ended via natural-stop with
//      no answer event at all; we promote the trailing thinking into a
//      virtual answer card (see displayEvents) and must hide the source
//      thinking from the tree.
//   2. Natural-stop path on the backend streams answer chunks as thought
//      events first, then re-emits the *same* content as one big answer
//      event. The merged thinking event in the tree would duplicate the
//      answer card, so detect content-equivalence and hide it.
const hiddenThinkingEventIds = computed<Set<string>>(() => {
  const hidden = new Set<string>();
  const stream = eventStream.value;
  if (!stream || !Array.isArray(stream)) return hidden;

  // Case 1: trailing thinking promoted to answer (no answer events present).
  const final = finalContent.value;
  if (final && final.type === 'thinking') {
    const hasRealAnswer = stream.some(
      (e: any) => e.type === 'answer' && !e.superseded && e.content && e.content.trim()
    );
    if (!hasRealAnswer && final.event_id) {
      hidden.add(final.event_id);
    }
  }

  // Case 2: natural-stop duplicates — answer events carry the same content
  // already streamed as thinking chunks. Compare merged thinking events
  // against the concatenated answer content and hide on match. Superseded
  // preambles are excluded: they are the retracted tool-round narration, not
  // the final answer, and are intentionally shown in the steps as titles.
  const answerContent = stream
    .filter((e: any) => e.type === 'answer' && !e.superseded && e.content)
    .map((e: any) => e.content)
    .join('');
  if (answerContent.trim()) {
    const merged = buildFullEventList(stream);
    for (const e of merged) {
      if (e.type !== 'thinking' || !e.event_id) continue;
      if (hidden.has(e.event_id)) continue;
      // Hide a step card that duplicates the final answer. Match the body, or a
      // title-only card (a relocated preamble) whose title equals the answer —
      // but keep cards that still carry a distinct reasoning body so the
      // reasoning stays visible.
      const bodyMatches = e.content && thinkingEqualsAnswer(e.content, answerContent);
      const titleOnlyMatches = e.title && !(e.content && e.content.trim()) &&
        thinkingEqualsAnswer(e.title, answerContent);
      if (bodyMatches || titleOnlyMatches) {
        hidden.add(e.event_id);
      }
    }
  }

  return hidden;
});

// Intermediate events (tree children: everything except answer)
const intermediateEvents = computed(() => {
  const stream = eventStream.value;
  if (!stream || !Array.isArray(stream)) return [];
  const result = buildFullEventList(stream);
  const hidden = hiddenThinkingEventIds.value;
  return result.filter((e: any) => {
    if (e.type === 'answer' || e.type === 'agent_complete') return false;
    if (hideApprovalFromTimeline(e)) return false;
    // Mid-run injected user messages render as normal user bubbles in the
    // message list, not inside the steps tree — the tree template has no
    // branch for this type and would otherwise emit an empty node.
    if (e.type === 'user_message_injected') return false;
    if (e.type === 'thinking' && e.event_id && hidden.has(e.event_id)) return false;
    return true;
  });
});

// Keep reasoning in the same compact timeline as tool calls. The template
// auto-expands the active reasoning event and folds it again once a tool or
// answer follows, so tool activity remains the primary structure.
const visibleIntermediateEvents = computed(() => attachReasoningToTools(intermediateEvents.value, canAttachReasoning));

// A thought still streaming or held open by the reader keeps its own row.
const canAttachReasoning = (event: any): boolean =>
  event.thinking !== true && !isThinkingActive(event.event_id) && !isEventExpanded(event.event_id);

// Events to display (non-tree: before answer starts show all, after answer starts show only answer)
const displayEvents = computed(() => {
  const stream = eventStream.value;
  if (!stream || !Array.isArray(stream)) {
    return [];
  }

  const result = buildFullEventList(stream).filter(
    // Injected user messages render as normal user bubbles in the message
    // list — never inside the agent timeline (the template has no branch for
    // the type and would render an empty card).
    (e: any) => e.type !== 'user_message_injected' && !hideApprovalFromTimeline(e),
  );

  // Quick-answer RAG: pipeline steps (including attachment prep) live in
  // RagPipelineProgress; this component only renders the answer stream.
  if (props.ragMode) {
    return result.filter((e: any) => e.type === 'answer');
  }

  // Keep the active reasoning event inline with tool activity. It uses the same
  // compact timeline card and is auto-collapsed when a tool or answer follows.
  if (!timelineCompleted.value) {
    return result;
  }

  // All completed steps, including child task entry points, belong to the
  // collapsible timeline. Only the final answer remains outside it.
  const foregroundEvents = result.filter((e: any) => e.type === 'answer');
  if (foregroundEvents.length > 0) {
    return foregroundEvents;
  }

  // If the intermediate-steps tree is active, all thinking/tool_call events
  // are already rendered there. Showing anything else here would duplicate
  // them. This covers both the user-stopped case and any completion path
  // that didn't produce an answer event.
  if (shouldShowCollapsedSteps.value) {
    return [];
  }

  // Fallback: if no answer events, show last thinking (legacy compatibility)
  const final = finalContent.value;
  if (!final) {
    return result;
  }

  if (final.type === 'thinking') {
    // The agent loop ended via natural-stop (the model wrote its answer as
    // free text). Synthesize a virtual
    // `answer` event from the trailing thinking content so it renders with
    // the answer card UI (expanded markdown + copy/add toolbar) rather than
    // the collapsed "思考" card. The original thinking event is still in
    // the intermediate-steps tree when applicable.
    const thinking = result.find((e: any) =>
      e.type === 'thinking' && e.event_id === final.event_id
    );
    if (!thinking || !thinking.content) return result;
    return [{
      type: 'answer',
      event_id: thinking.event_id,
      content: thinking.content,
      done: true,
      _promoted_from_thinking: true,
    }];
  }

  return result;
});

const isPageLinkEvent = (event: any): boolean =>
  event?.type === 'tool_call' && (event.tool_name === 'open_page' || event.tool_name === 'view_page') && !event.pending &&
  event.success !== false && isAssistantPageLink(event.tool_data);

// Once the steps fold away, the page buttons move under the final answer:
// they are what the user acts on next.
const pinnedAnswerEvent = computed(() => {
  if (!isConversationDone.value) return null;
  const events = displayEvents.value;
  for (let i = events.length - 1; i >= 0; i--) {
    if (events[i]?.type === 'answer') return events[i];
  }
  return null;
});

// Use the same terminal answer for the timeline and the limit notice.
const truncatedAnswer = computed(() => {
  const answer = pinnedAnswerEvent.value;
  if (wasUserStopped.value || !answer?.done || answer.superseded || answer.intermediate_answer) return null;
  return answer.truncated === true && answer.content?.trim() ? answer : null;
});

const pinnedPageLinks = computed(() => {
  if (!pinnedAnswerEvent.value) return [];
  return eventStream.value.filter(isPageLinkEvent);
});

const showPageLinkInStep = (event: any): boolean =>
  isPageLinkEvent(event) && pinnedPageLinks.value.length === 0;

const isPageEditEvent = (event: any): boolean =>
  event?.type === 'tool_call' && event.tool_name === 'fill_page' && !event.pending &&
  event.success !== false && Array.isArray(event.tool_data?.applied) && !!event.tool_call_id;

// What the assistant typed is still unsaved, so its card stays in view with
// the page buttons.
const pinnedPageEdits = computed(() => {
  if (!pinnedAnswerEvent.value) return [];
  return eventStream.value.filter(isPageEditEvent);
});

const showPageEditInStep = (event: any): boolean =>
  isPageEditEvent(event) && pinnedPageEdits.value.length === 0;

const isPageReadEvent = (event: any): boolean =>
  event?.type === 'tool_call' && (event.tool_name === 'read_page' || event.tool_name === 'select_tab') &&
  !event.pending && event.success !== false && !!event.tool_data?.location;

// Get unique key for event
const getEventKey = (event: any, index: number): string => {
  if (!event) return `event-${index}`;
  if (event.event_id) return `event-${event.event_id}`;
  // Prompt cards carry the tool_call_id of the call they block, so they are
  // keyed by their own id to stay distinct from that call's row.
  if (event.type === 'tool_approval_required' && event.pending_id) {
    return `approval-${event.pending_id}`;
  }
  if (event.type === 'mcp_oauth_required' && event.pending_id) {
    return `mcp-oauth-${event.pending_id}`;
  }
  if (event.type === 'agent_prompt_required' && event.pending_id) {
    return `prompt-${event.pending_id}`;
  }
  if (event.tool_call_id) return `tool-${event.tool_call_id}`;
  return `event-${index}-${event.type || 'unknown'}`;
};

const timelineEvents = computed(() => attachReasoningToTools(displayEvents.value, canAttachReasoning));

// Long runs keep only their latest steps in view; anything still waiting on
// the agent or the user stays out of the fold.
const isStickyStep = (event: any): boolean =>
  event.pending === true ||
  event.type === 'child_task' ||
  isUnresolvedCollaborationPrompt(event) ||
  (event.type === 'thinking' && (event.thinking === true || isThinkingActive(event.event_id)));

const earlierStepTargets = computed(() => earlierStepKeys(
  timelineEvents.value.map((event: any, index: number) => ({
    key: getEventKey(event, index),
    step: isStreamingTimelineEvent(event),
    sticky: isStickyStep(event),
  })),
));

const earlierStepsExpanded = ref(false);
const foldedStepKeys = ref<Set<string>>(new Set());
// Folding more rows under a reader would pull the text they are reading upward.
watch([earlierStepTargets, readingHistory], ([targets, reading]) => {
  if (!reading && !earlierStepsExpanded.value) foldedStepKeys.value = new Set(targets);
}, { immediate: true });
watch(earlierStepsExpanded, (expanded) => {
  foldedStepKeys.value = expanded ? new Set() : new Set(earlierStepTargets.value);
});

const earlierStepsCount = computed(() =>
  earlierStepsExpanded.value ? earlierStepTargets.value.length : foldedStepKeys.value.size,
);

const toggleIntermediateSteps = () => {
  showIntermediateSteps.value = !showIntermediateSteps.value;
  nextTick(async () => {
    if (rootElement.value) {
      await hydrateProtectedFileImages(rootElement.value, protectedFileAccess.value);
    }
  });
};

const toggleEvent = (eventId: string) => {
  if (expandedEvents.value.has(eventId)) {
    expandedEvents.value.delete(eventId);
  } else {
    expandedEvents.value.add(eventId);
  }
};

const handleActionHeaderClick = (event: any) => {
  if (canOpenToolReferences(event)) {
    openToolReferences(event);
    return;
  }
  if (hasExpandableResults(event) && event.tool_call_id) {
    toggleEvent(event.tool_call_id);
  }
};

const handleActionCardClick = (event: any) => {
  if (!canOpenToolReferences(event)) return;
  openToolReferences(event);
};

const isReferenceDrawerTool = (toolName?: string | null): boolean =>
  isMcpTool(toolName) ||
  WIKI_EDIT_TOOL_NAMES.has(String(toolName || '')) ||
  WIKI_ISSUE_TOOL_NAMES.has(String(toolName || '')) ||
  toolName === 'search_knowledge' ||
  toolName === 'knowledge_search' ||
  toolName === 'web_search' ||
  toolName === 'web_fetch' ||
  toolName === 'grep_chunks' ||
  toolName === 'read_document' ||
  toolName === 'list_knowledge_chunks' ||
  toolName === 'wiki_search' ||
  toolName === 'wiki_read_page' ||
  toolName === 'wiki_read_source_doc';

const hasExpandableResults = (event: any): boolean => {
  if (isReferenceDrawerTool(event?.tool_name)) return false;
  // Its card is the result.
  if ((event?.tool_name === 'open_page' || event?.tool_name === 'view_page') && event.success !== false) return false;
  if (event?.tool_name === 'fill_page' && event.success !== false) return false;
  // The snapshot is page text for the model, not something to read here.
  if ((event?.tool_name === 'read_page' || event?.tool_name === 'select_tab') && event.success !== false) return false;
  return hasResults(event);
};

const hasActionResult = (event: any): boolean => canOpenToolReferences(event) || hasExpandableResults(event);

// Check if search/grep tools have results
const hasResults = (event: any): boolean => {
  if (!event || !event.tool_data) return true; // Default to true for other tools

  const toolName = event.tool_name;

  // For knowledge search tools
  if (toolName === 'search_knowledge' || toolName === 'knowledge_search') {
    const count = event.tool_data.results?.length || event.tool_data.count || 0;
    return count > 0;
  }

  // For web search tools
  if (toolName === 'web_search') {
    const count = event.tool_data.results?.length || event.tool_data.count || 0;
    return count > 0;
  }

  // For grep tools
  if (toolName === 'grep_chunks') {
    const totalMatches = event.tool_data.total_matches || 0;
    const resultCount = event.tool_data.result_count || 0;
    return totalMatches > 0 || resultCount > 0;
  }

  // read_document (and legacy list_knowledge_chunks): summary is inline below
  // the header (no expandable body)
  if (toolName === 'read_document' || toolName === 'list_knowledge_chunks') {
    return false;
  }

  // Attachment parsing and image analysis: compact inline status only
  if (toolName === 'attachment_parsing' || toolName === 'image_analysis') {
    return false;
  }

  // For other tools, always allow expansion
  return true;
};

// Delegated handlers for span-based citation clicks/keyboard
const handleCitationActivate = (el: HTMLElement) => {
  const url = parseCitationURL(el.getAttribute('data-url'))?.href;
  if (!url || openReferencesDrawer({ url })) return;

  const { runtime } = window as Window & { runtime?: { BrowserOpenURL?: (url: string) => void } };
  if (runtime?.BrowserOpenURL) {
    runtime.BrowserOpenURL(url);
  } else {
    // noopener may return null even when the tab opened successfully.
    window.open(url, '_blank', 'noopener,noreferrer');
  }
};

const getKbIdForWiki = (slug: string): string => {
  if (route.params.kbId) return route.params.kbId as string;

  // The backend ships `found_kbs` as a map<slug, string[]> — a single slug can
  // legitimately resolve to more than one KB when multiple wiki KBs are in
  // scope. For navigation we just pick the first one; cross-KB disambiguation
  // (if ever needed) can layer on top. We also defensively handle the legacy
  // string shape in case older tool outputs are still cached in a session.
  const pickKbId = (v: unknown): string => {
    if (!v) return '';
    if (typeof v === 'string') return v;
    if (Array.isArray(v)) {
      for (const item of v) {
        if (typeof item === 'string' && item) return item;
      }
    }
    return '';
  };

  // Try to extract from agent event stream (retrieval pipeline). Walk
  // backwards so we prefer the most recent tool call's mapping.
  if (props.session?.agentEventStream) {
    for (let i = props.session.agentEventStream.length - 1; i >= 0; i--) {
      const event = props.session.agentEventStream[i];
      const foundKbs = event?.tool_data?.found_kbs;
      if (event.type === 'tool_call' && foundKbs) {
        const hit = pickKbId(foundKbs[slug]);
        if (hit) return hit;
      }
    }
  }

  // Fallbacks
  const selectedKbs = settingsStore.getSelectedKnowledgeBases();
  if (selectedKbs && selectedKbs.length > 0) return selectedKbs[0];

  if (authStore.knowledgeBases && authStore.knowledgeBases.length > 0) {
    return authStore.knowledgeBases[0].id;
  }

  return '';
};

const onRootClick = (e: Event) => {
  const target = e.target as HTMLElement;
  if (!target) return;

  // Inline artifact card -> open the drawer straight on that file's preview.
  const artifactIndex = artifactIndexFromEventTarget(target);
  if (artifactIndex !== null) {
    e.preventDefault();
    e.stopPropagation();
    openArtifactDrawer(artifactIndex);
    return;
  }

  // Handle image clicks -> open preview (only for images inside markdown/answer content, not icons)
  if (target.tagName === 'IMG') {
    const imgEl = target as HTMLImageElement;
    if (imgEl.closest('.markdown-content') || imgEl.closest('.answer-content')) {
      const src = imgEl.getAttribute('src');
      if (src) {
        e.preventDefault();
        e.stopPropagation();
        openImagePreview(src);
        return;
      }
    }
  }

  // Handle web citation clicks
  const webEl = target.closest?.('.citation-web') as HTMLElement | null;
  if (webEl && webEl.getAttribute('data-url')) {
    e.preventDefault();
    handleCitationActivate(webEl);
    return;
  }

  // Handle KB citation clicks -> open references drawer when available
  const kbEl = target.closest?.('.citation-kb') as HTMLElement | null;
  if (kbEl && kbEl.getAttribute('data-chunk-id')) {
    e.preventDefault();
    e.stopPropagation();
    const rawChunkId = kbEl.getAttribute('data-chunk-id') || '';
    const title = kbEl.getAttribute('data-doc') || '';
    const kbId = kbEl.getAttribute('data-kb-id') || '';
    const chunkId =
      resolveCitationChunkId(
        rawChunkId,
        { doc: title, kbId },
        getReferencesForDrawer(),
      ) || rawChunkId;
    if (openReferencesDrawer({
      chunkId,
      documentTitle: title,
      knowledgeBaseId: kbId,
      anchorText: citationAnchorText(kbEl),
      openSource: !props.embeddedMode,
    })) {
      return;
    }
    // /platform/... needs an admin login; embed visitors would only hit the
    // /login redirect, so keep them out of the fallback jump.
    if (kbId && !props.embeddedMode) {
      try {
        openRouteInNewTab(`/platform/knowledge-bases/${kbId}`);
      } catch (error) {
        console.error('Failed to navigate to knowledge base:', error);
      }
    }
    return;
  }

  const entityEl = target.closest?.(`.${WEKNORA_ENTITY_LINK_CLASS}`) as HTMLElement | null;
  if (entityEl) {
    e.preventDefault();
    e.stopPropagation();
    void openWeKnoraEntity(entityEl);
    return;
  }

  // Handle wiki link clicks -> navigate to KB wiki browser page
  const wikiEl = target.closest?.('.citation-wiki') as HTMLElement | null;
  if (wikiEl && wikiEl.getAttribute('data-slug')) {
    e.preventDefault();
    e.stopPropagation();
    const slug = wikiEl.getAttribute('data-slug');

    // Determine the relevant KB ID
    const kbId = getKbIdForWiki(slug || '');

    if (kbId && slug) {
      openWikiDrawer(kbId, slug);
    } else {
      MessagePlugin.warning(t('agentStream.citation.noKbForWiki'));
    }
    return;
  }

  // Handle generic a clicks (especially in Wails desktop)
  const aEl = target.closest?.('a') as HTMLAnchorElement | null;
  // @ts-ignore
  if (aEl && aEl.href && window.runtime && window.runtime.BrowserOpenURL) {
    if (aEl.href.startsWith('http://') || aEl.href.startsWith('https://')) {
      e.preventDefault();
      // @ts-ignore
      window.runtime.BrowserOpenURL(aEl.href);
      return;
    }
  }
};

const onRootKeydown = (e: KeyboardEvent) => {
  const target = e.target as HTMLElement;
  if (!target) return;

  const artifactIndex = artifactIndexFromEventTarget(target);
  if (artifactIndex !== null) {
    if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault();
      openArtifactDrawer(artifactIndex);
    }
    return;
  }

  // Handle web citation keyboard
  const webEl = target.closest?.('.citation-web') as HTMLElement | null;
  if (webEl) {
    if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault();
      handleCitationActivate(webEl);
    }
    return;
  }

  // Handle KB citation keyboard -> navigate to KB detail
  const kbEl = target.closest?.('.citation-kb') as HTMLElement | null;
  if (kbEl) {
    if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault();
      const rawChunkId = kbEl.getAttribute('data-chunk-id') || '';
      const title = kbEl.getAttribute('data-doc') || '';
      const kbId = kbEl.getAttribute('data-kb-id') || '';
      const chunkId =
        resolveCitationChunkId(
          rawChunkId,
          { doc: title, kbId },
          getReferencesForDrawer(),
        ) || rawChunkId;
      if (openReferencesDrawer({
        chunkId,
        documentTitle: title,
        knowledgeBaseId: kbId,
        anchorText: citationAnchorText(kbEl),
        openSource: !props.embeddedMode,
      })) {
        return;
      }
      // /platform/... needs an admin login; embed visitors would only hit the
      // /login redirect, so keep them out of the fallback jump.
      if (kbId && !props.embeddedMode) {
        try {
          openRouteInNewTab(`/platform/knowledge-bases/${kbId}`);
        } catch (error) {
          console.error('Failed to navigate to knowledge base:', error);
        }
      }
    }
    return;
  }

  const entityEl = target.closest?.(`.${WEKNORA_ENTITY_LINK_CLASS}`) as HTMLElement | null;
  if (entityEl) {
    if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault();
      void openWeKnoraEntity(entityEl);
    }
    return;
  }

  // Handle wiki citation keyboard -> navigate to KB wiki browser
  const wikiEl = target.closest?.('.citation-wiki') as HTMLElement | null;
  if (wikiEl) {
    if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault();
      const slug = wikiEl.getAttribute('data-slug');

      const kbId = getKbIdForWiki(slug || '');

      if (kbId && slug) {
        openWikiDrawer(kbId, slug);
      } else {
        MessagePlugin.warning(t('agentStream.citation.noKbForWiki'));
      }
    }
    return;
  }
};

onMounted(() => {
  nextTick(async () => {
    const root = rootElement.value;
    if (!root) return;
    root.addEventListener('click', onRootClick, true);
    const keydownListener: EventListener = (evt: Event) => onRootKeydown(evt as KeyboardEvent);
    (root as any).__citationKeydown__ = keydownListener;
    root.addEventListener('keydown', keydownListener, true);
    rebindCitations();
    await hydrateProtectedFileImages(rootElement.value, protectedFileAccess.value);
    await hydrateArtifactImages(rootElement.value, artifactRefContext.value);
  });
});

onBeforeUnmount(() => {
  const root = rootElement.value;
  if (!root) return;
  root.removeEventListener('click', onRootClick, true);
  const keydownListener: EventListener | undefined = (root as any).__citationKeydown__;
  if (keydownListener) {
    root.removeEventListener('keydown', keydownListener, true);
    delete (root as any).__citationKeydown__;
  }
});

onUpdated(() => {
  nextTick(async () => {
    rebindCitations();
    // Hydrate protected-file images (e.g. local:// exports) as soon as the
    // typewriter reveals their <img> into the DOM, so they show in real time
    // mid-stream instead of waiting for the turn to finish. Hydration is cheap
    // and idempotent: blob results are cached per URL, in-flight fetches are
    // de-duped, and failures back off for a cooldown — so a not-yet-ready file
    // simply retries later (and the answerFullyRendered pass is the backstop).
    await hydrateProtectedFileImages(rootElement.value, protectedFileAccess.value);
    await hydrateArtifactImages(rootElement.value, artifactRefContext.value);
  });
});

// 自定义渲染器 - 支持 Mermaid
const agentRenderer = new marked.Renderer();
agentRenderer.code = createMermaidCodeRenderer('mermaid-agent');

// Files the agent generated in its sandbox carry the same `resource://` handle
// as any other stored file, so they are matched against this reply's artifacts
// before marked's default <img>. Everything else — including a handle that
// belongs to a knowledge-base image rather than to this reply — keeps the
// default output, which protectProviderImageSrcInHTML still rewrites.
const defaultImageRenderer = new marked.Renderer().image;
agentRenderer.image = function agentImageRenderer(token) {
  const artifactHtml = renderArtifactReference({
    href: token.href || '',
    alt: token.text || '',
    artifacts: artifactList.value,
    labels: artifactRefLabels.value,
    context: artifactRefContext.value,
    streaming: !isSegmentDone.value,
  });
  if (artifactHtml !== null) return artifactHtml;
  return defaultImageRenderer.call(this, token);
};

installArtifactLinkRenderer(agentRenderer, () => ({
  artifacts: artifactList.value,
  labels: artifactRefLabels.value,
  context: artifactRefContext.value,
  streaming: !isSegmentDone.value,
}));

const hasCachedMermaidSvg = (cached: CachedMermaidSvgHtml): boolean => {
  if (!cached) return false;
  if (typeof cached === 'string') return cached.length > 0;
  return cached.some((svg) => Boolean(svg));
};

const prepareAgentMarkdown = (markdown: string, cachedSvgHtml?: CachedMermaidSvgHtml): string => {
  const cache = cachedSvgHtml ?? streamingMermaidSvgCache.value;
  // Keep masking after the turn ends when SVG is already cached so v-html /
  // v-stable-html cannot replace a painted diagram with mermaid source.
  const mermaidSafe = !isSegmentDone.value || hasCachedMermaidSvg(cache)
    ? prepareStreamingMermaidMarkdown(markdown, cache)
    : replaceIncompleteMermaidWithPlaceholder(markdown);
  return mermaidSafe.replace(/<(?:kb|web)\b[^>]*$/i, '');
};

const renderAgentMarkdown = (
  content: unknown,
  escapeMarkdown: (markdown: string) => string,
): string => {
  const contentStr = typeof content === 'string' ? content : String(content || '');
  if (!contentStr.trim()) return '';

  return renderChatMarkdown(contentStr, {
    renderer: agentRenderer,
    escapeMarkdown,
    sanitizeHtml: sanitizeMarkdownHTML,
    streaming: !isSegmentDone.value,
    knowledgeReferences: getReferencesForDrawer(),
    cachedMermaidSvgHtml: streamingMermaidSvgCache.value,
    prepareMarkdown: prepareAgentMarkdown,
    injectCachedMermaidSvg,
    entityLinkLabels: entityLinkLabels.value,
  });
};

// 单次渲染 Markdown 内容（替代 token-by-token，修复 KaTeX 公式在 streaming 时闪烁消失的问题）
const renderMarkdownContent = (content: unknown): string => {
  return renderAgentMarkdown(content, sanitizeForDisplay);
};

// Renders an answer event's content. Strips final-answer wrappers
// (e.g. <answer>…</answer>, "Final Answer:") that some models wrap their
// plain-text answer in, then delegates to the standard markdown renderer.
const renderAnswerContent = (content: unknown): string => {
  const contentStr = typeof content === 'string' ? content : String(content || '');
  return renderMarkdownContent(unwrapFinalAnswerWrappers(contentStr));
};

// Legacy Markdown rendering function (kept for summaries)
const renderMarkdown = (content: unknown): string => {
  const contentStr = typeof content === 'string' ? content : String(content || '');
  if (!contentStr.trim()) return '';

  try {
    return renderAgentMarkdown(content, (text) => text);
  } catch (e) {
    console.error('Markdown rendering error:', e, 'Content:', contentStr.substring(0, 100));
    return contentStr.replace(/</g, '&lt;').replace(/>/g, '&gt;');
  }
};

// 渲染 Mermaid 图表的函数
const renderMermaidDiagrams = async () => {
  await enhanceMarkdownContainer(rootElement.value);
};

// Tool summary - extract key info to display externally
const getToolSummary = (event: any): string => {
  if (!event || event.pending || !event.success) return '';

  const toolName = event.tool_name;
  const toolData = event.tool_data;

  // For search tools, don't return summary here - it will be displayed in SearchResults component
  if (toolName === 'search_knowledge' || toolName === 'knowledge_search') {
    return '';
  } else if (toolName === 'get_document_info' || toolName === 'list_documents') {
    if (toolData?.title) {
      return t('agentStream.toolSummary.getDocument', { title: toolData.title });
    }
  } else if (toolName === 'read_document' || toolName === 'list_knowledge_chunks') {
    if (toolData?.faq_question) {
      return t('agentStream.toolSummary.listFaqEntry', { question: toolData.faq_question });
    }
    if (toolData?.fetched_chunks !== undefined) {
      const title = toolData?.knowledge_title || toolData?.knowledge_id || t('agentStream.toolSummary.document');
      return t('agentStream.toolSummary.listChunks', { title, fetched: toolData.fetched_chunks, total: toolData.total_chunks ?? '?' });
    }
  } else if (toolName === 'todo_write') {
    // Extract steps from tool data
    const steps = toolData?.steps;
    if (Array.isArray(steps)) {
      const inProgress = steps.filter((s: any) => s.status === 'in_progress').length;
      const pending = steps.filter((s: any) => s.status === 'pending').length;
      const completed = steps.filter((s: any) => s.status === 'completed').length;

      const parts = [];
      if (inProgress > 0) parts.push(`🚀 ${t('agentStream.plan.inProgress')} ${inProgress}`);
      if (pending > 0) parts.push(`📋 ${t('agentStream.plan.pending')} ${pending}`);
      if (completed > 0) parts.push(`✅ ${t('agentStream.plan.completed')} ${completed}`);

      return parts.join(' · ');
    }
  } else if (toolName === 'thinking') {
    // Return truthy value to trigger rendering, actual content rendered in template
    return toolData?.thought ? t('agentStream.toolSummary.deepThinking') : '';
  }

  return '';
};

// Get plan status parts for todo_write tool header
const getPlanStatusParts = (event: any) => {
  if (!event || !event.tool_data?.steps) {
    return { inProgress: 0, pending: 0, completed: 0 };
  }

  const steps = event.tool_data.steps;
  if (!Array.isArray(steps)) {
    return { inProgress: 0, pending: 0, completed: 0 };
  }

  return {
    inProgress: steps.filter((s: any) => s.status === 'in_progress').length,
    pending: steps.filter((s: any) => s.status === 'pending').length,
    completed: steps.filter((s: any) => s.status === 'completed').length
  };
};

// Get plan status items for display with icons
const getPlanStatusItems = (event: any) => {
  const parts = getPlanStatusParts(event);
  const items: Array<{ icon: string; class: string; label: string; count: number }> = [];

  if (parts.inProgress > 0) {
    items.push({
      icon: 'play-circle',
      class: 'in-progress',
      label: t('agentStream.plan.inProgress'),
      count: parts.inProgress
    });
  }

  if (parts.pending > 0) {
    items.push({
      icon: 'time',
      class: 'pending',
      label: t('agentStream.plan.pending'),
      count: parts.pending
    });
  }

  if (parts.completed > 0) {
    items.push({
      icon: 'check-circle',
      class: 'completed',
      label: t('agentStream.plan.completed'),
      count: parts.completed
    });
  }

  return items;
};

// Get plan status summary for todo_write tool header (deprecated, use getPlanStatusParts instead)
const getPlanStatusSummary = (event: any): string => {
  const parts = getPlanStatusParts(event);
  const textParts = [];
  if (parts.inProgress > 0) textParts.push(`🚀 ${t('agentStream.plan.inProgress')} ${parts.inProgress}`);
  if (parts.pending > 0) textParts.push(`📋 ${t('agentStream.plan.pending')} ${parts.pending}`);
  if (parts.completed > 0) textParts.push(`✅ ${t('agentStream.plan.completed')} ${parts.completed}`);
  return textParts.length > 0 ? textParts.join(' · ') : '';
};

/**
 * One-line caption for a compaction card. The token counts are the point: they
 * are what tells the user how much of the conversation the agent can no longer
 * see verbatim.
 */
const compactionSummaryText = (event: any): string => {
  const before = Number(event?.tokens_before) || 0;
  const after = Number(event?.tokens_after) || 0;
  const parts: string[] = [];
  if (before > 0 && after > 0) {
    parts.push(
      t('agent.contextCompactedSummary', {
        before: before.toLocaleString(),
        after: after.toLocaleString(),
      }),
    );
  }
  if (event?.degraded) parts.push(t('agent.contextCompactedDegraded'));
  return parts.join(t('agent.stepSummarySeparator'));
};


// Get search results summary text (returns HTML with colored numbers)
const getSearchResultsSummary = (event: any): string => {
  if (!event || !event.tool_data) return '';

  const toolData = event.tool_data;
  const count = Number(toolData.results?.length ?? toolData.count ?? 0) || 0;
  if (count === 0) return t('agentStream.search.noResults');

  // Build summary text. kb_counts is keyed by knowledge base, not by file.
  let summary = '';
  const fileCount = countSearchResultFiles(toolData.results);
  if (fileCount > 0) {
    summary = t('agentStream.search.foundResultsFromFiles', { count: `<strong>${count}</strong>`, files: `<strong>${fileCount}</strong>` });
  } else {
    summary = t('agentStream.search.foundResults', { count: `<strong>${count}</strong>` });
  }
  return summary;
};

// Get web search results summary text
const getWebSearchResultsSummary = (toolData: any): string => {
  if (!toolData) return '';

  const count = Number(toolData.results?.length ?? toolData.count ?? 0) || 0;
  if (count === 0) return '';

  return t('agentStream.search.webResults', { count });
};

// Get results count (number only) for web search summary
const getResultsCount = (toolData: any): number => {
  if (!toolData) return 0;
  return Number(toolData.results?.length ?? toolData.count ?? 0) || 0;
};

// Get grep results summary text (returns HTML with colored numbers)
const getGrepResultsSummary = (toolData: any): string => {
  if (!toolData) return '';

  const totalChunks = Number(toolData.total_matches ?? 0) || 0;
  const docCount = countGrepDocuments(toolData);

  if (totalChunks === 0) {
    return t('agentStream.search.noResults');
  }

  return t('agentStream.search.grepSummary', {
    chunks: `<strong>${totalChunks}</strong>`,
    docs: `<strong>${docCount}</strong>`,
  });
};

const getKnowledgeChunksSummary = (toolData: any): string => {
  return getKnowledgeChunksSummaryHtml(t, toolData);
};

const getAttachmentParsingSummary = (event: any): string => {
  return getAttachmentParsingSummaryHtml(t, event);
};

// Attachment IDs in attachment:// paths mean nothing to users; name the file.
const getSandboxToolDetail = (event: any): string => {
  const target = getAttachmentReadTarget(event);
  if (!target) return getSandboxToolPath(event);
  switch (target.kind) {
    case 'list':
      return t('agentStream.attachmentTarget.list');
    case 'file':
      return target.name || t('agentStream.attachmentTarget.file');
    case 'images':
      return target.name
        ? t('agentStream.attachmentTarget.images', { name: target.name })
        : t('agentStream.attachmentTarget.imagesUnnamed');
    case 'image':
      return target.name
        ? t('agentStream.attachmentTarget.image', { name: target.name, n: target.number })
        : t('agentStream.attachmentTarget.imageUnnamed', { n: target.number });
  }
};

// Get tool title - prefer summary over description, add query for search tools
const getToolTitle = (event: any): string => {
  if (event.tool_name === 'local_browser') return browserToolTitle(t, event);
  const mcpTitle = getMcpToolTitle(t, event)
  if (mcpTitle) return mcpTitle
  const catalogTitle = getCatalogToolTitle(t, event)
  if (catalogTitle) return catalogTitle
  if (event.pending) {
    if (event.tool_name === 'image_analysis') {
      return t('agentStream.toolStatus.imageAnalyzing');
    }
    if (event.tool_name === 'attachment_parsing') {
      return t('agentStream.toolStatus.attachmentParsing');
    }
    if (event.tool_name === 'wiki_search' || event.tool_name === 'wiki_read_page') {
      return `${getLocalizedToolName(event.tool_name)}...`;
    }
    if (event.tool_name === 'read_skill') {
      const name = getLocalizedToolName(event.tool_name);
      return `${formatToolTitleWithDetail(name, getReadSkillTarget(event))}...`;
    }
    if (event.tool_name === 'execute_skill_script') {
      const name = getLocalizedToolName(event.tool_name);
      return `${formatToolTitleWithDetail(name, getEventSkillName(event))}...`;
    }
    if (event.tool_name === 'list_sandbox_files' || event.tool_name === 'read_file' || event.tool_name === 'read_sandbox_file' || event.tool_name === 'write_sandbox_file' || event.tool_name === 'edit_sandbox_file') {
      const name = getLocalizedToolName(event.tool_name);
      return `${formatToolTitleWithDetail(name, getSandboxToolDetail(event))}...`;
    }
    if (event.tool_name === 'shell_exec' || event.tool_name === 'shell_exec_async') {
      return t('agentStream.toolStatus.shellExecRunning');
    }
    const localizedName = getLocalizedToolName(event.tool_name);
    return t('agentStream.toolStatus.calling', { name: localizedName });
  }

  const toolName = event.tool_name;
  const isSearchTool = toolName === 'search_knowledge' || toolName === 'knowledge_search' || toolName === 'wiki_search';
  const isWebSearchTool = toolName === 'web_search';
  const isGrepTool = toolName === 'grep_chunks';

  // For search tools, use description with query text
  if (isSearchTool) {
    const baseTitle = getToolDescription(event);
    const queryText =
      getQueryText(event.arguments) ||
      getQueryText(event.tool_data);
    if (queryText) {
      return `${baseTitle}：「${queryText}」`;
    }
    return baseTitle;
  }

  // For web search tools, use description with query text
  if (isWebSearchTool) {
    const baseTitle = getToolDescription(event);
    // Try to get query from arguments or tool_data
    let queryText = '';
    if (event.arguments && typeof event.arguments === 'object' && event.arguments.query) {
      const query = event.arguments.query;
      // Handle both string and array formats
      if (Array.isArray(query)) {
        queryText = query.filter((q: any) => q && typeof q === 'string').join('，');
      } else if (typeof query === 'string') {
        queryText = query;
      }
    } else if (event.tool_data && event.tool_data.query) {
      const query = event.tool_data.query;
      // Handle both string and array formats
      if (Array.isArray(query)) {
        queryText = query.filter((q: any) => q && typeof q === 'string').join('，');
      } else if (typeof query === 'string') {
        queryText = query;
      }
    }
    if (queryText) {
      return `${baseTitle}：「${queryText}」`;
    }
    return baseTitle;
  }

  // For grep tools, use description with patterns
  if (isGrepTool) {
    const baseTitle = getToolDescription(event);
    // Try to get patterns from arguments or tool_data
    let patterns: string[] = [];
    if (event.arguments && typeof event.arguments === 'object') {
      if (Array.isArray(event.arguments.queries)) {
        patterns = event.arguments.queries;
      } else if (Array.isArray(event.arguments.patterns)) {
        patterns = event.arguments.patterns;
      } else if (event.arguments.query) {
        patterns = [event.arguments.query];
      } else if (event.arguments.pattern) {
        patterns = [event.arguments.pattern];
      }
    } else if (event.tool_data) {
      if (Array.isArray(event.tool_data.queries)) {
        patterns = event.tool_data.queries;
      } else if (Array.isArray(event.tool_data.patterns)) {
        patterns = event.tool_data.patterns;
      } else if (event.tool_data.query) {
        patterns = [event.tool_data.query];
      } else if (event.tool_data.pattern) {
        patterns = [event.tool_data.pattern];
      }
    }
    if (patterns.length > 0) {
      // Show up to 2 patterns in title
      const displayPatterns = patterns.slice(0, 2);
      const patternText = displayPatterns.join('、');
      const moreText = patterns.length > 2 ? ` +${patterns.length - 2}` : '';
      return `${baseTitle}：「${patternText}${moreText}」`;
    }
    return baseTitle;
  }

  if (toolName === 'wiki_read_page') {
    const pageLabel = String(
      event.tool_data?.title ||
      getWikiPageText(event.arguments) ||
      getWikiPageText(event.tool_data)
    ).trim();
    const baseTitle = getToolDescription(event);
    return pageLabel ? `${baseTitle}：「${sanitizeForDisplay(pageLabel)}」` : baseTitle;
  }

  if (toolName === 'read_skill') {
    return formatToolTitleWithDetail(getToolDescription(event), getReadSkillTarget(event));
  }

  if (toolName === 'list_sandbox_files' || toolName === 'read_file' || toolName === 'read_sandbox_file' || toolName === 'write_sandbox_file' || toolName === 'edit_sandbox_file') {
    return formatToolTitleWithDetail(getToolDescription(event), getSandboxToolDetail(event));
  }

  if (toolName === 'execute_skill_script') {
    const command = previewShellCommand(skillScriptCommandLabel(event))
    const baseTitle = formatToolTitleWithDetail(getToolDescription(event), getEventSkillName(event))
    const rest = skillScriptTitleCommand(getEventSkillName(event), command)
    return rest ? `${baseTitle}：${rest}` : baseTitle
  }

  if (toolName === 'shell_exec') {
    const command = previewShellCommand(skillScriptCommandLabel(event))
    const baseTitle = getToolDescription(event)
    return command ? `${baseTitle}：${command}` : baseTitle
  }

  // Use tool summary if available
  const summary = getToolSummary(event);
  return summary || getToolDescription(event);
};

const skillScriptCommandLabel = (event: any): string => {
  const fromData = String(event?.tool_data?.command || event?.arguments?.command || '').trim()
  if (fromData) return fromData
  const skill = String(event?.tool_data?.skill_name || event?.arguments?.skill_name || '').trim()
  const script = String(event?.tool_data?.script_path || event?.arguments?.script_path || '').trim()
  const path = [skill, script].filter(Boolean).join('/')
  const args = event?.tool_data?.args || event?.arguments?.args
  if (Array.isArray(args) && args.length) {
    return [path, ...args.map((arg: unknown) => String(arg))].filter(Boolean).join(' ')
  }
  return path
}

// Tool description
const getToolDescription = (event: any): string => {
  if (event.tool_name === 'local_browser') return browserToolTitle(t, event);
  if (event.pending) {
    if (event.tool_name === 'image_analysis') {
      return t('agentStream.toolStatus.imageAnalyzing');
    }
    if (event.tool_name === 'attachment_parsing') {
      return t('agentStream.toolStatus.attachmentParsing');
    }
    if (event.tool_name === 'query_understand') {
      return t('agentStream.toolStatus.queryUnderstanding');
    }
    if (event.tool_name === 'read_skill') {
      const name = getLocalizedToolName(event.tool_name);
      return `${formatToolTitleWithDetail(name, getReadSkillTarget(event))}...`;
    }
    if (event.tool_name === 'execute_skill_script') {
      const name = getLocalizedToolName(event.tool_name);
      return `${formatToolTitleWithDetail(name, getEventSkillName(event))}...`;
    }
    if (event.tool_name === 'list_sandbox_files' || event.tool_name === 'read_file' || event.tool_name === 'read_sandbox_file' || event.tool_name === 'write_sandbox_file' || event.tool_name === 'edit_sandbox_file') {
      const name = getLocalizedToolName(event.tool_name);
      return `${formatToolTitleWithDetail(name, getSandboxToolDetail(event))}...`;
    }
    if (event.tool_name === 'shell_exec' || event.tool_name === 'shell_exec_async') {
      return t('agentStream.toolStatus.shellExecRunning');
    }
    const localizedName = getLocalizedToolName(event.tool_name);
    return t('agentStream.toolStatus.calling', { name: localizedName });
  }

  const success = event.success === true;
  const toolName = event.tool_name;

  if (toolName === 'search_knowledge' || toolName === 'knowledge_search') {
    return success ? t('agentStream.toolStatus.searchKb') : t('agentStream.toolStatus.searchKbFailed');
  } else if (toolName === 'wiki_search' || toolName === 'wiki_read_page') {
    const localizedName = getLocalizedToolName(toolName);
    return success ? localizedName : t('agentStream.toolStatus.calledFailed', { name: localizedName });
  } else if (toolName === 'web_search') {
    return success ? t('agentStream.toolStatus.webSearch') : t('agentStream.toolStatus.webSearchFailed');
  } else if (toolName === 'grep_chunks') {
    return success ? t('agentStream.toolStatus.grepSearch') : t('agentStream.toolStatus.grepSearchFailed');
  } else if (toolName === 'get_document_info' || toolName === 'list_documents') {
    return success ? t('agentStream.toolStatus.getDocInfo') : t('agentStream.toolStatus.getDocInfoFailed');
  } else if (toolName === 'read_document' || toolName === 'get_document_content' || toolName === 'wiki_read_source_doc') {
    return success ? t('agentStream.toolStatus.viewDocument') : t('agentStream.toolStatus.calledFailed', { name: t('agentStream.toolStatus.viewDocument') });
  } else if (toolName === 'thinking') {
    return success ? t('agentStream.toolStatus.thinkingDone') : t('agentStream.toolStatus.thinkingFailed');
  } else if (toolName === 'todo_write') {
    return success ? t('agentStream.toolStatus.updateTodos') : t('agentStream.toolStatus.updateTodosFailed');
  } else if (toolName === 'image_analysis') {
    return success ? t('agentStream.toolStatus.imageAnalysisDone') : t('agentStream.toolStatus.imageAnalysisFailed');
  } else if (toolName === 'attachment_parsing') {
    return success ? t('agentStream.toolStatus.attachmentParsingDone') : t('agentStream.toolStatus.attachmentParsingFailed');
  } else if (toolName === 'query_understand') {
    return success ? t('agentStream.toolStatus.queryUnderstandDone') : t('agentStream.toolStatus.calledFailed', { name: getLocalizedToolName(toolName) });
  } else if (toolName === 'shell_exec' || toolName === 'execute_skill_script' || toolName === 'read_skill' || toolName === 'list_sandbox_files' || toolName === 'read_file' || toolName === 'read_sandbox_file' || toolName === 'write_sandbox_file' || toolName === 'edit_sandbox_file') {
    const localizedName = getLocalizedToolName(toolName);
    return success ? localizedName : t('agentStream.toolStatus.calledFailed', { name: localizedName });
  } else {
    const localizedName = getLocalizedToolName(toolName);
    return success ? t('agentStream.toolStatus.called', { name: localizedName }) : t('agentStream.toolStatus.calledFailed', { name: localizedName });
  }
};

// Helper functions
const formatDuration = (ms?: number): string => {
  if (!ms) return '0s';
  if (ms < 1000) return `${ms}ms`;
  const seconds = Math.floor(ms / 1000);
  if (seconds < 60) return `${seconds}s`;
  const minutes = Math.floor(seconds / 60);
  const remainingSeconds = seconds % 60;
  return `${minutes}m ${remainingSeconds}s`;
};

const formatJSON = (obj: any): string => {
  try {
    if (typeof obj === 'string') {
      // Try to parse if it's a JSON string
      try {
        const parsed = JSON.parse(obj);
        return JSON.stringify(parsed, null, 2);
      } catch {
        return obj;
      }
    }
    return JSON.stringify(obj, null, 2);
  } catch {
    return String(obj);
  }
};

// Helper function to get actual content (from answer or last thinking).
// Strips final-answer wrappers (e.g. <answer>…</answer>, "Final Answer:")
// so callers like copy and add-to-knowledge get clean text.
const getActualContent = (answerEvent: any): string => {
  // First try to get content from answer event
  const answerContent = (answerEvent?.content || '').trim();
  if (answerContent) {
    return unwrapFinalAnswerWrappers(answerContent).trim();
  }

  // If answer is empty, try to get from last thinking
  const stream = eventStream.value;
  if (stream && Array.isArray(stream)) {
    const thinkingEvents = stream.filter((e: any) => e.type === 'thinking' && e.content && e.content.trim());
    if (thinkingEvents.length > 0) {
      const lastThinking = thinkingEvents[thinkingEvents.length - 1];
      return unwrapFinalAnswerWrappers((lastThinking.content || '').trim()).trim();
    }
  }

  return '';
};

const handleCopyAnswer = async (answerEvent: any) => {
  const content = getActualContent(answerEvent);
  if (!content) {
    MessagePlugin.warning(t('agentStream.copy.emptyContent'));
    return;
  }

  await copyWithToast(content, 'agentStream.copy.success', 'agentStream.copy.failed');
};

const handleAddToKnowledge = (answerEvent: any) => {
  const content = getActualContent(answerEvent);
  if (!content) {
    MessagePlugin.warning(t('agentStream.saveToKb.emptyContent'));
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

  MessagePlugin.info(t('agentStream.saveToKb.editorOpened'));
};
</script>

<style lang="less" scoped>
@import (reference) '@/components/css/chat-timeline-theme.less';


@import '../../../components/css/chat-markdown.less';
@import '../../../components/css/chat-message-shared.less';
@import '../../../components/css/chat-citations.less';
@import '../../../components/css/chat-timeline-loading.less';

.agent-stream-display {
  display: flex;
  flex-direction: column;
  gap: 0;
  margin-bottom: 10px;
  position: relative;
  .chat-timeline-theme();
  --stream-brand-2: color-mix(in srgb, var(--td-brand-color) 2%, transparent);
  --stream-brand-3: color-mix(in srgb, var(--td-brand-color) 3%, transparent);
  --stream-brand-4: color-mix(in srgb, var(--td-brand-color) 4%, transparent);
  --stream-brand-5: color-mix(in srgb, var(--td-brand-color) 5%, transparent);
  --stream-brand-6: color-mix(in srgb, var(--td-brand-color) 6%, transparent);
  --stream-brand-8: color-mix(in srgb, var(--td-brand-color) 8%, transparent);
  --stream-brand-10: color-mix(in srgb, var(--td-brand-color) 10%, transparent);
  --stream-brand-12: color-mix(in srgb, var(--td-brand-color) 12%, transparent);
  --stream-brand-15: color-mix(in srgb, var(--td-brand-color) 15%, transparent);
  --stream-brand-20: color-mix(in srgb, var(--td-brand-color) 20%, transparent);

  &.is-steer-prefix {
    margin-bottom: 0;
    .tree-container { margin-bottom: 0; }
  }

  &.is-rag-mode {
    margin-top: 0;
  }

  &.is-embedded {
    margin-bottom: 0;
  }
}

// Keep one outer scroll viewport through reasoning, progress and answer phases.
// A height cap here would release on the first answer token and jump the page.
.streaming-steps-container {
  position: relative;

  &.is-streaming-timeline {
    margin-top: 8px;
  }
}

// Event items (flat, no timeline)
.event-item {
  position: relative;
  margin-bottom: 8px;

  &.event-answer {
    // answer 事件无特殊左侧装饰
  }
}

// While streaming, the last timeline step is `tree-child-last` (margin-bottom: 0)
// and the answer streams in directly beneath it. Give the answer breathing room
// so it does not collide with the final tool row.
.event-item.tree-child + .event-item.event-answer {
  margin-top: 16px;
}

// ============ Tree View ============
.tree-container {
  margin: 0 0 16px;
  position: relative;
}

.tree-root {
  cursor: pointer;
  color: var(--td-text-color-secondary);
  margin-bottom: 0;
}

.tree-root-summary {
  :deep(strong) {
    font-weight: 600;
    color: var(--td-text-color-primary);
  }
}


.tree-children {
  position: relative;
  padding-left: 0;
  margin-top: 14px;
  margin-left: 10px;
  max-height: none;
  overflow-y: visible;
  border-left: 0;
}

.tree-child {
  position: relative;
  padding-left: 42px;
  padding-bottom: 0;
  margin-bottom: 14px;

  // vertical trunk line (continues for non-last children)
  // Extend the line through the 14px gap between sibling steps.
  &::before {
    content: '';
    position: absolute;
    left: 9px;
    top: 22px;
    bottom: -14px;
    width: 0;
    border-left: 1px solid var(--agent-step-line-color);
  }

  // Narration has no icon, so its trunk must cover the usual icon gap.
  &.tree-child-progress::before { top: 0; }

  // horizontal branch connector
  .tree-branch {
    display: none;
  }

  // last child: vertical line only goes to the branch, then stops
  &.tree-child-last {
    margin-bottom: 0;

    &::before {
      content: none;
    }
  }
}

.tree-child-content {
  // child content area
}

// Thinking detail content (inside action-details)
.thinking-detail-content {
  padding: 7px 0 0 30px;
  font-size: var(--agent-step-summary-size);
  color: var(--td-text-color-secondary);
  line-height: 1.6;
  max-height: none;
  overflow-y: visible;

  &.markdown-content {
    // Compact thinking-panel Markdown is intentionally not the chat answer body.
    // Answer Markdown typography belongs to chat-markdown.less. Images still need
    // the shared size caps: thinking renders model-authored Markdown through the
    // same pipeline, and a native-size <img> would blow out the step panel.
    .chat-citation-pills();
    .chat-markdown-images();
  }
}

// Answer Event - 无边框，直接显示内容
.answer-event {
  animation: fadeInUp 0.25s ease-out;
  min-height: 20px;

  .fallback-icon-btn {
    color: var(--td-text-color-disabled) !important;
    border-color: var(--td-component-stroke) !important;

    &:hover {
      color: var(--td-text-color-placeholder) !important;
      border-color: var(--td-component-border) !important;
    }
  }

  .answer-content {
    &.markdown-content {
      // Chat Markdown visual styles are centralized in chat-markdown.less.
      // Do not add element-level Markdown rules here; update the shared mixin.
      .chat-markdown-typography();
      .chat-citation-pills();

      :deep(img) {
        background-color: var(--td-bg-color-secondarycontainer);
        /* 加载时的占位背景色 */
      }
    }
  }

  .answer-toolbar {
    margin-top: 10px;
  }

  .answer-limit {
    margin-top: 12px;
    color: var(--td-text-color-secondary);
    font-size: var(--app-text-md);
    line-height: 1.6;

    summary {
      display: flex;
      align-items: center;
      gap: 6px;
      width: fit-content;
      min-height: 32px;
      border-radius: var(--app-radius-sm);
      list-style: none;
      cursor: pointer;

      &::-webkit-details-marker { display: none; }
      &:hover { color: var(--td-text-color-primary); }
      &:focus-visible { outline: 2px solid var(--td-brand-color); outline-offset: 2px; }
    }

    .t-icon { flex-shrink: 0; }
    .t-icon:first-child { color: var(--td-warning-color-7); font-size: var(--app-text-xl); }
    &[open] .t-icon:last-child { transform: rotate(180deg); }
    p { margin: 4px 0 0 22px; }
  }

  .answer-page-links {
    display: flex;
    flex-direction: column;
    gap: 8px;
    margin-top: 12px;

    :deep(.open-page-card) {
      margin-top: 0;
    }
  }
}

// Tool Event
.tool-event {
  animation: fadeInUp 0.25s ease-out;

  .action-card {
    background: transparent;
    border-radius: 0;
    border: 0;
    border-left: 0;
    overflow: visible;
    position: relative;
    transition: border-color var(--app-motion-base) ease;
    box-shadow: none;

    >* {
      position: relative;
      z-index: 1;
    }

    &:hover {
      background: transparent;
    }

    &.reference-trigger {
      cursor: pointer;

      &:hover {
        .action-name,
        .results-summary-text {
          color: var(--td-text-color-primary);
        }
      }
    }

    &.action-error {
      color: var(--td-error-color);
    }

    &.action-pending {
      opacity: 1;
      box-shadow: none;
      background: transparent;
    }
  }

  .tool-summary {
    padding: 6px 12px;
    font-size: var(--app-text-sm);
    color: var(--td-text-color-primary);
    background: var(--td-bg-color-container);
    border-top: 1px solid var(--td-component-stroke);
    line-height: 1.6;
    font-weight: 500;
    animation: slideIn 0.2s ease-out;

    .tool-summary-markdown {
      // Compact tool summaries have local spacing by design; full chat answer
      // Markdown typography belongs to chat-markdown.less.
      font-weight: 400;
      line-height: 1.6;
      color: var(--td-text-color-primary);

      :deep(p) {
        margin: 3px 0;
        color: var(--td-text-color-primary);
      }

      :deep(ul),
      :deep(ol) {
        margin: 3px 0;
        padding-left: 18px;
      }

      :deep(code) {
        background: var(--td-bg-color-secondarycontainer);
        padding: 2px 5px;
        border-radius: 3px;
        font-size: var(--app-text-xs);
        color: var(--td-brand-color);
        font-weight: 500;
      }

      :deep(strong) {
        font-weight: 600;
        color: var(--td-text-color-primary);
      }
    }
  }
}

.action-header {
  display: flex;
  align-items: center;
  padding: 0;
  color: var(--td-text-color-primary);
  font-weight: 400;
  min-height: 24px;
  cursor: pointer;
  user-select: none;
  transition: background-color var(--app-motion-fast) ease;

  &:hover {
    background-color: transparent;
  }

  &.no-results {
    cursor: default;

    &:hover {
      background-color: transparent;
    }
  }
}

.action-title {
  display: flex;
  align-items: center;
  gap: 12px;
  position: relative;
  flex: 1;
  min-width: 0;

  .action-title-icon {
    flex-shrink: 0;
  }

  :deep(.t-tooltip) {
    flex: 0 1 auto;
    min-width: 0;
  }

  .action-show-icon {
    flex-shrink: 0;
    margin-left: 2px;
  }

  .action-name {
    white-space: nowrap;
    font-size: var(--agent-step-text-size);
    line-height: 1.55;
    font-weight: 400;
    color: var(--td-text-color-secondary);
  }

  // Retracted preamble used as the card title: allow it to wrap to its full
  // text (it carries meaning) and use primary text color, while the reasoning
  // body stays in the collapsible details.
  .action-preamble-title {
    white-space: normal;
    word-break: break-word;
    font-size: var(--agent-step-text-size);
    line-height: 1.55;
    color: var(--td-text-color-secondary);
  }

  .action-badge {
    display: inline-flex;
    align-items: center;
    padding: 0 6px;
    height: 18px;
    border-radius: 9px;
    background: var(--stream-brand-10);
    color: color-mix(in srgb, var(--td-brand-color) 80%, var(--td-text-color-secondary));
    font-size: var(--app-text-xs);
    font-weight: 500;
    white-space: nowrap;
    flex-shrink: 0;
  }

  .action-summary {
    color: var(--td-text-color-secondary);
    font-size: var(--agent-step-summary-size);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    flex-shrink: 1;
  }
}


@keyframes fadeInUp {
  from {
    opacity: 0;
    transform: translateY(6px);
  }

  to {
    opacity: 1;
    transform: translateY(0);
  }
}

@keyframes slideIn {
  from {
    opacity: 0;
    transform: translateX(-6px);
  }

  to {
    opacity: 1;
    transform: translateX(0);
  }
}

.action-name {
  font-size: var(--agent-step-text-size);
  font-weight: 400;
  color: var(--td-text-color-secondary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  display: inline-block;
  max-width: 100%;
  vertical-align: middle;
}

.sandbox-diff-stat {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  margin-left: 4px;
  font-variant-numeric: tabular-nums;
  font-size: var(--app-text-sm);
  font-weight: 600;
  flex-shrink: 0;
  letter-spacing: 0.02em;

  .diff-add {
    color: var(--td-success-color);
  }

  .diff-del {
    color: var(--td-error-color);
  }
}

.action-reasoning-toggle {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  width: 20px;
  height: 20px;
  margin-left: -6px;
  padding: 0;
  border: 0;
  border-radius: var(--app-radius-sm);
  background: transparent;
  color: var(--agent-step-icon-color);
  cursor: pointer;
  opacity: 0.6;
  transition: opacity var(--app-motion-fast) ease, background-color var(--app-motion-fast) ease;

  &:hover,
  &:focus-visible,
  &.is-open {
    opacity: 1;
    background: var(--td-bg-color-container-hover);
  }
}

.action-reasoning {
  padding-top: 2px;
  user-select: text;
  cursor: text;
}

.earlier-steps-node .action-header {
  cursor: pointer;

  &:hover .action-name {
    color: var(--td-text-color-primary);
  }
}

.sandbox-file-preview {
  margin: 6px 0 0;
  padding: 8px 10px;
  font-family: var(--app-font-family-mono, ui-monospace, SFMono-Regular, Menlo, monospace);
  font-size: var(--app-text-sm);
  line-height: 1.5;
  color: var(--td-text-color-secondary);
  background: var(--td-bg-color-secondarycontainer);
  border-radius: var(--app-radius-sm);

  pre {
    margin: 0;
    white-space: pre-wrap;
    word-break: break-word;
    max-height: 180px;
    overflow: hidden;
  }
}

.sandbox-file-preview-more {
  margin-top: 4px;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-placeholder);
}

.action-show-icon {
  font-size: var(--app-text-sm);
  padding: 0 2px;
  color: var(--td-text-color-placeholder);
  flex-shrink: 0;
}

.action-details {
  padding: 0;
  border-top: 0;
  background: transparent;
  display: flex;
  flex-direction: column;
}

.tool-result-wrapper {
  margin: 0;
}

.search-results-summary-fixed {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  padding: 2px 0 0 0;
  background: transparent;
  border-top: 0;

  .results-summary-text {
    font-size: var(--agent-step-summary-size);
    font-weight: 400;
    color: var(--td-text-color-secondary);
    line-height: 1.5;

    :deep(strong) {
      color: var(--td-text-color-secondary);
      font-weight: 500;
    }
  }
}

.plan-status-summary-fixed {
  padding: 2px 0 0 0;
  background: transparent;
  border-top: 0;

  .plan-status-text {
    font-size: var(--agent-step-summary-size);
    font-weight: 400;
    color: var(--td-text-color-secondary);
    line-height: 1.5;
    display: flex;
    align-items: center;
    gap: 4px;
    flex-wrap: wrap;

    .status-icon {
      font-size: var(--app-text-base);
      flex-shrink: 0;

      &.in-progress {
        color: var(--td-brand-color);
      }

      &.pending {
        color: var(--td-warning-color);
      }

      &.completed {
        color: var(--td-brand-color);
      }
    }

    .separator {
      color: var(--td-text-color-placeholder);
      margin: 0 4px;
    }

    span:not(.separator) {
      display: inline-flex;
      align-items: center;
      gap: 4px;
    }
  }
}

.plan-task-change-event {
  min-height: 24px;

  .plan-task-change-card {
    padding: 0;
    background: transparent;
    border-radius: 0;
    border: 0;
    font-size: var(--agent-step-text-size);
    color: var(--td-text-color-secondary);
    line-height: 1.55;

    .plan-task-change-content {
      strong {
        color: var(--td-text-color-secondary);
        font-weight: 400;
        margin-right: 6px;
      }
    }
  }
}

.tool-output-wrapper {
  margin: 10px 0;
  padding: 0 8px;

  .fallback-header {
    display: flex;
    align-items: center;
    margin-bottom: 8px;
    padding: 0 4px;

    .fallback-label {
      font-size: var(--app-text-xs);
      color: var(--td-text-color-secondary);
      font-weight: 500;
      line-height: 1.5;
    }
  }

  .detail-output-wrapper {
    position: relative;
    background: var(--td-bg-color-secondarycontainer);
    border: 1px solid var(--td-component-stroke);
    border-radius: var(--app-radius-sm);
    overflow: hidden;
    margin: 0;
    padding: 0;

    .detail-output {
      font-family: var(--app-font-family-mono);
      font-size: var(--app-text-xs);
      color: var(--td-text-color-primary);
      padding: 12px;
      margin: 0;
      white-space: pre-wrap;
      word-break: break-word;
      line-height: 1.6;
      max-height: 400px;
      overflow-y: auto;
      overflow-x: auto;
      background: var(--td-bg-color-container);
      display: block;

      &::-webkit-scrollbar {
        width: 6px;
        height: 6px;
      }

      &::-webkit-scrollbar-track {
        background: var(--td-bg-color-secondarycontainer);
        border-radius: 3px;
      }

      &::-webkit-scrollbar-thumb {
        background: var(--td-bg-color-component-disabled);
        border-radius: 3px;

        &:hover {
          background: var(--td-bg-color-component-disabled);
        }
      }
    }
  }
}

.tool-arguments-wrapper {
  margin-top: 8px;
  padding: 0 10px;
  margin-bottom: 8px;

  .arguments-header {
    margin-bottom: 6px;

    .arguments-label {
      font-size: var(--app-text-sm);
      font-weight: 600;
      color: var(--td-text-color-secondary);
      text-transform: uppercase;
      letter-spacing: 0.5px;
    }
  }

  .detail-code {
    font-size: var(--app-text-sm);
    background: var(--td-bg-color-container);
    padding: 10px;
    border-radius: var(--app-radius-sm);
    font-family: var(--app-font-family-mono);
    color: var(--td-text-color-primary);
    margin: 0;
    overflow-x: auto;
    border: 1px solid var(--td-component-stroke);
    line-height: 1.5;
  }
}

// Final step layout override: keep agent reasoning/tool output visually close to
// Claude's compact timeline instead of boxed cards.
.agent-stream-display {
  .tool-event {
    .action-card {
      background: transparent;
      border: 0;
      border-left: 0;
      border-radius: 0;
      box-shadow: none;
      overflow: visible;

      &:hover {
        background: transparent;
      }

      &.action-error {
        color: var(--td-error-color);
      }

      &.action-pending {
        background: transparent;
      }
    }

    .action-header {
      padding: 0;

      &:hover {
        background: transparent;
      }
    }
  }

  .action-details {
    border-top: 0;
    background: transparent;
  }

  .thinking-detail-content {
    padding: 7px 0 0 0;
    font-size: var(--agent-step-summary-size);
    color: var(--agent-step-color);
    max-height: none;
    overflow-y: visible;
  }

  .thinking-inline-title {
    align-items: flex-start;
  }

  // Anchor the bulb to the fixed header instead of the variable-height title.
  // Otherwise expanding inline reasoning shifts the icon along the timeline.
  .tree-child .thinking-event-card .action-title {
    position: static;
  }

  .thinking-inline-content {
    flex: 1;
    min-width: 0;
    color: var(--agent-step-color);
    font-size: var(--agent-step-summary-size);
    line-height: 1.6;
    overflow-wrap: anywhere;
    user-select: text;
    // Same rationale as .thinking-detail-content: bare <img> from model
    // Markdown must not escape the inline reasoning row.
    .chat-markdown-images();

    :deep(.thinking-inline-markdown > :first-child) {
      margin-top: 0;
    }

    :deep(.thinking-inline-markdown > :last-child) {
      margin-bottom: 0;
    }
  }

  // Bottom-aligned so the newest reasoning stays visible as older lines clip.
  .thinking-inline-content.thinking-live-window,
  .thinking-detail-content.thinking-live-window {
    display: flex;
    flex-direction: column;
    justify-content: flex-end;
    max-height: calc(1.6em * 5);
    overflow: hidden;

    &.is-overflowing {
      mask-image: linear-gradient(to bottom, transparent, #000 1.6em);
      -webkit-mask-image: linear-gradient(to bottom, transparent, #000 1.6em);
    }
  }

  .search-results-summary-fixed,
  .plan-status-summary-fixed {
    padding: 2px 0 0 0;
    background: transparent;
    border-top: 0;
  }

  .search-results-summary-fixed .results-summary-text,
  .plan-status-summary-fixed .plan-status-text {
    font-size: var(--agent-step-summary-size);
    font-weight: 400;
    color: var(--agent-step-color);
  }

  .search-results-summary-fixed .results-summary-text :deep(strong) {
    color: var(--agent-step-color);
    font-weight: 500;
  }

  .action-title {
    gap: 12px;
    position: relative;
  }

  .tree-root .action-title {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    flex: 0 1 auto;
    min-width: 0;
  }

  .tree-root .action-title-icon {
    display: none;
  }


  .action-title .action-title-icon {
    color: var(--agent-step-icon-color);
    width: 18px;
    height: 18px;
  }

  .tree-child .action-title-icon {
    position: absolute;
    left: -42px;
    top: 3px;
  }

  .action-title .action-name,
  .action-name,
  .action-preamble-title {
    font-size: var(--agent-step-text-size);
    font-weight: 400;
    line-height: 1.55;
    color: var(--agent-step-color);
  }

  .tree-root .action-name {
    font-size: var(--app-text-base);
    color: var(--agent-step-color);
  }

  .action-summary {
    font-size: var(--agent-step-summary-size);
    color: var(--agent-step-color);
  }

  .plan-task-change-card {
    padding: 0;
    background: transparent;
    border: 0;
    border-radius: 0;
    font-size: var(--agent-step-text-size);
    color: var(--agent-step-color);
  }
}
</style>

<!-- Inlined @import instead of <style src>: plugin-vue 6.0.6 keys unscoped
     src-style descriptors by the imported file path, so two SFCs sharing the
     same src style (this file and WikiBrowser.vue) overwrite each other's
     descriptor during the build and crash with "reading 'scoped'". -->
<style lang="less">
@import "@/components/css/wiki-graph-drawer.less";
</style>
