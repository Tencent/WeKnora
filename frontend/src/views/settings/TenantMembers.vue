<template>
  <div class="tenant-members">
    <div class="section-header">
      <div class="section-header-row">
        <div class="section-header-titlewrap">
          <h2>{{ $t('tenantMember.title') }}</h2>
          <t-popup placement="bottom-left" trigger="hover" show-arrow overlay-class-name="wk-popover permissions-popup-overlay"
            :overlay-inner-style="permissionsPopupInnerStyle">
            <button type="button" class="permissions-trigger-btn" :aria-label="$t('tenantMember.permissions.title')">
              <t-icon name="help-circle" size="16px" />
            </button>
            <template #content>
              <div class="permissions-compact permissions-compact--popover">
                <div class="permissions-compact-header">
                  <span class="permissions-compact-title">{{ $t('tenantMember.permissions.title') }}</span>
                  <span class="permissions-compact-desc">{{ $t('tenantMember.permissions.desc') }}</span>
                </div>
                <div class="permissions-compact-grid">
                  <div v-for="r in roleMatrixOrder" :key="r"
                    :class="['perm-role-block', r, { 'is-me': currentRole === r }]">
                    <div class="perm-role-tag">
                      <t-icon :name="roleMatrixIcon(r)" size="12px" />
                      <span>{{ $t('tenantMember.role.' + r) }}</span>
                      <span v-if="currentRole === r" class="me-badge">{{ $t('common.me') }}</span>
                    </div>
                    <div class="perm-items">
                      <span v-for="(perm, i) in roleMatrix[r]" :key="i" :class="['perm-item', perm.has ? 'has' : 'no']">
                        <t-icon :name="perm.has ? 'check' : 'close'" size="12px" />
                        {{ $t('tenantMember.permissions.' + perm.key) }}
                      </span>
                    </div>
                  </div>
                </div>
              </div>
            </template>
          </t-popup>
        </div>
        <div class="members-header-actions">
          <t-button v-if="canViewAudit" variant="text" size="small" class="header-audit-btn" @click="openAuditDrawer">
            <template #icon><t-icon name="history" /></template>
            {{ $t('tenantMember.audit.tabLabel') }}
          </t-button>
          <t-popup v-if="canManage" v-model="invitePopupVisible" trigger="click" placement="bottom-end"
            destroy-on-close overlay-class-name="wk-popover wk-popover--form member-invite-popup-overlay">
            <t-button theme="default" variant="text" size="small" class="members-list-add-btn"
              :title="$t('tenantMember.add.button')" :aria-label="$t('tenantMember.add.button')">
              <template #icon><t-icon name="user-add" /></template>
              {{ $t('tenantMember.add.button') }}
            </t-button>
            <template #content>
              <div class="member-invite-popup-inner" @click.stop>
                <div class="member-invite-popup-title">
                  {{
                    addDialogStep === 'form'
                      ? $t('tenantMember.add.dialogTitle')
                      : $t('tenantInvitation.confirmInviteTitle')
                  }}
                </div>
                <t-form v-if="addDialogStep === 'form'" ref="addFormRef" :data="addForm" :rules="addFormRules"
                  :label-width="80" class="member-invite-form">
                  <t-form-item :label="$t('tenantMember.add.emailLabel')" name="email">
                    <t-input v-model="addForm.email" :placeholder="$t('tenantMember.add.emailPlaceholder')"
                      clearable />
                  </t-form-item>
                  <t-form-item :label="$t('tenantMember.add.roleLabel')" name="role">
                    <t-select v-model="addForm.role" :options="roleOptions" :popup-props="roleSelectPopupProps" />
                  </t-form-item>
                </t-form>
                <div v-else class="invite-confirm-body">
                  {{ $t('tenantInvitation.confirmInviteBody', {
                    email: addConfirmEmail,
                    role: addConfirmRoleLabel,
                  }) }}
                </div>
                <div class="invite-popup-footer">
                  <t-button v-if="addDialogStep === 'form'" variant="outline" :disabled="adding"
                    @click="invitePopupVisible = false">
                    {{ $t('common.cancel') }}
                  </t-button>
                  <t-button v-else variant="outline" :disabled="adding" @click="goBackToForm">
                    {{ $t('common.back') }}
                  </t-button>
                  <t-button theme="primary" :loading="adding" @click="submitAdd">
                    {{ dialogConfirmLabel }}
                  </t-button>
                </div>
              </div>
            </template>
          </t-popup>
          <!-- Share-link generator. Sits next to the invite-by-email
               popup so the two flows live side-by-side: "I know who"
               (email input) vs "I don't" (one link, group chat). -->
          <t-popup v-if="canManage" v-model="shareLinkPopupVisible" trigger="click" placement="bottom-end"
            destroy-on-close overlay-class-name="wk-popover wk-popover--form member-invite-popup-overlay">
            <t-button theme="default" variant="text" size="small" class="members-list-add-btn"
              :title="$t('tenantInvitation.shareLink.button')"
              :aria-label="$t('tenantInvitation.shareLink.button')">
              <template #icon><t-icon name="link" /></template>
              {{ $t('tenantInvitation.shareLink.button') }}
            </t-button>
            <template #content>
              <div class="member-invite-popup-inner" @click.stop>
                <div class="member-invite-popup-title">
                  {{
                    shareLinkResult
                      ? $t('tenantInvitation.shareLink.resultTitle')
                      : $t('tenantInvitation.shareLink.dialogTitle')
                  }}
                </div>
                <div v-if="!shareLinkResult" class="member-invite-form">
                  <p class="invite-confirm-body">
                    {{ $t('tenantInvitation.shareLink.description', { days: INVITATION_TTL_DAYS }) }}
                  </p>
                  <t-form :data="shareLinkForm" :label-width="80">
                    <t-form-item :label="$t('tenantMember.add.roleLabel')" name="role">
                      <t-select v-model="shareLinkForm.role" :options="roleOptions"
                        :popup-props="roleSelectPopupProps" />
                    </t-form-item>
                  </t-form>
                </div>
                <div v-else class="share-link-result">
                  <p class="invite-confirm-body">
                    {{ $t('tenantInvitation.shareLink.resultBody') }}
                  </p>
                  <div class="share-link-row">
                    <input class="share-link-row__input"
                      :value="absoluteInviteURL(shareLinkResult.invite_url || '')"
                      readonly @click="($event.target as HTMLInputElement).select()" />
                    <t-button size="small" theme="primary" variant="outline"
                      @click="copyText(absoluteInviteURL(shareLinkResult.invite_url || ''))">
                      <template #icon><t-icon name="copy" /></template>
                      {{ $t('tenantInvitation.copyLink') }}
                    </t-button>
                  </div>
                </div>
                <div class="invite-popup-footer">
                  <t-button v-if="!shareLinkResult" variant="outline" :disabled="creatingShareLink"
                    @click="shareLinkPopupVisible = false">
                    {{ $t('common.cancel') }}
                  </t-button>
                  <t-button v-else variant="outline" @click="shareLinkPopupVisible = false">
                    {{ $t('common.close') }}
                  </t-button>
                  <t-button v-if="!shareLinkResult" theme="primary" :loading="creatingShareLink"
                    @click="submitShareLink">
                    {{ $t('tenantInvitation.shareLink.generate') }}
                  </t-button>
                </div>
              </div>
            </template>
          </t-popup>
        </div>
      </div>
      <p class="section-description">
        {{ $t('tenantMember.sectionDescription') }}
        <a
          class="doc-link"
          :href="docsUrl('tenantAuth')"
          target="_blank"
          rel="noopener noreferrer"
        >
          {{ $t('tenantMember.learnRbacGuide') }}
          <t-icon name="link" class="link-icon" />
        </a>
      </p>
    </div>

    <div class="members-tabbar">
      <t-tabs v-model="activeListTab" class="members-tabs">
        <t-tab-panel value="members">
          <template #label>
            <span class="members-tab-label"><t-icon name="usergroup" size="16px" />
              {{ $t('tenantMember.listTitle') }}<span class="members-list-count-badge">{{ membersTotal }}</span>
            </span>
          </template>
        </t-tab-panel>
        <t-tab-panel v-if="canManage" value="invitations">
          <template #label>
            <span class="members-tab-label"><t-icon name="mail" size="16px" />
              {{ $t('tenantInvitation.pendingSectionTitle') }}<span class="members-list-count-badge">{{ invitationsTotal }}</span>
            </span>
          </template>
        </t-tab-panel>
      </t-tabs>
      <t-input v-show="activeListTab === 'members'" v-model="searchQuery" class="members-list-search"
        :placeholder="$t('tenantMember.searchPlaceholder')" :aria-label="$t('tenantMember.searchPlaceholder')" clearable>
        <template #prefix-icon><t-icon name="search" size="16px" /></template>
      </t-input>
    </div>

    <div class="members-tab-layout">
      <div v-if="canManage" v-show="activeListTab === 'invitations'" class="pending-invitations-section">
        <div class="pending-invitations-header">
          <span class="pending-invitations-desc">
            {{ $t('tenantInvitation.pendingSectionDesc', { days: INVITATION_TTL_DAYS }) }}
          </span>
        </div>
        <div v-if="invitationsLoading" class="loading-inline">
          <t-loading size="small" />
          <span>{{ $t('tenantMember.loading') }}</span>
        </div>
        <div v-else-if="invitationsError" class="error-inline">
          <t-alert theme="error" :message="invitationsError">
            <template #operation>
              <t-button size="small" @click="loadInvitations">{{ $t('tenantMember.retry') }}</t-button>
            </template>
          </t-alert>
        </div>
        <div v-else-if="invitationsTotal === 0" class="pending-invitations-empty">
          {{ $t('tenantInvitation.pendingEmpty') }}
        </div>
        <div v-else class="data-table-shell data-table-shell--with-footer pending-invitations-table">
          <div class="data-table-shell__scroll">
            <t-table row-key="id" :data="invitations" :columns="invitationColumns" size="medium" hover>
              <template #invitee="{ row }">
                <div class="member-cell">
                  <template v-if="row.is_share_link">
                    <span class="member-name share-link-title">
                      <t-icon name="link" size="14px" />
                      {{ $t('tenantInvitation.shareLink.cellTitle') }}
                    </span>
                    <span class="member-email">
                      {{ (row.accepted_count ?? 0) > 0
                        ? $t('tenantInvitation.shareLink.cellAccepted', { count: row.accepted_count })
                        : $t('tenantInvitation.shareLink.cellEmpty') }}
                    </span>
                  </template>
                  <template v-else>
                    <span class="member-name">{{ inviteePrimary(row) }}</span>
                    <span v-if="row.invitee_email && row.invitee_name" class="member-email">{{ row.invitee_email
                      }}</span>
                  </template>
                </div>
              </template>
              <template #role="{ row }">
                <t-tag :theme="roleTagTheme(row.role)" size="small">
                  {{ $t('tenantMember.role.' + row.role) }}
                </t-tag>
              </template>
              <template #inviter="{ row }">
                <span>{{ inviterPrimary(row) }}</span>
              </template>
              <template #expires_at="{ row }">{{ formatDate(row.expires_at) }}</template>
              <template #status="{ row }">
                <t-tag :theme="invitationStatusTheme(row.status)" size="small">
                  {{ row.is_share_link && row.status === 'pending'
                    ? $t('tenantInvitation.status.shareLinkActive')
                    : $t('tenantInvitation.status.' + row.status) }}
                </t-tag>
              </template>
              <template #actions="{ row }">
                <!-- Per-row "copy link" for active share-link rows.
                     Icon-only with tooltip so two actions ("copy" +
                     "revoke") fit inside the actions column without
                     clipping; the full label was too wide. -->
                <t-tooltip v-if="row.status === 'pending' && row.invite_url"
                  :content="$t('tenantInvitation.copyLink')" placement="top">
                  <t-button shape="square" variant="text" size="small"
                    @click="copyText(absoluteInviteURL(row.invite_url))">
                    <template #icon><t-icon name="copy" /></template>
                  </t-button>
                </t-tooltip>
                <!-- Inline popconfirm anchored to the revoke button.
                       Avoids spawning a top-level modal for a simple
                       yes/no decision; the popover stays inside the
                       table cell so the user keeps spatial context. -->
                <t-popconfirm v-if="row.status === 'pending'" theme="warning"
                  :content="row.is_share_link
                    ? $t('tenantInvitation.shareLink.revokeConfirm')
                    : $t('tenantInvitation.revoke.confirmBody', {
                        email: row.invitee_email || row.invitee_user_id,
                      })"
                  :confirm-btn="{ content: $t('tenantInvitation.revoke.confirm'), theme: 'danger' }"
                  :cancel-btn="$t('common.cancel')" placement="left" @confirm="doRevokeInvitation(row)">
                  <t-tooltip :content="$t('tenantInvitation.revoke.button')" placement="top">
                    <t-button theme="danger" shape="square" variant="text" size="small">
                      <template #icon><t-icon name="close" /></template>
                    </t-button>
                  </t-tooltip>
                </t-popconfirm>
              </template>
            </t-table>
          </div>
          <div v-if="invitationsTotal > 0" class="data-table-shell__pager">
            <t-pagination v-model="invitationsPage" v-model:page-size="invitationsPageSize" :total="invitationsTotal"
              size="small" :show-jumper="false" show-page-number :show-page-size="invitationsTotal > 10"
              :page-size-options="INVITATIONS_PAGE_SIZE_OPTIONS" @change="onInvitationsPageChange" />
          </div>
        </div>
      </div>

      <div v-show="activeListTab === 'members'" class="members-list-wrap">
        <div v-if="loading && members.length === 0" class="loading-inline">
          <t-loading size="small" />
          <span>{{ $t('tenantMember.loading') }}</span>
        </div>
        <div v-else-if="error" class="error-inline">
          <t-alert theme="error" :message="error">
            <template #operation>
              <t-button size="small" @click="loadMembers">{{ $t('tenantMember.retry') }}</t-button>
            </template>
          </t-alert>
        </div>
        <div v-else-if="membersTotal === 0" class="empty-state">
          <t-empty :description="searchQuery.trim()
            ? $t('tenantMember.emptySearch', { q: searchQuery })
            : $t('tenantMember.empty')
            " />
        </div>
        <div v-else class="data-table-shell data-table-shell--with-footer">
          <div class="data-table-shell__scroll">
            <t-table row-key="user_id" :data="members" :columns="columns" size="medium" hover :loading="loading">
              <template #member="{ row }">
                <div class="member-cell">
                  <span class="member-name">{{ memberPrimary(row) }}</span>
                  <span v-if="memberSecondary(row)" class="member-email">{{ memberSecondary(row) }}</span>
                </div>
              </template>
              <template #role="{ row }">
                <div class="role-cell">
                  <!-- Role edits on the current user's own row are allowed.
                       Backend UpdateRole already rejects demoting the last
                       Owner (409 / ErrLastOwner); the previous
                       `row.user_id !== currentUserId` guard blocked the
                       common "promote B, then demote myself to Admin and
                       stay" ownership handoff even when another Owner
                       already exists. Remove stays gated below — leaving
                       the space is TenantInfo's leave flow. -->
                  <t-select v-if="canManage" :model-value="row.role"
                    class="member-role-select" :borderless="true" :popup-props="roleSelectPopupProps"
                    :aria-label="`${memberPrimary(row)} · ${$t('tenantMember.columns.role')}`"
                    @change="(val: string) => onRoleChange(row, val)">
                    <template #prefixIcon><t-icon :name="roleIcon(row.role)" size="14px" /></template>
                    <t-option v-for="opt in roleOptions" :key="opt.value" :value="opt.value" :label="opt.label">
                      <span class="role-option">
                        <t-icon :name="roleIcon(opt.value)" class="role-option-icon" />
                        <span>{{ opt.label }}</span>
                      </span>
                    </t-option>
                  </t-select>
                  <span v-else class="member-role-label">
                    <t-icon :name="roleIcon(row.role)" size="14px" />
                    {{ $t('tenantMember.role.' + row.role) }}
                  </span>
                </div>
              </template>
              <template #joined_at="{ row }">{{ formatDate(row.joined_at) }}</template>
              <template #actions="{ row }">
                <t-popconfirm
                  v-if="canManage && row.user_id !== currentUserId"
                  :content="$t('tenantMember.remove.confirmBody', { name: row.username || row.email })"
                  :confirm-btn="{ content: $t('tenantMember.remove.confirm'), theme: 'danger' }"
                  :cancel-btn="{ content: $t('common.cancel') }"
                  placement="left"
                  @confirm="removeRow(row)">
                  <t-tooltip :content="$t('tenantMember.remove.button')" placement="top">
                    <t-button theme="danger" shape="square" variant="text" size="small" @click.stop>
                      <template #icon><t-icon name="user-clear" /></template>
                    </t-button>
                  </t-tooltip>
                </t-popconfirm>
              </template>
            </t-table>
          </div>
          <div v-if="membersTotal > 0" class="data-table-shell__pager">
            <t-pagination v-model="membersPage" v-model:page-size="membersPageSize" :total="membersTotal" size="small"
              :show-jumper="false" show-page-number :show-page-size="membersTotal > 10" :page-size-options="MEMBERS_PAGE_SIZE_OPTIONS"
              @change="onMembersPageChange" />
          </div>
        </div>
      </div>

    </div>

    <!-- Audit log drawer. Only rendered for Admin+ because the backend
         route is g.Admin()-gated; rendering it for lower roles would
         just produce an unhelpful 403. Lazy-loaded on first open. -->
    <SettingDrawer v-if="canViewAudit" v-model:visible="auditDrawerVisible"
      :title="$t('tenantMember.audit.tabLabel')" width="1120px" :min-width="720" :max-width="1600"
      storage-key="setting-drawer:width:tenant-members-audit" :hide-footer="true"
      drawer-class-name="tenant-members-audit-drawer">
      <div class="audit-drawer-inner audit-panel audit-panel--drawer">
        <div class="audit-header">
          <span class="audit-desc">{{ $t('tenantMember.audit.description') }}</span>
          <t-button variant="text" size="small" class="audit-refresh-btn"
            :loading="auditRefreshing" :disabled="auditRefreshing" @click="reloadAuditLog">
            <template #icon><t-icon name="refresh" /></template>
            {{ $t('tenantMember.audit.refresh') }}
          </t-button>
        </div>

        <div class="audit-drawer-fill">
          <div v-if="auditError" class="audit-drawer-branch audit-drawer-branch--error">
            <div class="error-inline">
              <t-alert theme="error" :message="auditError">
                <template #operation>
                  <t-button size="small" @click="reloadAuditLog">
                    {{ $t('tenantMember.retry') }}
                  </t-button>
                </template>
              </t-alert>
            </div>
          </div>

          <div v-else-if="!auditLoading && auditEntries.length === 0"
            class="audit-drawer-branch audit-drawer-branch--empty empty-state empty-state--audit">
            <t-empty :description="$t('tenantMember.audit.empty')" />
          </div>

          <div v-else class="audit-scroll-area narrow-scrollbar audit-drawer-branch" ref="auditScrollRoot">
            <div class="data-table-shell audit-table-shell">
              <t-table
                row-key="id"
                :data="auditEntries"
                :columns="auditColumns"
                size="medium"
                hover
                expand-on-row-click
                :expanded-row-keys="auditExpandedRowKeys"
                @expand-change="onAuditExpandChange"
              >
                <template #created_at="{ row }">
                  <div class="audit-time">
                    <span class="audit-time-date">{{ formatAuditDatePart(row.created_at) }}</span>
                    <span class="audit-time-clock">{{ formatAuditTimePart(row.created_at) }}</span>
                  </div>
                </template>
                <template #actor="{ row }">
                  <div class="audit-actor">
                    <span class="audit-actor-name">
                      {{ row.actor_user_id ? actorDisplayName(row.actor_user_id) :
                        $t('tenantMember.audit.systemActor') }}
                    </span>
                    <span v-if="row.actor_role" class="audit-actor-role">
                      {{ $t('tenantMember.role.' + row.actor_role) }}
                    </span>
                  </div>
                </template>
                <template #action="{ row }">
                  <t-tag :theme="auditActionTheme(row.action)" size="small" variant="light-outline">
                    {{ formatAuditAction(row.action) }}
                  </t-tag>
                </template>
                <template #target="{ row }">
                  <div class="audit-target">
                    <span v-if="auditTargetSubject(row)" class="audit-target-key">{{ auditTargetSubject(row) }}</span>
                    <span v-if="auditTargetDiff(row)" class="audit-target-diff">{{ auditTargetDiff(row) }}</span>
                    <span v-else-if="!auditTargetSubject(row)" class="audit-target-empty">—</span>
                  </div>
                </template>
                <template #request_path="{ row }">
                  <span v-if="row.request_path" class="audit-path">
                    <span v-if="row.request_method" class="audit-method">{{ row.request_method }}</span>
                    {{ row.request_path }}
                  </span>
                  <span v-else class="audit-target-empty">—</span>
                </template>
                <template #outcome="{ row }">
                  <t-tag :theme="auditOutcomeTheme(row.outcome)" size="small" variant="light">
                    {{ $t('tenantMember.audit.outcome.' + row.outcome) }}
                  </t-tag>
                </template>
                <template #expandedRow="{ row }">
                  <div class="audit-expanded">
                    <div class="audit-expanded-grid">
                      <div class="audit-expanded-cell">
                        <span class="audit-expanded-label">{{ $t('tenantMember.audit.expanded.actorId') }}</span>
                        <span class="audit-expanded-value mono">{{ row.actor_user_id || '—' }}</span>
                      </div>
                      <div v-if="row.target_user_id" class="audit-expanded-cell">
                        <span class="audit-expanded-label">{{ $t('tenantMember.audit.expanded.targetUserId') }}</span>
                        <span class="audit-expanded-value mono">{{ row.target_user_id }}</span>
                      </div>
                      <div v-if="row.target_type" class="audit-expanded-cell">
                        <span class="audit-expanded-label">{{ $t('tenantMember.audit.expanded.targetType') }}</span>
                        <span class="audit-expanded-value mono">{{ row.target_type }}</span>
                      </div>
                      <div v-if="row.target_id" class="audit-expanded-cell">
                        <span class="audit-expanded-label">{{ $t('tenantMember.audit.expanded.targetId') }}</span>
                        <span class="audit-expanded-value mono">{{ row.target_id }}</span>
                      </div>
                    </div>
                    <div class="audit-expanded-details">
                      <span class="audit-expanded-label">{{ $t('tenantMember.audit.expanded.details') }}</span>
                      <pre class="audit-expanded-json mono">{{ auditDetailsJSON(row) }}</pre>
                    </div>
                  </div>
                </template>
              </t-table>
            </div>

            <!-- 触底 sentinel：IntersectionObserver root 指向 audit-scroll-area -->
            <div ref="auditLoadSentinelEl" class="audit-load-sentinel" aria-hidden="true" />

            <div v-if="auditLoading && auditEntries.length > 0" class="audit-loading-more">
              <t-loading size="small" />
              <span>{{ $t('tenantMember.loading') }}</span>
            </div>

            <p v-if="!auditHasMore && auditEntries.length > 0 && !auditLoading" class="audit-end-hint">
              {{ $t('tenantMember.audit.end') }}
            </p>
          </div>
        </div>
      </div>
    </SettingDrawer>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onUnmounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import SettingDrawer from '@/components/settings/SettingDrawer.vue'
import { copyWithToast } from '@/utils/clipboard'
import { useAuthStore } from '@/stores/auth'
import { AUDIT_ACTION_I18N_ROOTS } from '@/i18n/auditActionRegistry'
import { auditActionLabel } from '@/i18n/auditActionLabel'
import {
  listMembers,
  updateMemberRole,
  removeMember,
  type TenantMember,
  type TenantRole,
} from '@/api/tenant/members'
import {
  listTenantInvitations,
  createInvitation,
  createInviteLink,
  revokeInvitation,
  type TenantInvitation,
} from '@/api/tenant/invitations'
import { docsUrl } from '@/utils/docsUrl'
import {
  listAuditLog,
  type AuditLog,
  type AuditAction,
  type AuditOutcome,
} from '@/api/tenant/audit-log'

const { t, tm, locale } = useI18n()
const authStore = useAuthStore()

/** 悬停层限制在视口内，内容由内部滚动 */
const permissionsPopupInnerStyle = {
  boxSizing: 'border-box' as const,
  padding: '0',
  width: 'min(520px, calc(100vw - 24px))',
  maxWidth: 'min(520px, calc(100vw - 24px))',
  maxHeight: 'min(400px, 65vh)',
  overflow: 'hidden',
}

// State
const members = ref<TenantMember[]>([])
const loading = ref(false)
const error = ref('')
const adding = ref(false)
/** 邀请流程：锚在列表头「+」按钮旁的弹出层（非居中模态）。 */
const invitePopupVisible = ref(false)
// share-link generator state (separate popup next to the email
// invite). shareLinkResult is non-null after a successful create —
// the popup then switches into "here's your link, copy it" mode.
const shareLinkPopupVisible = ref(false)
const shareLinkForm = reactive<{ role: TenantRole }>({ role: 'contributor' })
const creatingShareLink = ref(false)
const shareLinkResult = ref<TenantInvitation | null>(null)
// Two-step invite inside the popup: 'form' renders the email/role inputs;
// 'confirm' swaps the body for an in-place summary; primary CTA toggles label.
const addDialogStep = ref<'form' | 'confirm'>('form')
const addFormRef = ref<any>(null)
const searchQuery = ref('')
const activeListTab = ref('members')
/** 已应用到服务端筛选的检索词（相对输入框防抖） */
const memberSearchQ = ref('')
const MEMBER_SEARCH_DEBOUNCE_MS = 320
const DEFAULT_MEMBERS_PAGE_SIZE = 20
let memberSearchDebounceTimer: number | undefined
let membersRequestSeq = 0
let membersDisposed = false

const membersTotal = ref(0)
const membersPage = ref(1)
const membersPageSize = ref(DEFAULT_MEMBERS_PAGE_SIZE)

const invitationsTotal = ref(0)
const invitationsPage = ref(1)
const invitationsPageSize = ref(20)

/** 历次分页载荷里见过的成员展示字段，补齐审计表里不在当前页的 user id */
const memberDisplayByUserId = reactive<Record<string, { username?: string; email?: string }>>({})

// Pending invitations live alongside members but in a distinct section
// at the top of the Members tab — they're "people we've asked to
// join but haven't yet accepted", and conflating them with the
// authoritative roster would mislead an Owner trying to see who
// actually has access. The load happens on the same trigger as the
// members fetch so the screen renders both at once.
const invitations = ref<TenantInvitation[]>([])
const invitationsLoading = ref(false)
const invitationsError = ref('')
let invitationsRequestSeq = 0
// Invitation TTL is mirrored from the backend constant
// (defaultInvitationTTL in tenant_invitation.go). Kept as a UI string
// for the section description; the authoritative number comes from
// the server's expires_at on each row.
const INVITATION_TTL_DAYS = 7

const MEMBERS_PAGE_SIZE_OPTIONS = [10, 20, 50, 100]
const INVITATIONS_PAGE_SIZE_OPTIONS = [10, 20, 50, 100]

// Audit log moved out of t-tabs into a right-side drawer; this flag
// controls its visibility. Default closed — most operators come here
// to manage members, not to audit. Lazy-load logic is wired through
// openAuditDrawer() rather than a watch() on the visibility flag so a
// re-open of the drawer doesn't re-trigger a fetch the user didn't ask
// for (they have an explicit "refresh" button inside the drawer).
const auditDrawerVisible = ref(false)

// Audit-log state. Backend cursor-paged by descending id (`after_id`);
// frontend appends rows when the sentinel scrolls into view. When
// `next_cursor` is 0, `auditHasMore` becomes false and loading stops.
const auditEntries = ref<AuditLog[]>([])
const auditLoading = ref(false)
// 仅「重置/刷新」请求在途时为 true；分页加载不会禁用刷新按钮。
const auditRefreshing = ref(false)
const auditError = ref('')
const auditCursor = ref<number>(0) // 0 = "from the top"
const auditHasMore = ref(true)
const auditLoadedOnce = ref(false)
const AUDIT_PAGE_SIZE = 50
let auditRequestSeq = 0

/** 抽屉内滚动根与触底 sentinel，用于游标分页自动加载下一页（见 attachAuditInfiniteScroll） */
const auditScrollRoot = ref<HTMLElement | null>(null)
const auditLoadSentinelEl = ref<HTMLElement | null>(null)
let auditScrollObserver: IntersectionObserver | null = null

// Add dialog model — reset on each open. Default role is contributor:
// inviting a fresh member with viewer is too restrictive for the
// expected "let them collaborate on KBs" use case, and admin/owner
// should be a deliberate promote step after the user accepts.
const addForm = reactive<{ email: string; role: TenantRole }>({
  email: '',
  role: 'contributor',
})

// Role-aware gates. The server enforces every mutation; UI gates here
// are presentational only, matching the security note in stores/auth.ts.
const currentRole = computed<TenantRole | ''>(() => (authStore.currentTenantRole || '') as TenantRole | '')
// Cross-tenant superusers (org-level operators) bypass the Owner gate
// on the server (see middleware/rbac.go RequireRole). The UI must
// mirror that or the buttons would be invisible to the exact admins
// who actually need them. Local Owners of their own tenant come in via
// the role branch.
const canManage = computed(
  () => currentRole.value === 'owner' || authStore.canAccessAllTenants === true,
)
// 每次解析到有效空间就递增，驱动邀请列表重载；lastLoaded 记录已消费的信号。
const invitationReloadSignal = ref(0)
// 空间切换后下一次邀请加载需要重置分页；由同步 watcher 置位，批处理 watcher 消费。
let invitationsResetPending = false
// 同步响应降权：批处理 watcher 会合并同一拍内的 owner -> contributor -> owner，
// 导致在途邀请请求的 loading 永远无法被清除，因此必须在变化当下立即废弃请求。
watch(
  canManage,
  (allowed) => {
    if (!allowed) {
      activeListTab.value = 'members'
      invalidateInvitationsRequest()
    } else if (activeTenantId.value) {
      invitationReloadSignal.value += 1
    }
  },
  { flush: 'sync' },
)
// Admin+ (and cross-tenant superusers) can view the audit log. Mirrors
// the server's g.Admin() guard on /tenants/:id/audit-log so we don't
// render a tab that would just 403.

const canViewAudit = computed(
  () =>
    currentRole.value === 'owner' ||
    currentRole.value === 'admin' ||
    authStore.canAccessAllTenants === true,
)
// 同步废弃：与 canManage 相同，避免同一拍内的降权再恢复让审计 loading 卡死。
watch(
  canViewAudit,
  (allowed) => {
    if (!allowed) invalidateAuditRequest({ closeDrawer: true })
  },
  { flush: 'sync' },
)
const currentUserId = computed(() => authStore.user?.id ?? '')

// Use the active tenant id from the auth store; the route only allows
// :id == active tenant (auth middleware enforces membership), so we
// don't expose a tenant picker here.
// 切空间时 effectiveTenantId 先于页面刷新更新，currentTenantId 仍指向归属空间。
const activeTenantId = computed(() =>
  Number(authStore.effectiveTenantId ?? authStore.currentTenantId ?? 0),
)

const roleOptions = computed(() => [
  { label: t('tenantMember.role.owner'), value: 'owner' },
  { label: t('tenantMember.role.admin'), value: 'admin' },
  { label: t('tenantMember.role.contributor'), value: 'contributor' },
  { label: t('tenantMember.role.viewer'), value: 'viewer' },
])

/** 下拉层须高于邀请浮层（3050）与组织设置全屏遮罩，否则会被压住 */
const roleSelectPopupProps = {
  zIndex: 6200,
  overlayClassName: 'tenant-members-role-select-popup',
}

// Static role-permissions matrix. The keys reference i18n strings under
// `tenantMember.permissions.*` so each locale can rephrase per culture.
// Keep this aligned with the design-doc §4.3 matrix and the actual
// PR 2 enforcement; if a permission moves between roles, update both
// sides in the same PR.
type RolePerm = { key: string; has: boolean }
const roleMatrixOrder: TenantRole[] = ['owner', 'admin', 'contributor', 'viewer']
const roleMatrix: Record<TenantRole, RolePerm[]> = {
  owner: [
    { key: 'manageMembers', has: true },
    { key: 'manageTenantConfig', has: true },
    { key: 'manageInfra', has: true },
    { key: 'createOwnKB', has: true },
    { key: 'readAll', has: true },
  ],
  admin: [
    { key: 'manageMembers', has: false },
    { key: 'manageTenantConfig', has: false },
    { key: 'manageInfra', has: true },
    { key: 'createOwnKB', has: true },
    { key: 'readAll', has: true },
  ],
  contributor: [
    { key: 'manageMembers', has: false },
    { key: 'manageTenantConfig', has: false },
    { key: 'manageInfra', has: false },
    { key: 'createOwnKB', has: true },
    { key: 'readAll', has: true },
  ],
  viewer: [
    { key: 'manageMembers', has: false },
    { key: 'manageTenantConfig', has: false },
    { key: 'manageInfra', has: false },
    { key: 'createOwnKB', has: false },
    { key: 'readAll', has: true },
  ],
}

function roleMatrixIcon(role: TenantRole): string {
  switch (role) {
    case 'owner':
      return 'user-vip-filled'
    case 'admin':
      return 'user-safety'
    case 'contributor':
      return 'edit'
    default:
      return 'browse'
  }
}

const columns = computed(() => [
  { colKey: 'member', title: t('tenantMember.columns.member'), ellipsis: true, minWidth: 230 },
  { colKey: 'role', title: t('tenantMember.columns.role'), width: 168 },
  { colKey: 'joined_at', title: t('tenantMember.columns.joinedAt'), width: 154 },
  { colKey: 'actions', title: t('tenantMember.columns.operations'), width: 88, align: 'left' },
])

function memberPrimary(row: { username?: string; email?: string }) {
  return row.username?.trim() || row.email?.trim() || '—'
}

function memberSecondary(row: { username?: string; email?: string }) {
  const name = row.username?.trim()
  const mail = row.email?.trim()
  if (name && mail) return mail
  return ''
}

const addFormRules = {
  email: [
    { required: true, message: t('tenantMember.errors.emailRequired'), trigger: 'blur' },
    { email: true, message: t('tenantMember.errors.emailFormat'), trigger: 'blur' },
  ],
  role: [{ required: true, message: t('tenantMember.errors.roleRequired'), trigger: 'change' }],
}

// Pretty role tag colour: Owner stands out, Admin is warning, the rest
// stay neutral so the table doesn't become a confetti cannon.
function roleTagTheme(role: TenantRole): 'primary' | 'warning' | 'success' | 'default' {
  switch (role) {
    case 'owner':
      return 'primary'
    case 'admin':
      return 'warning'
    case 'contributor':
      return 'success'
    default:
      return 'default'
  }
}

/** 成员表/下拉与权限矩阵共用图标（crown 不在 tdesign-icons-vue-next 中）。 */
function roleIcon(role: TenantRole | string): string {
  if (role === 'owner' || role === 'admin' || role === 'contributor' || role === 'viewer') {
    return roleMatrixIcon(role as TenantRole)
  }
  return 'user'
}

function formatDate(s: string | undefined): string {
  if (!s) return '-'
  try {
    const d = new Date(s)
    return new Intl.DateTimeFormat(locale.value || 'zh-CN', {
      year: 'numeric',
      month: '2-digit',
      day: '2-digit',
      hour: '2-digit',
      minute: '2-digit',
    }).format(d)
  } catch {
    return s
  }
}

function rememberMembersForAudit(rows: TenantMember[]) {
  for (const m of rows) {
    memberDisplayByUserId[m.user_id] = { username: m.username, email: m.email }
  }
}

/** 取消尚未发送的成员搜索；已发出的请求由序号校验丢弃迟到响应。 */
function cancelMemberSearchDebounce() {
  window.clearTimeout(memberSearchDebounceTimer)
  memberSearchDebounceTimer = undefined
}

/** 输入或空间变化后，立即清除不再属于当前视图的列表状态。 */
function invalidateMembersRequest() {
  membersRequestSeq += 1
  cancelMemberSearchDebounce()
  members.value = []
  membersTotal.value = 0
  error.value = ''
  loading.value = false
}

/** 仅当前空间、检索词和分页对应的请求可以更新成员列表。 */
async function loadMembers() {
  const tenantId = activeTenantId.value
  if (membersDisposed || !tenantId) return

  const rawQuery = searchQuery.value
  const query = rawQuery.trim()
  // 重试或分页恰好遇到防抖时，直接应用最新输入，避免再补发一次旧条件查询。
  if (memberSearchDebounceTimer !== undefined || memberSearchQ.value !== query) {
    membersPage.value = 1
  }
  cancelMemberSearchDebounce()
  memberSearchQ.value = query
  const requestSeq = ++membersRequestSeq
  const page = membersPage.value
  const pageSize = membersPageSize.value
  const ownsRequest = () => !membersDisposed
    && requestSeq === membersRequestSeq
    && tenantId === activeTenantId.value
    && rawQuery === searchQuery.value
    && query === memberSearchQ.value
  // 分页组件可能先更新 v-model，下一拍才触发 change；这段间隙也不能接收旧响应。
  const matchesRequest = () => ownsRequest()
    && page === membersPage.value
    && pageSize === membersPageSize.value
  let responseAccepted = false

  loading.value = true
  error.value = ''
  try {
    const resp = await listMembers(tenantId, {
      page,
      page_size: pageSize,
      q: query || undefined,
    })
    if (!matchesRequest()) return
    responseAccepted = true
    if (resp.success && resp.data) {
      const total = resp.data.total ?? 0
      const ps = resp.data.page_size ?? pageSize
      const safePs = Math.max(1, ps)
      const maxPage = Math.max(1, Math.ceil(total / safePs))
      if (page > maxPage) {
        membersPage.value = maxPage
        await loadMembers()
        return
      }
      members.value = resp.data.members ?? []
      membersTotal.value = total
      if (typeof resp.data.page === 'number' && resp.data.page > 0) {
        membersPage.value = resp.data.page
      }
      if (typeof resp.data.page_size === 'number' && resp.data.page_size > 0) {
        membersPageSize.value = resp.data.page_size
      }
      rememberMembersForAudit(members.value)
    } else {
      error.value = resp.message || t('tenantMember.errors.generic')
    }
  } catch (err: any) {
    if (!matchesRequest()) return
    responseAccepted = true
    error.value = err?.message || t('tenantMember.errors.generic')
  } finally {
    // 已接收的响应可以校正分页；旧请求或页码回退前的父请求不能结束新请求的 loading。
    if (ownsRequest() && (responseAccepted || matchesRequest())) {
      loading.value = false
    }
  }
}

function onMembersPageChange() {
  void loadMembers()
}

watch(searchQuery, () => {
  // 同一拍内清空再输入同词也要使旧查询失效，不能等防抖结束才递增序号。
  invalidateMembersRequest()
  if (membersDisposed || !activeTenantId.value) return
  const scheduledSeq = membersRequestSeq
  memberSearchDebounceTimer = window.setTimeout(() => {
    if (membersDisposed || scheduledSeq !== membersRequestSeq) return
    memberSearchDebounceTimer = undefined
    memberSearchQ.value = searchQuery.value.trim()
    membersPage.value = 1
    void loadMembers()
  }, MEMBER_SEARCH_DEBOUNCE_MS)
}, { flush: 'sync' })

onBeforeUnmount(() => {
  membersDisposed = true
  invalidateMembersRequest()
  invalidateInvitationsRequest()
  invalidateAuditRequest({ closeDrawer: false })
})

// ---- Pending invitations ------------------------------------------------

const invitationColumns = computed(() => [
  { colKey: 'invitee', title: t('tenantInvitation.columns.invitee'), ellipsis: true, minWidth: 160 },
  { colKey: 'role', title: t('tenantInvitation.columns.role'), width: 110 },
  { colKey: 'inviter', title: t('tenantInvitation.columns.inviter'), ellipsis: true, minWidth: 140 },
  { colKey: 'expires_at', title: t('tenantInvitation.columns.expiresAt'), width: 160 },
  { colKey: 'status', title: t('tenantInvitation.columns.status'), width: 100 },
  ...(canManage.value
    ? [{ colKey: 'actions', title: t('tenantInvitation.columns.operations'), width: 120, align: 'left' as const }]
    : []),
])

function invitationStatusTheme(s: TenantInvitation['status']): 'primary' | 'success' | 'warning' | 'danger' | 'default' {
  switch (s) {
    case 'pending':
      return 'primary'
    case 'accepted':
      return 'success'
    case 'declined':
    case 'revoked':
      return 'warning'
    case 'expired':
      return 'danger'
    default:
      return 'default'
  }
}

function inviteePrimary(row: TenantInvitation): string {
  return row.invitee_name?.trim() || row.invitee_email?.trim() || row.invitee_user_id
}

function inviterPrimary(row: TenantInvitation): string {
  return row.inviter_name?.trim() || row.inviter_email?.trim() || row.invited_by || '—'
}

/** 切空间、降权或卸载时废弃在途邀请请求，并清空不再属于当前视图的邀请状态。 */
function invalidateInvitationsRequest() {
  invitationsRequestSeq += 1
  invitations.value = []
  invitationsTotal.value = 0
  invitationsError.value = ''
  invitationsLoading.value = false
}

// loadInvitations is called from the same trigger as loadMembers so
// the Members tab can render the pending section without an extra
// round-trip latency budget. canManage gates the fetch — viewers /
// contributors / admins-without-management see no pending section at
// all (the route returns 200 but listing pending invites to those
// roles would be UX noise; the route layer is Viewer+ for the read
// itself). Only the response of the latest tenant/permission/page
// request may update the list (see invalidateInvitationsRequest).
async function loadInvitations() {
  const tenantId = activeTenantId.value
  if (membersDisposed || !tenantId || !canManage.value) {
    invalidateInvitationsRequest()
    return
  }

  const page = invitationsPage.value
  const pageSize = invitationsPageSize.value
  const requestSeq = ++invitationsRequestSeq
  const ownsRequest = () => !membersDisposed
    && requestSeq === invitationsRequestSeq
    && tenantId === activeTenantId.value
    && canManage.value
  // 分页值可能已经变化但 change 尚未触发；这段间隙里的旧响应同样不能写入当前视图。
  const matchesRequest = () => ownsRequest()
    && page === invitationsPage.value
    && pageSize === invitationsPageSize.value
  let responseAccepted = false

  invitationsLoading.value = true
  invitationsError.value = ''
  try {
    const resp = await listTenantInvitations(tenantId, {
      page,
      page_size: pageSize,
    })
    if (!matchesRequest()) return
    responseAccepted = true
    if (resp.success && resp.data) {
      const total = resp.data.total ?? 0
      const ps = resp.data.page_size ?? pageSize
      const safePs = Math.max(1, ps)
      const maxPage = Math.max(1, Math.ceil(total / safePs))
      if (page > maxPage) {
        // 回退子请求接管 loading；父请求结束时会因序号已变而不再修改状态。
        invitationsPage.value = maxPage
        await loadInvitations()
        return
      }
      invitations.value = resp.data.invitations ?? []
      invitationsTotal.value = total
      if (typeof resp.data.page === 'number' && resp.data.page > 0) {
        invitationsPage.value = resp.data.page
      }
      if (typeof resp.data.page_size === 'number' && resp.data.page_size > 0) {
        invitationsPageSize.value = resp.data.page_size
      }
    } else {
      invitationsError.value = resp.message || t('tenantInvitation.errors.generic')
    }
  } catch (err: any) {
    if (!matchesRequest()) return
    responseAccepted = true
    invitationsError.value = err?.message || t('tenantInvitation.errors.generic')
  } finally {
    // 已接收的响应可以校正分页；旧请求或回退前的父请求不能结束新请求的 loading。
    if (ownsRequest() && (responseAccepted || matchesRequest())) {
      invitationsLoading.value = false
    }
  }
}

function onInvitationsPageChange() {
  void loadInvitations()
}

// doRevokeInvitation is wired to the t-popconfirm @confirm event in
// the table template. The popconfirm itself owns the yes/no surface,
// so this function is the post-confirmation action only — no nested
// modal. Errors surface as toasts and the row stays in place for retry.
async function doRevokeInvitation(row: TenantInvitation) {
  try {
    const resp = await revokeInvitation(activeTenantId.value, row.id)
    if (resp.success) {
      await loadInvitations()
      MessagePlugin.success(t('tenantInvitation.revoke.success'))
    } else {
      MessagePlugin.error(resp.message || t('tenantInvitation.errors.generic'))
    }
  } catch (err: any) {
    const status = err?.status
    if (status === 404) {
      MessagePlugin.error(t('tenantInvitation.errors.notFound'))
    } else if (status === 409) {
      MessagePlugin.error(err?.message || t('tenantInvitation.errors.notPending'))
    } else {
      MessagePlugin.error(err?.message || t('tenantInvitation.errors.generic'))
    }
  }
}

// ---- Audit-log helpers --------------------------------------------------

// Stacked "date / time" cell — mirrors SystemSettings audit table. When
// 50 events fall in the same minute, ellipsing a flat string makes them
// indistinguishable; splitting on two lines keeps the seconds visible
// without eating horizontal budget the diff column needs.

const auditColumns = computed(() => [
  { colKey: 'created_at', title: t('tenantMember.audit.columns.time'), width: 120 },
  { colKey: 'actor', title: t('tenantMember.audit.columns.actor'), width: 180 },
  { colKey: 'action', title: t('tenantMember.audit.columns.action'), width: 130 },
  {
    colKey: 'target',
    title: t('tenantMember.audit.columns.target'),
    // No fixed width / no ellipsis: this is where the role-diff and
    // denied-action context live. Wrap rather than clip — losing the
    // "Owner → Admin" half of a role change defeats the point.
    minWidth: 200,
  },
  {
    colKey: 'request_path',
    title: t('tenantMember.audit.columns.path'),
    minWidth: 160,
  },
  { colKey: 'outcome', title: t('tenantMember.audit.columns.outcome'), width: 80, align: 'center' as const },
])

function formatAuditDatePart(s: string | undefined): string {
  if (!s) return '-'
  try {
    return new Intl.DateTimeFormat(locale.value || 'zh-CN', {
      year: 'numeric',
      month: '2-digit',
      day: '2-digit',
    }).format(new Date(s))
  } catch {
    return s
  }
}

function formatAuditTimePart(s: string | undefined): string {
  if (!s) return ''
  try {
    return new Intl.DateTimeFormat(locale.value || 'zh-CN', {
      hour: '2-digit',
      minute: '2-digit',
      second: '2-digit',
      hour12: false,
    }).format(new Date(s))
  } catch {
    return ''
  }
}

// Action chip colour: rejection events are loud (danger) so an
// operator can scan a chronological feed and immediately spot abuse;
// member adds are reassuring green; removals/role changes warning
// orange because they're worth a second look but aren't intrinsically
// suspicious.
function auditActionTheme(
  action: AuditAction,
): 'success' | 'warning' | 'danger' | 'primary' | 'default' {
  switch (action) {
    case 'rbac.access_denied':
      return 'danger'
    case 'rbac.member_added':
      return 'success'
    case 'rbac.member_removed':
    case 'rbac.member_left':
    case 'rbac.member_role_changed':
      return 'warning'
    default:
      return 'default'
  }
}

function auditOutcomeTheme(o: AuditOutcome): 'success' | 'danger' | 'default' {
  if (o === 'denied') return 'danger'
  if (o === 'success') return 'success'
  return 'default'
}

// i18n 键名含点号（rbac.member_added）。用 t(path) 会按路径拆开解析，
// 无法命中 tenantMember.audit.action['rbac.*'] — 必须用 tm + 字面量键。
function formatAuditAction(action: AuditAction): string {
  return auditActionLabel({ tm }, AUDIT_ACTION_I18N_ROOTS.tenantMember, action)
}

// Resolve a user id to a display label: prefer current页的 members，
// 再退到历次分页积累的 memberDisplayByUserId，最后是原始 id。
function actorDisplayName(userId: string): string {
  const cur = members.value.find((x) => x.user_id === userId)
  if (cur?.username?.trim()) return cur.username.trim()
  if (cur?.email?.trim()) return cur.email.trim()
  const memo = memberDisplayByUserId[userId]
  if (memo?.username?.trim()) return memo.username!.trim()
  if (memo?.email?.trim()) return memo.email!.trim()
  return userId
}

// Split target rendering into a "subject" (who was acted on) and a
// "diff" (what changed). The cell template stacks them with the
// subject on the first line, diff on the second. Returns '' when a
// piece is unavailable so the v-if branches drop the wrapper cleanly.

function auditDetailsObject(row: AuditLog): Record<string, unknown> | null {
  if (row.details && typeof row.details === 'object') {
    return row.details as Record<string, unknown>
  }
  return null
}

function auditTargetSubject(row: AuditLog): string {
  if (row.target_user_id) return actorDisplayName(row.target_user_id)
  if (row.target_id) {
    return row.target_type ? `${row.target_type}:${row.target_id}` : row.target_id
  }
  return ''
}

function auditTargetDiff(row: AuditLog): string {
  const d = auditDetailsObject(row)
  if (!d) return ''
  if (row.action === 'rbac.member_role_changed') {
    if (d.old_role && d.new_role) return `${d.old_role} → ${d.new_role}`
  }
  if (row.action === 'rbac.access_denied') {
    if (typeof d.required_role === 'string') {
      return t('tenantMember.audit.requiredRole', { role: d.required_role })
    }
  }
  if (row.action === 'rbac.invitation_sent' || row.action === 'rbac.invitation_revoked') {
    if (typeof d.role === 'string') return String(d.role)
  }
  return ''
}

// Expanded row state — local set of ids the user has opened. We keep
// it ephemeral (not persisted) so reopening the drawer always starts
// in the collapsed view.
const auditExpandedRowKeys = ref<number[]>([])

function onAuditExpandChange(value: (string | number)[]) {
  auditExpandedRowKeys.value = value
    .map((v) => (typeof v === 'number' ? v : Number(v)))
    .filter((v) => Number.isFinite(v))
}

function auditDetailsJSON(row: AuditLog): string {
  if (row.details === null || row.details === undefined) return '{}'
  if (typeof row.details === 'string') return row.details
  try {
    return JSON.stringify(row.details, null, 2)
  } catch {
    return String(row.details)
  }
}

/** 废弃在途审计请求并清空审计状态；切空间、降权和卸载时都必须经过这里。 */
function invalidateAuditRequest(options: { closeDrawer?: boolean } = {}) {
  auditRequestSeq += 1
  detachAuditInfiniteScroll()
  auditEntries.value = []
  auditCursor.value = 0
  auditHasMore.value = true
  auditError.value = ''
  auditLoading.value = false
  auditRefreshing.value = false
  auditLoadedOnce.value = false
  auditExpandedRowKeys.value = []
  if (options.closeDrawer) auditDrawerVisible.value = false
}

/** 只有当前空间、当前权限且仍是最新序号的响应可以更新审计抽屉。 */
async function loadAuditLog(reset: boolean) {
  const tenantId = activeTenantId.value
  if (membersDisposed || !tenantId || !canViewAudit.value) return
  // 重置必须覆盖在途分页；只有分页请求才因 loading 或无更多数据而跳过。
  if (!reset && (auditLoading.value || !auditHasMore.value)) return

  const requestSeq = ++auditRequestSeq
  const isCurrent = () => !membersDisposed
    && requestSeq === auditRequestSeq
    && tenantId === activeTenantId.value
    && canViewAudit.value

  auditLoading.value = true
  auditRefreshing.value = reset
  auditError.value = ''
  try {
    const resp = await listAuditLog(tenantId, {
      after_id: reset ? undefined : auditCursor.value || undefined,
      limit: AUDIT_PAGE_SIZE,
    })
    if (!isCurrent()) return
    if (resp.success) {
      const rows = resp.data || []
      if (reset) {
        auditEntries.value = rows
        auditExpandedRowKeys.value = []
      } else {
        auditEntries.value = [...auditEntries.value, ...rows]
      }
      auditCursor.value = resp.next_cursor || 0
      // The server returns next_cursor=0 when the page is empty OR
      // when the last row is the smallest possible id. Both mean
      // "stop paginating".
      auditHasMore.value = !!resp.next_cursor && rows.length > 0
      auditLoadedOnce.value = true
    } else {
      auditError.value = resp.message || t('tenantMember.errors.generic')
    }
  } catch (err: any) {
    if (!isCurrent()) return
    const status = err?.status
    if (status === 403) {
      auditError.value = t('tenantMember.audit.forbidden')
    } else {
      auditError.value = err?.message || t('tenantMember.errors.generic')
    }
  } finally {
    if (isCurrent()) {
      auditLoading.value = false
      auditRefreshing.value = false
    }
  }
}

function detachAuditInfiniteScroll() {
  auditScrollObserver?.disconnect()
  auditScrollObserver = null
}

/** 抽屉打开、有权限、无错误且未卸载时才能挂载触底观察器。 */
function canAttachAuditInfiniteScroll() {
  return !membersDisposed
    && auditDrawerVisible.value
    && canViewAudit.value
    && !auditError.value
}

function attachAuditInfiniteScroll() {
  detachAuditInfiniteScroll()
  if (!canAttachAuditInfiniteScroll()) return
  const root = auditScrollRoot.value
  const sentinel = auditLoadSentinelEl.value
  if (!root || !sentinel) return

  // disconnect() 不会清掉已排队的回调，因此回调必须确认自己仍是当前观察器。
  const observer: IntersectionObserver = new IntersectionObserver(
    (entries) => {
      if (observer !== auditScrollObserver || !canAttachAuditInfiniteScroll()) return
      const hitBottom = entries.some((e) => e.isIntersecting)
      if (!hitBottom || !auditHasMore.value || auditLoading.value) return
      void loadAuditLog(false)
    },
    { root, rootMargin: '100px 0px', threshold: 0 },
  )
  auditScrollObserver = observer
  observer.observe(sentinel)
}

function reloadAuditLog() {
  void loadAuditLog(true)
}

// Lazy-load the audit log the first time the drawer is opened. We
// avoid watching `auditDrawerVisible` so closing+reopening the drawer
// doesn't re-fetch behind the user's back — refresh is an explicit
// action via the drawer's "Refresh" button.
function openAuditDrawer() {
  auditDrawerVisible.value = true
  // 首次加载仍在途时复用该请求，避免重开抽屉丢弃它并重复发请求。
  if (!auditLoadedOnce.value && !auditLoading.value) {
    void loadAuditLog(true)
  }
}

watch(
  auditDrawerVisible,
  async (open) => {
    if (!open) {
      detachAuditInfiniteScroll()
      return
    }
    await nextTick()
    // nextTick 期间抽屉可能已关闭、切空间或卸载，挂载前必须重新校验。
    if (canAttachAuditInfiniteScroll()) attachAuditInfiniteScroll()
    else detachAuditInfiniteScroll()
  },
  { flush: 'post' },
)

watch(
  () => auditError.value,
  async () => {
    if (!auditDrawerVisible.value) return
    await nextTick()
    if (canAttachAuditInfiniteScroll()) attachAuditInfiniteScroll()
    else detachAuditInfiniteScroll()
  },
  { flush: 'post' },
)

onUnmounted(() => detachAuditInfiniteScroll())

watch(invitePopupVisible, (open) => {
  if (!open) return
  addForm.email = ''
  addForm.role = 'contributor'
  addDialogStep.value = 'form'
})

// Share-link popup: re-init on every open so the operator never sees
// the previous result on a fresh click.
watch(shareLinkPopupVisible, (open) => {
  if (!open) return
  shareLinkForm.role = 'contributor'
  shareLinkResult.value = null
})

// absoluteInviteURL turns the backend's potentially-host-relative
// invite_url into a copy-friendly absolute URL. The backend returns
// "/register?token=…" when FRONTEND_BASE_URL is unset (the typical
// case); the SPA is best-positioned to know its own origin.
function absoluteInviteURL(raw: string): string {
  if (!raw) return ''
  if (/^https?:\/\//i.test(raw)) return raw
  const origin = (typeof window !== 'undefined' && window.location && window.location.origin) || ''
  return raw.startsWith('/') ? origin + raw : origin + '/' + raw
}

async function copyText(text: string) {
  await copyWithToast(text, 'tenantInvitation.copied', 'tenantInvitation.copyFailed')
}

async function submitShareLink() {
  creatingShareLink.value = true
  try {
    const resp = await createInviteLink(activeTenantId.value, { role: shareLinkForm.role })
    if (!resp.success || !resp.data) {
      MessagePlugin.error(resp.message || t('tenantInvitation.errors.generic'))
      return
    }
    shareLinkResult.value = resp.data
    invitationsPage.value = 1
    await loadInvitations()
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('tenantInvitation.errors.generic'))
  } finally {
    creatingShareLink.value = false
  }
}

// Live display strings for the in-place confirm step. Recomputed
// every time the user goes Back, tweaks the form, and re-advances —
// the summary always mirrors the current form state.
const addConfirmEmail = computed(() => addForm.email.trim())
const addConfirmRoleLabel = computed(() => t('tenantMember.role.' + addForm.role))

// submitAdd is wired to the popup footer primary CTA. On step='form' it
// validates and swaps to summary; on step='confirm' it fires the API.
// With auto-accept the action is a direct add, so we skip the invitation
// confirm step entirely and fire the API right after validation.
async function submitAdd() {
  if (addDialogStep.value === 'form') {
    const valid = await addFormRef.value?.validate?.()
    if (valid !== true) return
    if (authStore.autoAcceptInvitation) {
      await sendInvitation(addForm.email.trim(), addForm.role)
      return
    }
    addDialogStep.value = 'confirm'
    return
  }
  await sendInvitation(addForm.email.trim(), addForm.role)
}

// goBackToForm un-advances from confirm to form inside the popup.
function goBackToForm() {
  addDialogStep.value = 'form'
}

// dialogConfirmLabel: "Send" on the confirm step, or when auto-accept makes
// the form step a direct add; otherwise "Send invitation".
const dialogConfirmLabel = computed(() =>
  addDialogStep.value === 'confirm' || authStore.autoAcceptInvitation
    ? t('tenantInvitation.confirmSend')
    : t('tenantInvitation.inviteSubmit'),
)

// sendInvitation actually fires the create-invitation API call.
async function sendInvitation(email: string, role: TenantRole) {
  adding.value = true
  try {
    const resp = await createInvitation(activeTenantId.value, { email, role })
    if (resp.success) {
      // auto-accept returns a member (user_id) instead of an invitation (id)
      const autoJoined = !!resp.data && 'user_id' in resp.data
      invitePopupVisible.value = false
      if (autoJoined) {
        // The invitee is already a member — refresh the roster so they
        // appear immediately. No toast: the new row is the feedback.
        await loadMembers()
      } else {
        invitationsPage.value = 1
        await loadInvitations()
        MessagePlugin.success(t('tenantInvitation.inviteSuccess'))
      }
    } else {
      MessagePlugin.error(resp.message || t('tenantInvitation.errors.generic'))
    }
  } catch (err: any) {
    const status = err?.status
    if (status === 404) {
      MessagePlugin.error(t('tenantMember.errors.userNotFound'))
    } else if (status === 409) {
      // Server returns the same 409 for both "already a member" and
      // "already a pending invite". The message body discriminates,
      // but for the toast we show both possibilities folded into one
      // helpful line.
      MessagePlugin.error(
        err?.message ||
        `${t('tenantInvitation.errors.alreadyMember')} / ${t(
          'tenantInvitation.errors.pendingExists',
        )}`,
      )
    } else if (status === 400) {
      MessagePlugin.error(err?.message || t('tenantMember.errors.invalidRole'))
    } else {
      MessagePlugin.error(err?.message || t('tenantInvitation.errors.generic'))
    }
  } finally {
    adding.value = false
  }
}

async function onRoleChange(row: TenantMember, newRole: string) {
  const prev = row.role
  const next = newRole as TenantRole
  if (prev === next) return
  // 切空间时 activeTenantId 会先于页面刷新变化；请求前后都必须使用同一个空间 ID。
  const tenantId = activeTenantId.value
  if (!tenantId) return
  const actorUserId = currentUserId.value
  const isActiveTenant = () => !membersDisposed && tenantId === activeTenantId.value

  try {
    const resp = await updateMemberRole(tenantId, row.user_id, next)
    if (resp.success) {
      // Self-demotion / self-promotion must refresh the auth-store
      // memberships snapshot; otherwise canManage / menu gates keep
      // using the pre-change role until the next /auth/me. 切设置栏导致
      // 组件卸载时，只要仍属同一登录会话，仍应按发起空间 ID 同步快照。
      if (
        actorUserId
        && row.user_id === actorUserId
        && currentUserId.value === actorUserId
        && authStore.memberships?.length
      ) {
        authStore.setMemberships(
          authStore.memberships.map((m) =>
            Number(m.tenant_id) === tenantId ? { ...m, role: next } : m,
          ),
        )
      }
      // 已切到其他空间或组件已卸载：不再改写本地成员列表，也不再提示。
      if (!isActiveTenant()) return
      // Mutate the row by replacing it in `members.value` instead of
      // assigning `row.role = next` in place. The `row` argument here
      // is the row object handed in by t-table's slot scope, which in
      // some TDesign versions is a shallow copy that doesn't share
      // reactivity with the `members` array — assigning `row.role`
      // updates the local handle but not the rendered cell, so the
      // select keeps showing the previous value until a refresh.
      // Splicing a fresh object into the source array guarantees the
      // table re-renders.
      const idx = members.value.findIndex((m) => m.user_id === row.user_id)
      if (idx >= 0) {
        const merged = { ...members.value[idx], role: next }
        members.value.splice(idx, 1, merged)
        rememberMembersForAudit([merged])
      } else {
        row.role = next
      }
      MessagePlugin.success(t('tenantMember.roleChange.success'))
      return
    }
    if (!isActiveTenant()) return
    MessagePlugin.error(resp.message || t('tenantMember.errors.generic'))
  } catch (err: any) {
    if (!isActiveTenant()) return
    const status = err?.status
    if (status === 409) {
      MessagePlugin.error(t('tenantMember.errors.lastOwner'))
    } else if (status === 404) {
      MessagePlugin.error(t('tenantMember.errors.notFound'))
    } else {
      MessagePlugin.error(err?.message || t('tenantMember.errors.generic'))
    }
    // The t-select is bound via :model-value (one-way), so its rendered
    // value stays at `prev` automatically — no DOM hack needed.
  }
}

// 原地 popconfirm 替代 DialogPlugin 模态确认：与"共享资源删除"等其它列表内
// 的删除入口风格统一，避免一个简单的二次确认打断成员管理表格的浏览节奏。
// 错误分支保持与旧实现一致（409 last-owner / 404 not-found / 兜底）。
async function removeRow(row: TenantMember) {
  try {
    const resp = await removeMember(activeTenantId.value, row.user_id)
    if (resp.success) {
      await loadMembers()
      MessagePlugin.success(t('tenantMember.remove.success'))
    } else {
      MessagePlugin.error(resp.message || t('tenantMember.errors.generic'))
    }
  } catch (err: any) {
    const status = err?.status
    if (status === 409) {
      MessagePlugin.error(t('tenantMember.errors.lastOwner'))
    } else if (status === 404) {
      MessagePlugin.error(t('tenantMember.errors.notFound'))
    } else {
      MessagePlugin.error(err?.message || t('tenantMember.errors.generic'))
    }
  }
}

// Re-load whenever the active tenant resolves (or changes via the
// tenant switcher). onMounted alone would race with auth-store
// hydration — currentTenantId is often 0 at the moment this component
// mounts on a cold reload.
watch(
  activeTenantId,
  (id) => {
    invalidateMembersRequest()
    invalidateInvitationsRequest()
    invalidateAuditRequest({ closeDrawer: true })
    // 同步 watcher 逐次触发；信号递增可让批处理 watcher 识别同 tick 的 A -> B -> A。
    if (id) {
      invitationsResetPending = true
      invitationReloadSignal.value += 1
    }
    searchQuery.value = ''
    memberSearchQ.value = ''
    // 重置输入也会触发同步 watcher，取消它新建的防抖，交由本次空间加载处理。
    cancelMemberSearchDebounce()
    membersPage.value = 1
    membersPageSize.value = DEFAULT_MEMBERS_PAGE_SIZE
    for (const userId of Object.keys(memberDisplayByUserId)) {
      delete memberDisplayByUserId[userId]
    }
    if (id) void loadMembers()
  },
  { immediate: true, flush: 'sync' },
)

// 邀请列表保留原有调度时序，等待同一拍的空间与角色信息全部更新后再判断权限。
// 空间变化与 canManage 恢复都通过 invitationReloadSignal 触发重新加载。
watch(
  invitationReloadSignal,
  () => {
    if (!activeTenantId.value || !canManage.value) return
    if (invitationsResetPending) {
      invitationsResetPending = false
      invitationsPage.value = 1
      invitationsPageSize.value = 20
      invitationsTotal.value = 0
    }
    void loadInvitations()
  },
  { immediate: true },
)
</script>

<style lang="less" scoped>
@import (reference) '@/components/css/settings-section.less';
@import (reference) '@/components/css/settings-table.less';

.tenant-members {
  .settings-list-page();
  container-type: inline-size;
}

.member-cell {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
  padding: 2px 0;

  .member-name {
    font-weight: 500;
    font-size: var(--app-text-base);
    color: var(--td-text-color-primary);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .member-email {
    font-size: var(--app-text-sm);
    line-height: 1.35;
    color: var(--td-text-color-secondary);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
}

.section-header {
  .settings-section-header();
  flex-shrink: 0;
  margin-bottom: 12px;
  padding-right: 32px;
}

.section-header-row {
  margin-bottom: 8px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
}

.section-header-titlewrap {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  min-width: 0;

  h2 {
    margin: 0;
  }
}

.members-header-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.header-audit-btn.t-button,
.members-list-add-btn.t-button {
  .settings-list-action();
}

.members-tab-layout {
  flex: 1;
  min-height: 0;
  overflow: auto;
  padding: 16px 0 32px;
}

/* 带子分页的卡片：仅在表格主体上横向滚动，页脚不参与滚动，避免分页条被卷入或对齐错位。
   双类选择器用于盖过根上 .data-table-shell 的 overflow-x: auto */
.data-table-shell.data-table-shell--with-footer {
  display: flex;
  flex-direction: column;
  overflow: hidden;

  >.data-table-shell__scroll {
    overflow-x: auto;
    min-width: 0;
  }

  >.data-table-shell__pager {
    flex-shrink: 0;
    display: flex;
    justify-content: flex-end;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px 12px;
    padding: 10px 14px;
    border-top: 1px solid var(--td-component-stroke);
    background-color: var(--td-bg-color-container);

    :deep(.t-pagination) {
      flex-wrap: wrap;
      justify-content: flex-end;
      row-gap: 8px;
    }
  }
}

/* 待接受区块整体为浅底色，分页条与表格区同色阶、仅靠顶部分割线与表格区分 */
.pending-invitations-table.data-table-shell.data-table-shell--with-footer>.data-table-shell__pager {
  background-color: transparent;
}

.permissions-trigger-btn { .settings-title-help(); }

.members-list-wrap {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.members-tabbar {
  display: flex;
  align-items: center;
  gap: 16px;
  flex-shrink: 0;
  border-bottom: 1px solid var(--td-component-stroke);
}

.members-tabs {
  flex: 1;
  min-width: 0;
  background: transparent;

  :deep(.t-tabs__nav-item) { height: 44px; margin-right: 24px; font-size: var(--app-text-base); }
  :deep(.t-tabs__nav-item-wrapper) { margin: 0; padding: 0 2px; }
  :deep(.t-tabs__nav-item:not(.t-is-disabled):hover .t-tabs__nav-item-wrapper) { background: transparent; }
  :deep(.t-tabs__nav-container.t-is-top::after),
  :deep(.t-tabs__bar), :deep(.t-tabs__content), :deep(.t-tabs__operations) { display: none; }
  :deep(.t-tabs__nav-scroll) { overflow-x: auto; scrollbar-width: none; }
  :deep(.t-tabs__nav-item.t-is-active) {
    color: var(--td-text-color-primary);
    text-shadow: none;
    .t-icon { color: var(--td-brand-color); }
    .members-list-count-badge { color: var(--td-brand-color); background: var(--td-brand-color-light); }
    &::after {
      content: '';
      position: absolute;
      bottom: 0;
      left: 0;
      right: 0;
      height: 2px;
      background: var(--td-brand-color);
      border-radius: var(--app-radius-pill);
    }
  }
}

.members-tab-label { display: inline-flex; align-items: center; gap: 6px; }

.members-list-count-badge {
  min-width: 20px;
  height: 20px;
  padding: 0 6px;
  box-sizing: border-box;
  border-radius: var(--app-radius-pill);
  background: var(--td-bg-color-secondarycontainer);
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-xs);
  line-height: 20px;
  text-align: center;
  font-variant-numeric: tabular-nums;
}

.members-list-search {
  flex: 0 0 240px;
  width: 240px;
  :deep(.t-input) { border-radius: var(--app-radius-sm); }
}

@container (max-width: 700px) {
  .members-tabbar { flex-wrap: wrap; gap: 0; }
  .members-tabs { flex-basis: 100%; }
  .members-list-search { flex: 1 1 100%; width: 100%; margin: 8px 0; }
}

.member-role-label {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  box-sizing: border-box;
  width: 128px;
  height: 28px;
  padding: 0 8px;
  border: 1px solid transparent;
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-secondarycontainer);
  color: var(--td-text-color-primary);
  font-size: var(--app-text-md);
  line-height: 26px;

  .t-icon { flex-shrink: 0; color: var(--td-text-color-secondary); }
}

.member-role-select {
  width: 128px;
  flex: 0 0 128px;

  :deep(.t-input) {
    height: 28px;
    min-height: 28px;
    padding: 0 8px;
    border: 1px solid transparent;
    border-radius: var(--app-radius-sm);
    background: var(--td-bg-color-secondarycontainer);
    font-size: var(--app-text-md);

    &:hover { border-color: var(--td-component-stroke); }
    &.t-is-focused { border-color: var(--td-brand-color); }
  }
  :deep(.t-input__prefix) { margin-right: 6px; color: var(--td-text-color-secondary); }
}

.data-table-shell {
  .settings-data-table();

  :deep(thead th) {
    background: var(--td-bg-color-secondarycontainer);
    color: var(--td-text-color-secondary);
    font-weight: 500;
  }
  :deep(.t-table tbody tr:last-child td) { border-bottom: 0; }
  :deep(.t-table__content > table) { min-width: 640px; }

  // 角色标签与下拉控件保持同宽，文字与图标沿同一列对齐。
  &:deep(.role-cell) {
    display: flex;
    align-items: center;
    min-width: 0;
    box-sizing: border-box;
  }

}

/* Audit drawer's data-table-shell variant: only used inside the audit
   drawer, so members-list specific tweaks (role-cell, role-select)
   from the base block don't kick in. The selector is more specific
   than `.data-table-shell` alone so the per-cell overrides win. */
.audit-table-shell {
  &:deep(.t-table td),
  &:deep(.t-table th) {
    /* See SystemSettings audit table: middle keeps the row weight
       unified across single-line tag cells and multi-line diff cells. */
    vertical-align: middle;
    padding-top: 14px;
    padding-bottom: 14px;
  }

  /* Sticky thead so the column labels survive long scrolls. The drawer's
     `.audit-scroll-area` is the scroll container; top:0 pins the
     headers there. z-index sits above hover/expand backgrounds, and
     the inset shadow replaces the row separator that would otherwise
     scroll out of frame. */
  &:deep(thead th) {
    position: sticky;
    top: 0;
    z-index: 2;
    background-color: var(--td-bg-color-secondarycontainer) !important;
    box-shadow: inset 0 -1px 0 var(--td-component-stroke);
  }

  &:deep(.t-table tbody tr:hover > td) {
    background-color: var(--td-bg-color-container-hover);
  }

  &:deep(.t-table tbody tr.t-table__expanded-row > td) {
    padding: 0 !important;
    background-color: transparent;
  }

  &:deep(.t-table__expandable-icon-cell) {
    width: 36px;
  }
}

.permissions-compact {
  padding: 8px;

  .permissions-compact-header {
    display: flex;
    flex-direction: column;
    gap: 4px;
    margin-bottom: 16px;

    .permissions-compact-title {
      font-size: var(--app-text-base);
      font-weight: 600;
      color: var(--td-text-color-primary);
    }

    .permissions-compact-desc {
      font-size: var(--app-text-md);
      color: var(--td-text-color-secondary);
    }
  }

  .permissions-compact-grid {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(240px, 1fr));
    gap: 12px;
  }

  .perm-role-block {
    border: 1px solid var(--td-component-stroke);
    border-radius: var(--app-radius-md);
    padding: 14px 16px;
    background: var(--td-bg-color-container);
    transition: all var(--app-motion-base) ease;

    &.is-me {
      border-color: var(--td-brand-color);
      background: var(--td-brand-color-light);
    }

    .perm-role-tag {
      display: flex;
      align-items: center;
      gap: 6px;
      font-size: var(--app-text-base);
      font-weight: 600;
      color: var(--td-text-color-primary);
      margin-bottom: 12px;

      .me-badge {
        margin-left: auto;
        font-size: var(--app-text-sm);
        font-weight: 500;
        color: var(--td-brand-color);
        padding: 2px 8px;
        background: var(--td-brand-color-light);
        border-radius: var(--app-radius-xs);
      }
    }

    .perm-items {
      display: flex;
      flex-direction: column;
      gap: 6px;

      .perm-item {
        display: flex;
        align-items: flex-start;
        gap: 6px;
        font-size: var(--app-text-md);
        line-height: 1.5;

        .t-icon {
          margin-top: 2px;
          flex-shrink: 0;
        }

        &.has {
          color: var(--td-text-color-secondary);

          .t-icon {
            color: var(--td-brand-color);
          }
        }

        &.no {
          color: var(--td-text-color-disabled);

          .t-icon {
            color: var(--td-text-color-disabled);
          }
        }
      }
    }
  }

  /* Hover 弹出层：压扁占位 + 2×2 角色块 + 内部滚动 */
  &.permissions-compact--popover {
    padding: 10px 12px;
    margin: 0;
    max-height: min(392px, calc(65vh - 8px));
    overflow-x: hidden;
    overflow-y: auto;

    .permissions-compact-header {
      gap: 2px;
      margin-bottom: 10px;

      .permissions-compact-title {
        font-size: var(--app-text-md);
      }

      .permissions-compact-desc {
        font-size: var(--app-text-xs);
        line-height: 1.4;
      }
    }

    .permissions-compact-grid {
      grid-template-columns: repeat(2, minmax(0, 1fr));
      gap: 8px;
    }

    .perm-role-block {
      padding: 8px 10px;
      border-radius: var(--app-radius-sm);

      .perm-role-tag {
        font-size: var(--app-text-sm);
        margin-bottom: 6px;
        gap: 4px;

        .me-badge {
          font-size: var(--app-text-2xs);
          padding: 1px 5px;
        }
      }

      .perm-items {
        gap: 3px;

        .perm-item {
          font-size: var(--app-text-xs);
          line-height: 1.35;
          gap: 4px;

          .t-icon {
            margin-top: 1px;
            flex-shrink: 0;
          }
        }
      }
    }
  }

  @media (max-width: 480px) {
    &.permissions-compact--popover .permissions-compact-grid {
      grid-template-columns: 1fr;
    }
  }
}

.loading-inline,
.error-inline {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 20px 0 8px;
}

/* Invite popup: confirm copy + footer actions (anchored beside +). */
.member-invite-popup-inner {
  max-width: 100%;
}

.member-invite-popup-title {
  font-size: var(--app-text-lg);
  font-weight: 600;
  color: var(--td-text-color-primary);
  margin: 0 0 12px;
  line-height: 1.35;
}

.member-invite-form {
  &:deep(.t-form__item) {
    margin-bottom: 14px;

    &:last-child {
      margin-bottom: 4px;
    }
  }
}

.invite-confirm-body {
  padding: 4px 0 8px;
  color: var(--td-text-color-primary);
  font-size: var(--app-text-base);
  line-height: 1.6;
}

.invite-popup-footer {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
  margin-top: 16px;
}

/* Share-link result panel — single-row layout: input field stretches,
 * copy button stays fixed-width. Mirrors the rounded card style of
 * the surrounding popup. */
.share-link-result {
  padding: 4px 0 0;
}

.share-link-row {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-top: 8px;
}

.share-link-row__input {
  flex: 1 1 auto;
  min-width: 0;
  padding: 7px 10px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-page);
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-primary);
  outline: none;
}

.share-link-row__input:focus {
  border-color: var(--td-brand-color);
}

/* Inline tag for share-link rows in the pending invitations list,
 * so they read as "this row is a share link" instead of looking like
 * a malformed per-user invitation with a missing email. */
.share-link-title {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  color: var(--td-brand-color);
  font-weight: 500;
}

.pending-invitations-section {
  display: flex;
  flex-direction: column;
  gap: 12px;

  .pending-invitations-desc {
    font-size: var(--app-text-sm);
    color: var(--td-text-color-secondary);
  }

  .pending-invitations-empty {
    padding: 40px 16px;
    border: 1px solid var(--td-component-stroke);
    border-radius: var(--app-radius-lg);
    text-align: center;
    color: var(--td-text-color-placeholder);
    font-size: var(--app-text-md);
  }
}

.empty-state {
  padding: 40px 0 16px;
  display: flex;
  justify-content: center;
}

.audit-panel {
  display: flex;
  flex-direction: column;
  gap: 14px;
  padding-top: 8px;
}

/* Inside the drawer the t-drawer body already gives us padding, so
   drop the top offset; otherwise the audit-header floats away from
   the drawer title with no visual anchor. */
.audit-panel--drawer {
  padding-top: 0;
}

.audit-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  background: var(--td-bg-color-secondarycontainer);
  padding: 12px 16px;
  border-radius: var(--app-radius-md);
  gap: 12px;

  .audit-desc {
    flex: 1;
    min-width: 0;
    font-size: var(--app-text-md);
    color: var(--td-text-color-secondary);
  }

  .audit-refresh-btn {
    flex-shrink: 0;
  }
}

.audit-drawer-inner {
  display: flex;
  flex-direction: column;
  flex: 1 1 auto;
  gap: 14px;
  min-height: 0;
  width: 100%;
  box-sizing: border-box;
}

.audit-drawer-fill {
  flex: 1 1 auto;
  min-height: 0;
  display: flex;
  flex-direction: column;
}

.audit-drawer-branch {
  flex: 1 1 auto;
  min-height: 0;
  display: flex;
  flex-direction: column;
}

.audit-drawer-branch--error {
  justify-content: center;

  .error-inline {
    width: 100%;
  }
}

.audit-drawer-branch--empty.empty-state--audit {
  flex: 1 1 auto;
  justify-content: center;
  align-items: center;
  padding: 24px 12px;
  min-height: 0;
}

.audit-scroll-area {
  flex: 1 1 auto;
  min-height: 0;
  overflow-x: hidden;
  overflow-y: auto;
}

.audit-load-sentinel {
  height: 1px;
  width: 100%;
  pointer-events: none;
}

.audit-loading-more {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 10px;
  padding: 12px;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
}

.audit-end-hint {
  text-align: center;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-disabled);
  padding: 8px 0 14px;
  margin: 0;
}

.audit-time {
  display: flex;
  flex-direction: column;
  gap: 2px;
  line-height: 1.3;

  .audit-time-date {
    font-size: var(--app-text-sm);
    color: var(--td-text-color-secondary);
  }

  .audit-time-clock {
    font-size: var(--app-text-md);
    font-weight: 500;
    color: var(--td-text-color-primary);
    font-variant-numeric: tabular-nums;
  }
}

.audit-actor {
  display: flex;
  flex-direction: column;
  gap: 2px;
  line-height: 1.3;
  min-width: 0;

  .audit-actor-name {
    font-size: var(--app-text-md);
    font-weight: 500;
    color: var(--td-text-color-primary);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .audit-actor-role {
    font-size: var(--app-text-sm);
    color: var(--td-text-color-secondary);
  }
}

.audit-target {
  display: flex;
  flex-direction: column;
  gap: 4px;
  line-height: 1.35;
  min-width: 0;
  padding: 2px 0;

  .audit-target-key {
    font-size: var(--app-text-md);
    color: var(--td-text-color-primary);
    word-break: break-all;
  }

  .audit-target-diff {
    font-size: var(--app-text-sm);
    color: var(--td-text-color-secondary);
    font-family: var(--td-font-family-mono);
    word-break: break-all;
    line-height: 1.4;
  }

  .audit-target-empty {
    color: var(--td-text-color-placeholder);
  }
}

.audit-path {
  font-family: var(--td-font-family-mono);
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
  word-break: break-all;

  .audit-method {
    display: inline-block;
    font-weight: 600;
    color: var(--td-text-color-primary);
    margin-right: 4px;
  }
}

/* Expandable row body. Background steps off-card so the nested
   context is clearly distinct from the row strip above it. Mirrors
   the platform audit drawer in SystemSettings.vue. */
.audit-expanded {
  display: flex;
  flex-direction: column;
  gap: 12px;
  padding: 12px 16px;
  background: var(--td-bg-color-container-hover);
}

.audit-expanded-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(220px, 1fr));
  gap: 10px 18px;
}

.audit-expanded-cell {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.audit-expanded-label {
  font-size: var(--app-text-xs);
  font-weight: 600;
  color: var(--td-text-color-secondary);
  text-transform: uppercase;
  letter-spacing: 0.04em;
}

.audit-expanded-value {
  font-size: var(--app-text-sm);
  color: var(--td-text-color-primary);
  word-break: break-all;
}

.audit-expanded-details {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.audit-expanded-json {
  margin: 0;
  padding: 10px 12px;
  font-size: var(--app-text-sm);
  line-height: 1.55;
  color: var(--td-text-color-primary);
  background: var(--td-bg-color-container);
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-sm);
  white-space: pre-wrap;
  word-break: break-all;
  max-height: 280px;
  overflow: auto;
}

.mono {
  font-family: var(--td-font-family-mono);
}
</style>

<style lang="less">
/* 权限说明弹出层（t-popup 挂到 body，须全局样式） */
.permissions-popup-overlay {
  z-index: 3050 !important;

  .permissions-compact.permissions-compact--popover {
    padding: 12px 14px;
    margin: 0;
    max-height: min(392px, calc(65vh - 8px));
    overflow-x: hidden;
    overflow-y: auto;

    .permissions-compact-header {
      display: flex;
      flex-direction: column;
      gap: 2px;
      margin-bottom: 10px;

      .permissions-compact-title {
        font-size: var(--app-text-md);
        font-weight: 600;
        color: var(--td-text-color-primary);
      }

      .permissions-compact-desc {
        font-size: var(--app-text-sm);
        line-height: 1.45;
        color: var(--td-text-color-secondary);
      }
    }

    .permissions-compact-grid {
      display: grid;
      grid-template-columns: repeat(2, minmax(0, 1fr));
      gap: 8px;
    }

    .perm-role-block {
      border: 1px solid var(--td-component-stroke);
      border-radius: var(--app-radius-sm);
      padding: 8px 10px;
      background: var(--td-bg-color-container);

      &.is-me {
        border-color: var(--td-brand-color);
        background: var(--td-brand-color-light);
      }

      .perm-role-tag {
        display: flex;
        align-items: center;
        gap: 4px;
        font-size: var(--app-text-sm);
        font-weight: 600;
        color: var(--td-text-color-primary);
        margin-bottom: 6px;

        .me-badge {
          margin-left: auto;
          font-size: var(--app-text-2xs);
          font-weight: 500;
          color: var(--td-brand-color);
          padding: 1px 5px;
          background: var(--td-brand-color-light);
          border-radius: var(--app-radius-xs);
        }
      }

      .perm-items {
        display: flex;
        flex-direction: column;
        gap: 3px;

        .perm-item {
          display: flex;
          align-items: flex-start;
          gap: 4px;
          font-size: var(--app-text-xs);
          line-height: 1.35;
          color: var(--td-text-color-secondary);

          .t-icon {
            margin-top: 1px;
            flex-shrink: 0;
          }

          &.has .t-icon {
            color: var(--td-brand-color);
          }

          &.no {
            color: var(--td-text-color-disabled);

            .t-icon {
              color: var(--td-text-color-disabled);
            }
          }
        }
      }
    }
  }
}

:root[theme-mode='dark'] .permissions-popup-overlay .t-popup__content {
  background: rgba(36, 36, 36, 0.92) !important;
  border-color: rgba(255, 255, 255, 0.08) !important;
  box-shadow:
    0 0 0 0.5px rgba(255, 255, 255, 0.05),
    0 2px 4px rgba(0, 0, 0, 0.12),
    0 8px 32px rgba(0, 0, 0, 0.28) !important;
}

@media (max-width: 480px) {
  .permissions-popup-overlay .permissions-compact.permissions-compact--popover .permissions-compact-grid {
    grid-template-columns: 1fr;
  }
}

/* t-popup 挂到 body，需全局样式；z-index 需高于设置全屏遮罩（2000）。 */
.member-invite-popup-overlay {
  z-index: 3050 !important;

}

:root[theme-mode='dark'] .member-invite-popup-overlay .t-popup__content {
  background: rgba(36, 36, 36, 0.92) !important;
  border-color: rgba(255, 255, 255, 0.08) !important;
  box-shadow:
    0 0 0 0.5px rgba(255, 255, 255, 0.05),
    0 2px 4px rgba(0, 0, 0, 0.12),
    0 8px 32px rgba(0, 0, 0, 0.28) !important;
}

/* 角色下拉挂到 body 时可能被邀请 Popup / 设置遮罩盖住，类名挂在 t-popup 根节点 */
.tenant-members-role-select-popup {
  z-index: 6200 !important;

  .role-option {
    display: inline-flex;
    align-items: center;
    gap: 8px;
  }
  .role-option-icon {
    font-size: var(--app-text-base);
    color: var(--td-text-color-secondary);
  }
}

/* 成员页审计抽屉 teleport 到 body，须全局样式才能把 body 高度链拉满以便内层滚动 */
.t-drawer.tenant-members-audit-drawer.t-drawer--right .t-drawer__content-wrapper--right {
  box-sizing: border-box;
  display: flex;
  flex-direction: column;
  max-width: 100vw;
  max-height: 100vh;
  height: 100%;
}

.t-drawer.tenant-members-audit-drawer .t-drawer__body {
  flex: 1 1 auto;
  min-height: 0;
  display: flex;
  flex-direction: column;
  box-sizing: border-box;
  overflow: hidden !important;
}

.t-drawer.tenant-members-audit-drawer .setting-drawer__body {
  flex: 1 1 auto;
  min-height: 0;
}
</style>
