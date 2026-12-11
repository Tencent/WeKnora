<template>
  <SettingsModalShell :visible="visible"
    :title="editorMode === 'create' ? $t('knowledgeEditor.titleCreate') : $t('knowledgeEditor.titleEdit')"
    v-model="currentSection" :nav-groups="navGroups" :loading="loading" :z-index="1000"
    nav-guide="kb-editor-sidebar" nav-item-guide-prefix="kb-editor-nav" @close="modalShell.requestClose">
    <div class="content-wrapper">
      <!-- 基本信息 -->
      <div v-show="currentSection === 'basic'" class="section">
        <div v-if="formData" class="section-content">
          <div class="section-header">
            <h3 class="section-title">{{ $t('knowledgeEditor.basic.title') }}</h3>
            <p class="section-desc">{{ $t('knowledgeEditor.basic.description') }}</p>
          </div>
          <div class="section-body">
            <div v-if="editorMode === 'edit' && activeKbId" class="form-item">
              <label class="form-label">{{ $t('knowledgeEditor.basic.kbId') }}</label>
              <p class="form-tip">{{ isPostCreateSession ? $t('knowledgeEditor.postCreateHint.followUpDesc') : $t('knowledgeEditor.basic.kbIdDesc') }}</p>
              <div class="kb-id-field">
                <code class="kb-id-value" :title="activeKbId">{{ activeKbId }}</code>
                <t-tooltip :content="$t('common.copy')" placement="top">
                  <t-button theme="default" size="small" variant="text" class="kb-id-copy"
                    @click="copyKbId">
                    <t-icon name="file-copy" />
                  </t-button>
                </t-tooltip>
              </div>
            </div>

            <div class="form-item">
              <label class="form-label required">{{ $t('knowledgeEditor.basic.typeLabel') }}</label>
              <t-radio-group
                v-model="formData.type"
                :disabled="editorMode === 'edit'"
                data-guide="kb-create-type"
              >
                <t-radio-button value="document">{{ $t('knowledgeEditor.basic.typeDocument') }}</t-radio-button>
                <t-radio-button value="faq">{{ $t('knowledgeEditor.basic.typeFAQ') }}</t-radio-button>
              </t-radio-group>
              <p class="form-tip">{{ $t('knowledgeEditor.basic.typeDescription') }}</p>
            </div>

            <!-- 索引策略 (紧跟类型选择) -->
            <div v-if="!isFAQ" class="form-item">
              <label class="form-label required">{{ $t('knowledgeEditor.indexing.title') }}</label>
              <p class="form-tip">{{ $t('knowledgeEditor.indexing.description') }}</p>
              <div class="indexing-checks" :class="{ 'is-locked': isIndexingLocked }"
                data-guide="kb-create-indexing">
                <div
                  class="indexing-check-item"
                  :class="{ 'is-checked': formData.indexingStrategy.vectorEnabled, 'is-disabled': isIndexingLocked }"
                  @click="toggleVectorIndexing"
                >
                  <t-checkbox
                    :checked="formData.indexingStrategy.vectorEnabled"
                    :disabled="isIndexingLocked"
                    class="indexing-check-box"
                  >{{ $t('knowledgeEditor.indexing.searchTitle') }}</t-checkbox>
                  <p class="indexing-check-desc">{{ $t('knowledgeEditor.indexing.searchDesc') }}</p>
                </div>
                <div
                  class="indexing-check-item"
                  :class="{ 'is-checked': formData.indexingStrategy.wikiEnabled, 'is-disabled': isIndexingLocked }"
                  @click="toggleWikiIndexing"
                >
                  <t-checkbox
                    :checked="formData.indexingStrategy.wikiEnabled"
                    :disabled="isIndexingLocked"
                    class="indexing-check-box"
                  >
                    <span class="indexing-check-title">
                      {{ $t('knowledgeEditor.indexing.wikiTitle') }}
                      <span class="indexing-new-badge">NEW</span>
                    </span>
                  </t-checkbox>
                  <p class="indexing-check-desc">{{ $t('knowledgeEditor.indexing.wikiDesc') }}</p>
                </div>
              </div>
              <p v-if="isIndexingLocked" class="locked-tip">
                <t-icon name="lock-on" class="locked-tip-icon" />
                <span>{{ $t('knowledgeEditor.indexing.lockedTip') }}</span>
              </p>
            </div>

            <div v-if="!isFAQ && formData.indexingStrategy.wikiEnabled" class="form-item">
              <label class="form-label" for="wiki-auto-generate">{{ $t('knowledgeEditor.wiki.autoGenerateLabel') }}</label>
              <p class="form-tip">{{ $t('knowledgeEditor.wiki.autoGenerateTip') }}</p>
              <t-switch id="wiki-auto-generate" v-model="formData.wikiConfig.autoGenerate" />
            </div>

            <!-- Wiki 提取粒度 (仅当 Wiki 启用时显示) -->
            <div v-if="!isFAQ && formData.indexingStrategy.wikiEnabled" class="form-item">
              <label class="form-label">{{ $t('knowledgeEditor.wiki.extractionGranularityLabel') }}</label>
              <p class="form-tip">{{ $t('knowledgeEditor.wiki.extractionGranularityTip') }}</p>
              <t-radio-group
                :value="resolvedGranularity"
                class="granularity-radio-group"
                @change="handleGranularityChange"
              >
                <t-radio-button value="focused">
                  {{ $t('knowledgeEditor.wiki.granularityFocused') }}
                </t-radio-button>
                <t-radio-button value="standard">
                  {{ $t('knowledgeEditor.wiki.granularityStandard') }}
                </t-radio-button>
                <t-radio-button value="exhaustive">
                  {{ $t('knowledgeEditor.wiki.granularityExhaustive') }}
                </t-radio-button>
              </t-radio-group>
              <p class="form-tip granularity-hint">{{ granularityHint }}</p>
            </div>

            <div v-if="!isFAQ && formData.indexingStrategy.wikiEnabled" class="form-item">
              <label class="form-label">{{ $t('knowledgeEditor.wiki.contentInstructionsLabel') }}</label>
              <p class="form-tip">{{ $t('knowledgeEditor.wiki.contentInstructionsTip') }}</p>
              <div class="wiki-instructions-input">
                <t-textarea
                  v-model="formData.wikiConfig.contentInstructions"
                  :placeholder="$t('knowledgeEditor.wiki.contentInstructionsPlaceholder')"
                  :maxlength="4000"
                  :autosize="{ minRows: 3, maxRows: 8 }"
                />
                <div class="wiki-instructions-footer">
                  <AssistantActionButton class="wiki-instructions-action"
                    :label="$t(formData.wikiConfig.contentInstructions.trim() ? 'assistant.actions.refineRules' : 'assistant.actions.writePrompt')"
                    :query="$t(formData.wikiConfig.contentInstructions.trim() ? 'assistant.prompts.refineWikiRules' : 'assistant.prompts.writeWikiRules', { field: $t('knowledgeEditor.wiki.contentInstructionsLabel') })"
                    :selection="{ field: $t('knowledgeEditor.wiki.contentInstructionsLabel'), text: formData.wikiConfig.contentInstructions }"
                    :disabled="saving || loading" />
                  <span class="wiki-instructions-counter">{{ formData.wikiConfig.contentInstructions.length }}/4000</span>
                </div>
              </div>
            </div>

            <div v-if="!isFAQ && formData.indexingStrategy.wikiEnabled" class="form-item">
              <label class="form-label">{{ $t('knowledgeEditor.wiki.extractionInstructionsLabel') }}</label>
              <p class="form-tip">{{ $t('knowledgeEditor.wiki.extractionInstructionsTip') }}</p>
              <div class="wiki-instructions-input">
                <t-textarea
                  v-model="formData.wikiConfig.extractionInstructions"
                  :placeholder="$t('knowledgeEditor.wiki.extractionInstructionsPlaceholder')"
                  :maxlength="4000"
                  :autosize="{ minRows: 3, maxRows: 8 }"
                />
                <div class="wiki-instructions-footer">
                  <AssistantActionButton class="wiki-instructions-action"
                    :label="$t(formData.wikiConfig.extractionInstructions.trim() ? 'assistant.actions.refineRules' : 'assistant.actions.writePrompt')"
                    :query="$t(formData.wikiConfig.extractionInstructions.trim() ? 'assistant.prompts.refineWikiRules' : 'assistant.prompts.writeWikiRules', { field: $t('knowledgeEditor.wiki.extractionInstructionsLabel') })"
                    :selection="{ field: $t('knowledgeEditor.wiki.extractionInstructionsLabel'), text: formData.wikiConfig.extractionInstructions }"
                    :disabled="saving || loading" />
                  <span class="wiki-instructions-counter">{{ formData.wikiConfig.extractionInstructions.length }}/4000</span>
                </div>
              </div>
            </div>

            <div class="form-item" data-guide="kb-create-name">
              <label class="form-label required">{{ $t('knowledgeEditor.basic.nameLabel') }}</label>
              <t-input
                v-model="formData.name"
                :placeholder="$t('knowledgeEditor.basic.namePlaceholder')"
                :maxlength="50"
              />
            </div>
            <div class="form-item">
              <label class="form-label">{{ $t('knowledgeEditor.basic.descriptionLabel') }}</label>
              <t-textarea
                v-model="formData.description"
                :placeholder="$t('knowledgeEditor.basic.descriptionPlaceholder')"
                :maxlength="200"
                :autosize="{ minRows: 3, maxRows: 6 }"
              />
            </div>

            <!-- AI 生成的知识库描述（仅编辑模式、文档型知识库） -->
            <div v-if="editorMode === 'edit' && !isFAQ" class="form-item">
              <label class="form-label">{{ $t('knowledgeEditor.basic.profile.title') }}</label>
              <div class="kb-profile-card" :class="{ 'is-empty': !generatedProfileHasText }">
                <template v-if="generatedProfileHasText">
                  <p v-if="generatedProfile?.gist" class="kb-profile-gist">{{ generatedProfile.gist }}</p>
                  <div v-if="generatedProfile?.topics?.length" class="kb-profile-topics">
                    <t-tag
                      v-for="topic in generatedProfile.topics"
                      :key="topic"
                      size="small"
                      theme="primary"
                      variant="light"
                    >{{ topic }}</t-tag>
                  </div>
                  <div v-if="generatedProfile?.typical_questions?.length" class="kb-profile-questions">
                    <p class="kb-profile-subtitle">{{ $t('knowledgeEditor.basic.profile.questions') }}</p>
                    <ul>
                      <li v-for="q in generatedProfile.typical_questions" :key="q">{{ q }}</li>
                    </ul>
                  </div>
                  <p v-if="generatedProfile?.status === 'failed'" class="kb-profile-error">
                    {{ $t('knowledgeEditor.basic.profile.failed', { error: generatedProfile.error || '' }) }}
                  </p>
                  <div class="kb-profile-footer">
                    <span class="kb-profile-meta">{{ generatedProfileMeta }}</span>
                    <div class="kb-profile-actions">
                      <t-button
                        v-if="generatedProfile?.gist"
                        size="small"
                        variant="text"
                        theme="primary"
                        @click="handleAdoptProfileGist"
                      >
                        <template #icon><t-icon name="enter" /></template>
                        {{ $t('knowledgeEditor.basic.profile.adopt') }}
                      </t-button>
                      <t-button
                        size="small"
                        variant="text"
                        :loading="generatingProfile"
                        @click="handleGenerateProfile"
                      >
                        <template #icon><t-icon name="refresh" /></template>
                        {{ $t('knowledgeEditor.basic.profile.regenerate') }}
                      </t-button>
                    </div>
                  </div>
                </template>
                <template v-else>
                  <div class="kb-profile-empty">
                    <span class="kb-profile-empty-icon"><t-icon name="ai-edit-1" /></span>
                    <div class="kb-profile-empty-text">
                      <p>
                        {{ generatedProfile?.status === 'empty'
                          ? $t('knowledgeEditor.basic.profile.noDocuments')
                          : $t('knowledgeEditor.basic.profile.empty') }}
                      </p>
                      <p v-if="generatedProfile?.status === 'failed'" class="kb-profile-error">
                        {{ $t('knowledgeEditor.basic.profile.failed', { error: generatedProfile.error || '' }) }}
                      </p>
                    </div>
                    <t-button
                      size="small"
                      theme="primary"
                      variant="outline"
                      :loading="generatingProfile"
                      @click="handleGenerateProfile"
                    >
                      <template #icon><t-icon name="ai-edit-1" /></template>
                      {{ $t('knowledgeEditor.basic.profile.generate') }}
                    </t-button>
                  </div>
                </template>
              </div>
              <p class="form-tip">{{ $t('knowledgeEditor.basic.profile.hint') }}</p>
            </div>

            <!-- Wiki 合成模型移至模型配置页 -->
          </div>
        </div>
      </div>

      <!-- 模型配置 -->
      <div v-show="currentSection === 'models'" class="section">
        <KBModelConfig
          ref="modelConfigRef"
          v-if="formData"
          :config="formData.modelConfig"
          :has-files="hasFiles"
          :wiki-enabled="formData.indexingStrategy?.wikiEnabled"
          :rag-enabled="formData.indexingStrategy?.vectorEnabled || formData.indexingStrategy?.keywordEnabled"
          :all-models="allModels"
          @update:config="handleModelConfigUpdate"
        />
      </div>

      <!-- VectorStore 绑定 -->
      <div v-show="currentSection === 'vectorStore'" class="section">
        <KBVectorStoreSettings
          v-if="formData"
          :mode="editorMode"
          :vector-store-id="formData.vectorStoreId"
          :bound-source="formData.vectorStoreInfo?.source"
          :bound-name="formData.vectorStoreInfo?.name"
          :bound-engine-type="formData.vectorStoreInfo?.engineType"
          :bound-status="formData.vectorStoreInfo?.status"
          @update:vector-store-id="handleVectorStoreIdUpdate"
        />
      </div>

      <!-- FAQ 配置 -->
      <div v-if="isFAQ && formData" v-show="currentSection === 'faq'" class="section">
        <div class="section-content">
          <div class="section-header">
            <h3 class="section-title">{{ $t('knowledgeEditor.faq.title') }}</h3>
            <p class="section-desc">{{ $t('knowledgeEditor.faq.description') }}</p>
          </div>
          <div class="section-body">
            <div class="form-item">
              <label class="form-label required">{{ $t('knowledgeEditor.faq.indexModeLabel') }}</label>
              <t-radio-group
                v-model="formData.faqConfig.indexMode"
              >
                <t-radio-button value="question_only">{{ $t('knowledgeEditor.faq.modes.questionOnly') }}</t-radio-button>
                <t-radio-button value="question_answer">{{ $t('knowledgeEditor.faq.modes.questionAnswer') }}</t-radio-button>
              </t-radio-group>
              <p class="form-tip">{{ $t('knowledgeEditor.faq.indexModeDescription') }}</p>
            </div>
            <div class="form-item">
              <label class="form-label required">{{ $t('knowledgeEditor.faq.questionIndexModeLabel') }}</label>
              <t-radio-group
                v-model="formData.faqConfig.questionIndexMode"
              >
                <t-radio-button value="combined">{{ $t('knowledgeEditor.faq.modes.combined') }}</t-radio-button>
                <t-radio-button value="separate">{{ $t('knowledgeEditor.faq.modes.separate') }}</t-radio-button>
              </t-radio-group>
              <p class="form-tip">{{ $t('knowledgeEditor.faq.questionIndexModeDescription') }}</p>
            </div>
            <div class="faq-guide">
              <p>{{ $t('knowledgeEditor.faq.entryGuide') }}</p>
            </div>
          </div>
        </div>
      </div>

      <!-- 解析引擎 -->
      <div v-if="!isFAQ && formData && currentSection === 'parser'" class="section">
        <KBParserSettings
          :parser-engine-rules="formData.chunkingConfig.parserEngineRules"
          @update:parser-engine-rules="handleParserEngineRulesUpdate"
        />
      </div>

      <!-- 存储引擎 -->
      <div v-if="!isFAQ && formData && currentSection === 'storage'" class="section">
        <KBStorageSettings
          :storage-backend-id="formData.storageBackendId"
          :storage-provider="formData.storageProvider"
          :has-files="editorMode === 'edit' && hasFiles"
          @update:storage-backend-id="handleStorageBackendUpdate"
          @update:storage-provider="handleStorageProviderUpdate"
        />
      </div>

      <!-- 分块设置 -->
      <div v-if="!isFAQ" v-show="currentSection === 'chunking'" class="section">
        <KBChunkingSettings
          v-if="formData"
          :config="formData.chunkingConfig"
          @update:config="handleChunkingConfigUpdate"
        />
      </div>

      <!-- 多模态配置 -->
      <div v-if="!isFAQ" v-show="currentSection === 'multimodal'" class="section">
        <div v-if="formData" class="kb-multimodal-settings">
          <div class="section-header">
            <h2>{{ $t('knowledgeEditor.multimodal.title') }}</h2>
            <p class="section-description">{{ $t('knowledgeEditor.multimodal.description') }}</p>
          </div>

          <div class="settings-group">
            <!-- 多模态开关 -->
            <div class="setting-row" data-guide="kb-create-multimodal-toggle">
              <div class="setting-info">
                <label>{{ $t('knowledgeEditor.advanced.multimodal.label') }}</label>
                <p class="desc">{{ $t('knowledgeEditor.advanced.multimodal.description') }}</p>
              </div>
              <div class="setting-control">
                <t-switch
                  v-model="formData.multimodalConfig.enabled"
                  @change="handleMultimodalToggle"
                  size="medium"
                />
              </div>
            </div>

            <!-- VLLM 模型选择（多模态启用时） -->
            <div v-if="formData.multimodalConfig.enabled" class="setting-row"
              data-guide="kb-create-multimodal-vllm">
              <div class="setting-info">
                <label>{{ $t('knowledgeEditor.advanced.multimodal.vllmLabel') }} <span class="required">*</span></label>
                <p class="desc">{{ $t('knowledgeEditor.advanced.multimodal.vllmDescription') }}</p>
              </div>
              <div class="setting-control">
                <ModelSelector
                  model-type="VLLM"
                  :selected-model-id="formData.multimodalConfig.vllmModelId"
                  :all-models="allModels"
                  @update:selected-model-id="handleMultimodalVLLMChange"
                  @add-model="handleAddVLLMModel"
                  :placeholder="$t('knowledgeEditor.advanced.multimodal.vllmPlaceholder')"
                />
              </div>
            </div>

            <div v-if="formData.multimodalConfig.enabled" class="setting-row">
              <div class="setting-info">
                <label>{{ $t('knowledgeEditor.advanced.multimodal.descriptionLanguageLabel') }}</label>
                <p class="desc">{{ $t('knowledgeEditor.advanced.multimodal.descriptionLanguageDescription') }}</p>
              </div>
              <div class="setting-control">
                <t-select v-model="formData.multimodalConfig.descriptionLanguage" clearable
                  :placeholder="$t('knowledgeEditor.advanced.multimodal.descriptionLanguageAuto')">
                  <t-option value="Chinese" :label="$t('language.zhCN')" />
                  <t-option value="English" :label="$t('language.enUS')" />
                  <t-option value="Korean" :label="$t('language.koKR')" />
                  <t-option value="Russian" :label="$t('language.ruRU')" />
                </t-select>
              </div>
            </div>

            <div v-if="formData.multimodalConfig.enabled" class="setting-row setting-row-vertical">
              <div class="setting-info">
                <label>{{ $t('knowledgeEditor.advanced.multimodal.customInstructionsLabel') }}</label>
                <p class="desc">{{ $t('knowledgeEditor.advanced.multimodal.customInstructionsDescription') }}</p>
              </div>
              <div class="setting-control setting-control-full">
                <t-textarea v-model="formData.multimodalConfig.customInstructions"
                  :placeholder="$t('knowledgeEditor.advanced.multimodal.customInstructionsPlaceholder')"
                  :maxlength="4000" :autosize="{ minRows: 3, maxRows: 8 }" />
              </div>
            </div>

            <!-- 图片向量：默认关闭，显式开启才为图片单独编码、检索时召回 -->
            <div v-if="formData.multimodalConfig.enabled" class="setting-row">
              <div class="setting-info">
                <label>{{ $t('knowledgeEditor.advanced.multimodal.imageVectorLabel') }}</label>
                <p class="desc">{{ $t('knowledgeEditor.advanced.multimodal.imageVectorDescription') }}</p>
                <p v-if="formData.imageVectorEnabled && !embeddingTakesImages" class="desc desc-warning">
                  {{ $t('knowledgeEditor.advanced.multimodal.imageVectorModelUnsupported') }}
                </p>
              </div>
              <div class="setting-control">
                <t-switch v-model="formData.imageVectorEnabled" size="medium" />
              </div>
            </div>

            <div v-if="formData.multimodalConfig.enabled" class="setting-row setting-row-vertical image-panel-flush">
              <div class="setting-info">
                <label>{{ $t('knowledgeEditor.advanced.multimodal.imagePipelineSectionLabel') }}</label>
                <p class="desc">
                  {{ $t('knowledgeEditor.advanced.multimodal.imagePipelineSectionDescription') }}
                </p>
              </div>
              <!-- 面板取代了旧的观察开关：顶部多模态开关决定是否处理图片，
                   这里决定怎么处理。选择器没有空选项，默认 default（内部名，
                   UI 显示为「传统」）；选中的方案同时写回 imageAttrsEnabled
                   （只有智能模式点亮它），旧开关与属性面板跟随同一取值。 -->
              <ImagePipelineSettings
                v-model:params="formData.imagePipelineParams"
                :pipeline-id="formData.imagePipeline"
                @update:pipeline-id="onPipelineChange"
                @update:invalid="onPipelineInvalidChange"
              >
                <!-- 观察属性说明：收进面板的「附加说明」折叠区。属性字典来自后端注册表，
                     流水线声明不了它，所以由宿主通过插槽递进去；折叠交给面板统一负责，
                     这里不再套一层 details。 -->
                <template #notes>
                  <div
                    v-if="formData.multimodalConfig.enabled && formData.imageAttrsEnabled"
                    class="image-attr-block"
                  >
                    <div class="image-attr-heading">
                      <label>{{ $t('knowledgeEditor.advanced.multimodal.imageAttrsSchemaLabel') }}</label>
                      <p class="desc">{{ $t('knowledgeEditor.advanced.multimodal.imageAttrsSchemaDescription') }}</p>
                    </div>
                    <ul v-if="imageAttrDisplays.length" class="image-attr-list">
                      <li v-for="attr in imageAttrDisplays" :key="attr.name" class="image-attr-row">
                        <div class="image-attr-head">
                          <span class="image-attr-label">{{ attr.label }}</span>
                          <code class="image-attr-name">{{ attr.name }}</code>
                        </div>
                        <p v-if="attr.description" class="image-attr-desc">{{ attr.description }}</p>
                        <ul class="image-attr-value-list">
                          <li v-for="v in attr.values" :key="v.value" class="image-attr-value">
                            <code>{{ v.value }}</code>
                            <span class="image-attr-value-label">{{ v.label }}</span>
                          </li>
                        </ul>
                      </li>
                    </ul>
                    <div class="image-attr-section">
                      <div class="setting-info">
                        <label>{{ $t('knowledgeEditor.advanced.multimodal.imageAttrsOcrConditions') }}</label>
                        <p class="desc">{{ $t('knowledgeEditor.advanced.multimodal.imageAttrsOcrConditionsDesc') }}</p>
                      </div>
                      <ul class="image-attr-condition-list">
                        <li v-for="(cond, i) in imageAttrConditionDisplays" :key="i" class="image-attr-condition">
                          <span class="image-attr-condition-label">{{ cond.label }}</span>
                          <code class="image-attr-condition-raw">{{ cond.raw }}</code>
                        </li>
                      </ul>
                    </div>
                  </div>
                </template>
              </ImagePipelineSettings>
            </div>

          </div>
        </div>
      </div>

      <!-- 音频处理（ASR）设置 -->
      <div v-if="!isFAQ" v-show="currentSection === 'asr'" class="section">
        <div v-if="formData" class="kb-multimodal-settings">
          <div class="section-header">
            <h2>{{ $t('knowledgeEditor.asr.title') }}</h2>
            <p class="section-description">{{ $t('knowledgeEditor.asr.description') }}</p>
          </div>

          <div class="settings-group">
            <!-- ASR 开关 -->
            <div class="setting-row">
              <div class="setting-info">
                <label>{{ $t('knowledgeEditor.asr.label') }}</label>
                <p class="desc">{{ $t('knowledgeEditor.asr.desc') }}</p>
              </div>
              <div class="setting-control">
                <t-switch
                  v-model="formData.asrConfig.enabled"
                  size="medium"
                />
              </div>
            </div>

            <!-- ASR 模型选择 -->
            <div v-if="formData.asrConfig.enabled" class="setting-row">
              <div class="setting-info">
                <label>{{ $t('knowledgeEditor.asr.modelLabel') }} <span class="required">*</span></label>
                <p class="desc">{{ $t('knowledgeEditor.asr.modelDescription') }}</p>
              </div>
              <div class="setting-control">
                <ModelSelector
                  model-type="ASR"
                  :selected-model-id="formData.asrConfig.modelId"
                  :all-models="allModels"
                  @update:selected-model-id="(val: string) => { if (formData) formData.asrConfig.modelId = val }"
                  @add-model="handleAddASRModel"
                  :placeholder="$t('knowledgeEditor.asr.modelPlaceholder')"
                />
              </div>
            </div>
          </div>
        </div>
      </div>

      <!-- 视频处理设置 -->
      <div v-if="!isFAQ" v-show="currentSection === 'video'" class="section">
        <div v-if="formData" class="kb-multimodal-settings">
          <div class="section-header">
            <h2>{{ $t('knowledgeEditor.video.title') }}</h2>
            <p class="section-description">{{ $t('knowledgeEditor.video.description') }}</p>
          </div>

          <div class="settings-group">
            <!-- 视频解析开关 -->
            <div class="setting-row">
              <div class="setting-info">
                <label>{{ $t('knowledgeEditor.video.label') }}</label>
                <p class="desc">{{ $t('knowledgeEditor.video.desc') }}</p>
              </div>
              <div class="setting-control">
                <t-switch
                  v-model="formData.videoConfig.enabled"
                  size="medium"
                />
              </div>
            </div>

            <!-- 解析方式：仅旁白 / 仅画面 / 两者都做 -->
            <div v-if="formData.videoConfig.enabled" class="setting-row">
              <div class="setting-info">
                <label>{{ $t('knowledgeEditor.video.modeLabel') }}</label>
                <p class="desc">{{ $t('knowledgeEditor.video.modeDescription') }}</p>
                <p class="desc">{{ selectedVideoModeDescription }}</p>
              </div>
              <div class="setting-control">
                <t-select
                  v-model="formData.videoConfig.mode"
                  class="video-mode-select"
                  :popup-props="{ overlayClassName: 'video-mode-popup' }"
                  :options="videoModeOptions"
                >
                  <template #option="{ option }">
                    <div class="video-mode-option">
                      <span class="video-mode-option__label">{{ option.label }}</span>
                      <span class="video-mode-option__desc">{{ option.desc }}</span>
                    </div>
                  </template>
                </t-select>
              </div>
            </div>

            <!-- 视频直读：把整段视频交给视频理解模型，一次读完画面与旁白 -->
            <div v-if="formData.videoConfig.enabled && videoModeUsesDirect" class="setting-row">
              <div class="setting-info">
                <label>{{ $t('knowledgeEditor.video.videoModelLabel') }}</label>
                <p class="desc">{{ $t('knowledgeEditor.video.videoModelDescription') }}</p>
                <p v-if="!videoDirectModelConfigured" class="desc video-asr-warning">
                  {{ $t('knowledgeEditor.video.videoModelRequired') }}
                </p>
                <p class="desc">{{ $t('knowledgeEditor.video.directFallbackHint') }}</p>
              </div>
              <div class="setting-control video-model-control">
                <ModelSelector
                  model-type="Video"
                  :selected-model-id="formData.videoConfig.videoModelId"
                  :all-models="allModels"
                  clearable
                  @update:selected-model-id="(val: string) => { if (formData) formData.videoConfig.videoModelId = val }"
                  @add-model="handleAddVideoModel"
                  :placeholder="$t('knowledgeEditor.video.videoModelPlaceholder')"
                />
                <p class="video-model-hint">{{ $t('knowledgeEditor.video.videoModelHint') }}</p>
              </div>
            </div>

            <!-- 传输方式：整段视频怎么送到模型。auto 按文件大小二选一，base64 承诺
                 不落第三方临时存储，url 表示视频本来就有公网地址。 -->
            <div v-if="formData.videoConfig.enabled && videoModeUsesDirect" class="setting-row">
              <div class="setting-info">
                <label>{{ $t('knowledgeEditor.video.directInputLabel') }}</label>
                <p class="desc">{{ $t('knowledgeEditor.video.directInputDescription') }}</p>
                <p class="desc">{{ selectedDirectInputDescription }}</p>
                <p class="desc video-transport-cost">{{ $t('knowledgeEditor.video.directInputCostHint') }}</p>
              </div>
              <div class="setting-control">
                <t-select
                  v-model="formData.videoConfig.directInput"
                  class="video-transport-select"
                  :popup-props="{ overlayClassName: 'video-transport-popup' }"
                  :options="videoDirectInputOptions"
                >
                  <template #option="{ option }">
                    <div class="video-transport-option">
                      <span class="video-transport-option__label">{{ option.label }}</span>
                      <span class="video-transport-option__desc">{{ option.desc }}</span>
                    </div>
                  </template>
                </t-select>
              </div>
            </div>

            <!-- 直读要求：追加到固定 prompt 之后，不能覆盖输出格式与「不许猜」 -->
            <div v-if="formData.videoConfig.enabled && videoModeUsesDirect"
              class="setting-row setting-row-vertical">
              <div class="setting-info">
                <label>{{ $t('knowledgeEditor.video.directPromptLabel') }}</label>
                <p class="desc">{{ $t('knowledgeEditor.video.directPromptDescription') }}</p>
              </div>
              <div class="setting-control setting-control-full">
                <t-textarea v-model="formData.videoConfig.directPrompt"
                  :placeholder="$t('knowledgeEditor.video.directPromptPlaceholder')"
                  :maxlength="4000" :autosize="{ minRows: 3, maxRows: 8 }" />
              </div>
            </div>

            <!-- 视频专用 ASR 模型：独立配置，不沿用「音频处理」里的模型 -->
            <div v-if="formData.videoConfig.enabled && videoModeUsesAudio" class="setting-row">
              <div class="setting-info">
                <label>{{ $t('knowledgeEditor.video.modelLabel') }}</label>
                <p class="desc">{{ $t('knowledgeEditor.video.modelDescription') }}</p>
                <p v-if="!videoAudioModelConfigured" class="desc video-asr-warning">
                  {{ $t('knowledgeEditor.video.asrRequired') }}
                </p>
              </div>
              <div class="setting-control video-model-control">
                <ModelSelector
                  model-type="ASR"
                  :selected-model-id="formData.videoConfig.modelId"
                  :all-models="allModels"
                  clearable
                  @update:selected-model-id="(val: string) => { if (formData) formData.videoConfig.modelId = val }"
                  @add-model="handleAddASRModel"
                  :placeholder="$t('knowledgeEditor.video.modelPlaceholder')"
                />
                <p class="video-model-hint">{{ $t('knowledgeEditor.video.asrHint') }}</p>
              </div>
            </div>

            <!-- 视频转写的语言：下拉选择厂商语言代码，清空即自动检测 -->
            <div v-if="formData.videoConfig.enabled && videoModeUsesAudio" class="setting-row">
              <div class="setting-info">
                <label>{{ $t('knowledgeEditor.video.languageLabel') }}</label>
                <p class="desc">{{ $t('knowledgeEditor.video.languageDescription') }}</p>
              </div>
              <div class="setting-control">
                <t-select
                  v-model="videoLanguageModel"
                  :options="videoLanguageOptions"
                  filterable
                  creatable
                  clearable
                  :placeholder="$t('knowledgeEditor.video.languagePlaceholder')"
                  :style="{ width: '280px' }"
                />
              </div>
            </div>

            <!-- 画面视觉模型：视频页自己的 VLM，独立于「图像处理」的 vlm_config -->
            <div v-if="formData.videoConfig.enabled && videoModeUsesFrames" class="setting-row">
              <div class="setting-info">
                <label>{{ $t('knowledgeEditor.video.vlmLabel') }}</label>
                <p class="desc">{{ $t('knowledgeEditor.video.vlmDescription') }}</p>
                <p v-if="!videoFrameModelConfigured" class="desc video-asr-warning">
                  {{ videoModeUsesAudio
                    ? $t('knowledgeEditor.video.vlmPartial')
                    : $t('knowledgeEditor.video.vlmRequired') }}
                </p>
              </div>
              <div class="setting-control video-model-control">
                <ModelSelector
                  model-type="VLLM"
                  :selected-model-id="formData.videoConfig.vlm.modelId"
                  :all-models="allModels"
                  clearable
                  @update:selected-model-id="(val: string) => { if (formData) formData.videoConfig.vlm.modelId = val }"
                  @add-model="handleAddVLLMModel"
                  :placeholder="$t('knowledgeEditor.video.vlmPlaceholder')"
                />
                <p class="video-model-hint">{{ $t('knowledgeEditor.video.vlmHint') }}</p>
              </div>
            </div>

            <!-- 抽帧上限：一次视频最多送给视觉模型的帧数 -->
            <div v-if="formData.videoConfig.enabled && videoModeUsesFrames" class="setting-row">
              <div class="setting-info">
                <label>{{ $t('knowledgeEditor.video.maxFramesLabel') }}</label>
                <p class="desc">{{ $t('knowledgeEditor.video.maxFramesDescription') }}</p>
              </div>
              <div class="setting-control">
                <t-input-number
                  v-model="formData.videoConfig.maxFrames"
                  :min="1"
                  :max="60"
                  :step="1"
                  theme="normal"
                  style="width: 120px;"
                />
              </div>
            </div>

            <!-- 采样间隔：0 表示按视频时长与帧数上限自动计算 -->
            <div v-if="formData.videoConfig.enabled && videoModeUsesFrames" class="setting-row">
              <div class="setting-info">
                <label>{{ $t('knowledgeEditor.video.frameIntervalLabel') }}</label>
                <p class="desc">{{ $t('knowledgeEditor.video.frameIntervalDescription') }}</p>
              </div>
              <div class="setting-control">
                <t-input-number
                  v-model="formData.videoConfig.frameIntervalSeconds"
                  :min="0"
                  :max="3600"
                  :step="5"
                  theme="normal"
                  style="width: 120px;"
                />
              </div>
            </div>

            <!-- 画面描述语言：与「图像处理」同一组选项，空值跟随请求语言 -->
            <div v-if="formData.videoConfig.enabled && videoModeUsesFrames" class="setting-row">
              <div class="setting-info">
                <label>{{ $t('knowledgeEditor.video.vlmLanguageLabel') }}</label>
                <p class="desc">{{ $t('knowledgeEditor.video.vlmLanguageDescription') }}</p>
              </div>
              <div class="setting-control">
                <t-select v-model="formData.videoConfig.vlm.descriptionLanguage" clearable
                  :placeholder="$t('knowledgeEditor.video.vlmLanguageAuto')">
                  <t-option value="Chinese" :label="$t('language.zhCN')" />
                  <t-option value="English" :label="$t('language.enUS')" />
                  <t-option value="Korean" :label="$t('language.koKR')" />
                  <t-option value="Russian" :label="$t('language.ruRU')" />
                </t-select>
              </div>
            </div>

            <!-- 画面描述要求：追加到固定 prompt 之后，不能覆盖「看不清就说不清楚」 -->
            <div v-if="formData.videoConfig.enabled && videoModeUsesFrames"
              class="setting-row setting-row-vertical">
              <div class="setting-info">
                <label>{{ $t('knowledgeEditor.video.customInstructionsLabel') }}</label>
                <p class="desc">{{ $t('knowledgeEditor.video.customInstructionsDescription') }}</p>
              </div>
              <div class="setting-control setting-control-full">
                <t-textarea v-model="formData.videoConfig.vlm.customInstructions"
                  :placeholder="$t('knowledgeEditor.video.customInstructionsPlaceholder')"
                  :maxlength="4000" :autosize="{ minRows: 3, maxRows: 8 }" />
              </div>
            </div>
          </div>
        </div>
      </div>

      <!-- 知识图谱 -->
      <div v-if="!isFAQ && currentSection === 'graph'" class="section">
        <GraphSettings
          v-if="formData"
          :graph-extract="formData.nodeExtractConfig"
          :model-id="formData.modelConfig.llmModelId"
          :all-models="allModels"
          @update:graphExtract="handleNodeExtractUpdate"
        />
      </div>

      <!-- 高级设置 -->
      <div v-if="!isFAQ" v-show="currentSection === 'advanced'" class="section">
        <KBAdvancedSettings
          ref="advancedSettingsRef"
          v-if="formData"
          :question-generation="formData.questionGenerationConfig"
          :auto-tag="formData.autoTagConfig"
                    :profile-config="formData.profileConfig"
          :rag-enabled="formData.indexingStrategy?.vectorEnabled || formData.indexingStrategy?.keywordEnabled"
          :all-models="allModels"
          :table-metadata-instructions="formData.chunkingConfig.tableMetadataInstructions"
          @update:question-generation="handleQuestionGenerationUpdate"
          @update:auto-tag="(value) => { if (formData) formData.autoTagConfig = value }"
                    @update:profile-config="(value) => { if (formData) formData.profileConfig = value }"
          @update:table-metadata-instructions="(value: string) => { if (formData) formData.chunkingConfig.tableMetadataInstructions = value }"
        />
      </div>

      <!-- 数据源管理（仅编辑模式） -->
      <div v-if="editorMode === 'edit' && activeKbId && currentSection === 'datasource'" class="section">
        <DataSourceSettings :kb-id="activeKbId" @count="dsCount = $event" />
      </div>

      <!-- 共享设置（仅编辑模式） -->
      <div v-if="editorMode === 'edit' && activeKbId && currentSection === 'share'" class="section">
        <KBShareSettings :kb-id="activeKbId" :can-share="canShareKB" />
      </div>

      <!-- 活动记录（仅编辑模式，KB 所属租户内 Owner/Admin） -->
      <div v-if="editorMode === 'edit' && activeKbId && canViewActivity && currentSection === 'activity'" class="section">
        <KnowledgeBaseActivitySettings :kb-id="activeKbId" :active="currentSection === 'activity'" />
      </div>
    </div>

    <template #footer-note>
      <p v-if="isPostCreateSession" class="settings-footer-note">
        <t-icon name="check-circle-filled" class="settings-footer-note__icon" />
        <span>
          <strong>{{ $t('knowledgeEditor.postCreateHint.title') }}</strong>
          {{ $t('knowledgeEditor.postCreateHint.footer') }}
        </span>
      </p>
      <p v-if="isInstantSection" class="settings-footer-note">
        <t-icon name="info-circle-filled" class="settings-footer-note__icon" />
        <span>{{ $t('knowledgeEditor.footer.instantEffect') }}</span>
      </p>
    </template>
    <template #footer>
      <t-button v-if="isInstantSection" theme="default" variant="outline" @click="modalShell.requestClose">
        {{ $t('common.close') }}
      </t-button>
      <template v-else>
        <t-button theme="default" variant="outline" @click="modalShell.requestClose">
          {{ $t('common.cancel') }}
        </t-button>
        <t-button theme="primary" data-guide="kb-create-submit" @click="handleSubmit" :loading="saving"
          :disabled="loading">
          {{ saveButtonLabel }}
        </t-button>
      </template>
    </template>
  </SettingsModalShell>

  <KbCreateContextualGuide :when="visible && editorMode === 'create'" :is-faq="isFAQ"
    :needs-embedding="kbCreateNeedsEmbedding" />
</template>

<script setup lang="ts">
import { ref, computed, watch, onMounted, onBeforeUnmount } from 'vue'
import KbCreateContextualGuide from '@/components/KbCreateContextualGuide.vue'
import { KB_EDITOR_FOCUS_SECTION_EVENT, markContextualGuideDone } from '@/config/contextualGuides'
import { MessagePlugin, DialogPlugin } from 'tdesign-vue-next'
import { useModalShell } from '@/composables/useModalShell'
import SettingsModalShell from '@/components/SettingsModalShell.vue'
import {
  createKnowledgeBase,
  getKnowledgeBaseById,
  listKnowledgeFiles,
  updateKnowledgeBase,
  rebuildKBIndex,
  generateKnowledgeBaseProfile,
  mergeImageActions,
  fetchImageAttrSchema,
  FALLBACK_IMAGE_ATTR_SCHEMA,
  type ImageActionsConfig,
  type ImageAttrSchema,
  type KnowledgeBaseProfile,
} from '@/api/knowledge-base'
import {
  buildImageProcessingConfig,
  resolveImagePipelineFromKb as resolveKbImagePipeline,
  IMAGE_PIPELINE_DEFAULT,
  IMAGE_PIPELINE_SMARTOCR,
} from '@/utils/imageProcessingConfig'
import { imageAttrDisplay, imageAttrConditionDisplay } from '@/utils/imageAttrDisplay'

// The image-attribute registry, fetched from the backend (single source of
// truth). Falls back to the static registry until the endpoint answers.
const imageAttrSchema = ref<ImageAttrSchema | null>(null)
const displaySchema = computed<ImageAttrSchema>(
  () => imageAttrSchema.value ?? FALLBACK_IMAGE_ATTR_SCHEMA,
)
async function loadImageAttrSchema(kbId: string) {
  try {
    imageAttrSchema.value = await fetchImageAttrSchema(kbId)
  } catch {
    imageAttrSchema.value = null
  }
}
import { updateKBConfig, type KBModelConfigRequest } from '@/api/initialization'
import { useChatResourcesStore } from '@/stores/chatResources'
import { selectInitialModelId } from '@/utils/modelDefaults'
import { copyWithToast } from '@/utils/clipboard'
import { useEditorResourcesStore } from '@/stores/editorResources'
import { useUIStore } from '@/stores/ui'
import { useAuthStore } from '@/stores/auth'
import KBModelConfig from './settings/KBModelConfig.vue'
import KBParserSettings from './settings/KBParserSettings.vue'
import KBStorageSettings from './settings/KBStorageSettings.vue'
import KBChunkingSettings from './settings/KBChunkingSettings.vue'
import KBVectorStoreSettings from './settings/KBVectorStoreSettings.vue'
import KBAdvancedSettings from './settings/KBAdvancedSettings.vue'
import ModelSelector from '@/components/ModelSelector.vue'
import GraphSettings from './settings/GraphSettings.vue'
import {
  isVideoAudioModelConfigured,
  isVideoDirectModelConfigured,
  isVideoFrameModelConfigured,
  normalizeVideoDirectInput,
} from './videoConfig'
import { normalizeVideoLanguage } from './utils/videoLanguage'
import KBShareSettings from './settings/KBShareSettings.vue'
import DataSourceSettings from './settings/DataSourceSettings.vue'
import KnowledgeBaseActivitySettings from './settings/KnowledgeBaseActivitySettings.vue'
import ImagePipelineSettings from './ImagePipelineSettings.vue'
import { useI18n } from 'vue-i18n'
import AssistantActionButton from '@/components/assistant/AssistantActionButton.vue'

const uiStore = useUIStore()
const authStore = useAuthStore()
const chatResources = useChatResourcesStore()
const editorResources = useEditorResourcesStore()
const { t, te } = useI18n()

// The attribute panel and the OCR conditions are both rendered from the
// registry, in the operator's language: the registry supplies the wording and
// the i18n overlay translates it, so a new backend attribute shows up here
// without a frontend change.
const imageAttrDisplays = computed(() =>
  displaySchema.value.attributes.map((attr) => imageAttrDisplay(attr, t, te)),
)
// The conditions the knowledge base actually runs with: a list customised through the
// API is shown as is, otherwise mergeImageActions filled in the default.
const imageAttrConditionDisplays = computed(() =>
  (formData.value.imageActions as ImageActionsConfig).ocr.on.map((cond) =>
    imageAttrConditionDisplay(cond, displaySchema.value, t, te),
  ),
)

// Props
const props = defineProps<{
  visible: boolean
  mode: 'create' | 'edit'
  kbId?: string
  initialType?: 'document' | 'faq'
}>()

// Emits
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'success', kbId: string): void
}>()

/** 首次保存创建成功后留在弹窗内，继续配置共享等设置 */
const savedKbId = ref<string | null>(null)
const editorMode = computed(() => (savedKbId.value ? 'edit' : props.mode))
const activeKbId = computed(() => savedKbId.value ?? props.kbId)
const isPostCreateSession = computed(() => !!savedKbId.value)
const saveButtonLabel = computed(() =>
  editorMode.value === 'create'
    ? t('knowledgeEditor.buttons.create')
    : t('knowledgeEditor.buttons.saveAndClose')
)

const copyKbId = async () => {
  await copyWithToast(activeKbId.value, 'common.copied')
}

const currentSection = ref<string>('basic')

const onKbEditorFocusSection = (event: Event) => {
  const section = (event as CustomEvent<{ section?: string }>).detail?.section
  if (section) {
    currentSection.value = section
  }
}

onMounted(() => {
  window.addEventListener(KB_EDITOR_FOCUS_SECTION_EVENT, onKbEditorFocusSection)
})

onBeforeUnmount(() => {
  window.removeEventListener(KB_EDITOR_FOCUS_SECTION_EVENT, onKbEditorFocusSection)
})
const saving = ref(false)
const loading = ref(false)
const allModels = ref<any[]>([])
const hasFiles = ref(false)
// AI-generated knowledge-base description (edit mode only). Kept outside
// formData because it is never submitted: the backend owns it.
const generatedProfile = ref<KnowledgeBaseProfile | null>(null)
const generatingProfile = ref(false)
const generatedProfileHasText = computed(() => {
  const p = generatedProfile.value
  return !!(p && (p.gist || p.topics?.length || p.typical_questions?.length))
})
const generatedProfileMeta = computed(() => {
  const p = generatedProfile.value
  if (!p || !p.generated_at) return ''
  const when = new Date(p.generated_at)
  const stamp = isNaN(when.getTime()) ? p.generated_at : when.toLocaleString()
  return t('knowledgeEditor.basic.profile.generatedAt', {
    time: stamp,
    count: p.stats?.document_count ?? 0,
  })
})
const initialStorageProvider = ref<string>('')
/** Tenant-wide default from Settings → Storage engine (used when creating a KB). */
const tenantDefaultStorageProvider = ref('local')
const initialIndexingStrategy = ref<any>(null)
const dsCount = ref(0)
// Identifier of the user who created this KB. Empty for older rows
// that predate per-KB ownership tracking; those KBs have no "owner" and
// only tenant Admin+ can mutate their share settings.
const kbCreatorId = ref<string>('')
const kbTenantId = ref<number>(0)

// Backend gate for /knowledge-bases/:id/shares (POST/PUT/DELETE) is
// g.OwnedKBOrAdmin(): only the KB creator or tenant Admin+ may mutate
// shares. Org-admins on a shared KB do NOT pass this guard, so they
// would only see 403s if we let them try. Mirror the matrix here so
// the buttons disappear instead of failing.
const canShareKB = computed(() => {
  if (!activeKbId.value) return false
  const userId = authStore.user?.id || ''
  if (kbCreatorId.value && userId && kbCreatorId.value === userId) return true
  return authStore.hasRole('admin')
})

const isKbOwner = computed(() => {
  const userId = authStore.user?.id || ''
  return Boolean(kbCreatorId.value && userId && kbCreatorId.value === userId)
})

const canViewActivity = computed(() => {
  if (editorMode.value !== 'edit' || !activeKbId.value) return false
  if (Number(kbTenantId.value || 0) !== Number(authStore.currentTenantId || 0)) return false
  return isKbOwner.value || authStore.hasRole('admin')
})
// 用户是否在分块设置中手动改过任何值。一旦为 true，就不再根据索引策略自动调整默认分块参数。
const chunkingDirty = ref(false)

// 仅 Wiki 索引模式下的分块预设：更大 chunk、无 overlap、关闭父子分块。
// 该预设只在「创建模式」下、且用户尚未手动调整分块参数时生效，避免覆盖既有 KB 的配置。
const WIKI_ONLY_CHUNKING_PRESET = {
  chunkSize: 2048,
  chunkOverlap: 0,
  enableParentChild: false,
} as const

// Non-Wiki-only fallback. Mirrors chunker.DefaultChunkSize and
// DefaultChunkOverlap on the backend so a freshly created KB uses
// the same numbers whether the editor sets them or the splitter
// falls back to its package defaults.
const DEFAULT_CHUNKING_PRESET = {
  chunkSize: 512,
  chunkOverlap: 80,
  enableParentChild: true,
} as const

// 这些分区的操作在点击时即时生效（共享 / 数据源 / 活动记录），不经过底部「保存」，
// 因此底部只显示「关闭」并提示，避免用户以为需要再点保存或以为「取消」能撤销。
const INSTANT_SECTIONS = new Set(['datasource', 'share', 'activity'])
const isInstantSection = computed(() => INSTANT_SECTIONS.has(currentSection.value))

const VIDEO_PARSE_MODES = ['audio_only', 'keyframes', 'audio_and_keyframes', 'video_direct'] as const

// Unknown/old modes would render as an empty dropdown; the backend coalesces
// them to audio_only on save, so show the same value here.
const normalizeVideoMode = (mode?: string) =>
  VIDEO_PARSE_MODES.includes(mode as (typeof VIDEO_PARSE_MODES)[number]) ? mode! : 'audio_only'

// 视频解析方式。四档共用同一份 video_config：audio_only 只读旁白，
// keyframes 只描述画面，audio_and_keyframes 两者都做并按时间合并，
// video_direct 把整段视频交给视频理解模型一次读完（也是唯一会消耗上传带宽的一档）。
// 每档的说明直接写进下拉项，选之前就能比较成本与效果。
const videoModeOptions = computed(() => [
  {
    value: 'audio_only',
    label: t('knowledgeEditor.video.modeAudioOnly'),
    desc: t('knowledgeEditor.video.modeAudioOnlyDesc'),
  },
  {
    value: 'keyframes',
    label: t('knowledgeEditor.video.modeKeyframes'),
    desc: t('knowledgeEditor.video.modeKeyframesDesc'),
  },
  {
    value: 'audio_and_keyframes',
    label: t('knowledgeEditor.video.modeAudioKeyframes'),
    desc: t('knowledgeEditor.video.modeAudioKeyframesDesc'),
  },
  {
    value: 'video_direct',
    label: t('knowledgeEditor.video.modeDirect'),
    desc: t('knowledgeEditor.video.modeDirectDesc'),
  },
])

// 选中的档位决定要显示哪个模型依赖：旁白要 ASR，画面要 VLM，直读要视频模型。
const videoModeUsesAudio = computed(() => {
  const mode = formData.value?.videoConfig?.mode
  return mode !== 'keyframes' && mode !== 'video_direct'
})
const videoModeUsesFrames = computed(() => {
  const mode = formData.value?.videoConfig?.mode
  return mode === 'keyframes' || mode === 'audio_and_keyframes'
})
const videoModeUsesDirect = computed(() => formData.value?.videoConfig?.mode === 'video_direct')
// 与后端同一套判定：视频转写只看视频页自己的 ASR 模型，音频页配了也不算。
const videoAudioModelConfigured = computed(() =>
  isVideoAudioModelConfigured(formData.value?.videoConfig))
// 与后端同一套判定：画面描述只看视频页自己的 VLM，与「图像处理」无关。
const videoFrameModelConfigured = computed(() =>
  isVideoFrameModelConfigured(formData.value?.videoConfig))
// 与后端同一套判定：直读只看视频页自己的视频模型，ASR / VLM 都不顶替。
const videoDirectModelConfigured = computed(() =>
  isVideoDirectModelConfigured(formData.value?.videoConfig))
const selectedVideoModeDescription = computed(() => {
  switch (formData.value?.videoConfig?.mode) {
    case 'keyframes':
      return t('knowledgeEditor.video.modeKeyframesDesc')
    case 'audio_and_keyframes':
      return t('knowledgeEditor.video.modeAudioKeyframesDesc')
    case 'video_direct':
      return t('knowledgeEditor.video.modeDirectDesc')
    default:
      return t('knowledgeEditor.video.modeAudioOnlyDesc')
  }
})

// 转写语言：选项值是 ASR 厂商认的语言代码，不是界面语言名；显示名走 i18n。
// 空值即自动检测——清空下拉（或选中后点清除）存回 video_config.language 的
// 仍是 ''，与原来「留空自动检测」的语义一致。creatable 允许 es / fr / yue
// 这类未列出的代码手输；TDesign 清空时给的是 undefined，统一在 setter 归一。
const videoLanguageOptions = computed(() => [
  { label: t('knowledgeEditor.video.languageOptions.zh'), value: 'zh' },
  { label: t('knowledgeEditor.video.languageOptions.en'), value: 'en' },
  { label: t('knowledgeEditor.video.languageOptions.ja'), value: 'ja' },
  { label: t('knowledgeEditor.video.languageOptions.ko'), value: 'ko' },
  { label: t('knowledgeEditor.video.languageOptions.ru'), value: 'ru' },
])

const videoLanguageModel = computed<string>({
  get: () => normalizeVideoLanguage(formData.value?.videoConfig?.language),
  set: (selected: unknown) => {
    if (formData.value) formData.value.videoConfig.language = normalizeVideoLanguage(selected)
  },
})

// 直读的传输方式。auto 是本页默认，也是唯一按文件大小决策的一档；
// base64 承诺视频不落厂商的临时存储（过大时直接失败，绝不偷偷上传），
// upload 永远走临时存储，url 表示视频已经有公网地址、由调用方提供。
// 说明直接写进下拉项，选之前就能看到限制与代价。
const videoDirectInputOptions = computed(() => [
  {
    value: 'auto',
    label: t('knowledgeEditor.video.directInputAuto'),
    desc: t('knowledgeEditor.video.directInputAutoDesc'),
  },
  {
    value: 'base64',
    label: t('knowledgeEditor.video.directInputBase64'),
    desc: t('knowledgeEditor.video.directInputBase64Desc'),
  },
  {
    value: 'upload',
    label: t('knowledgeEditor.video.directInputUpload'),
    desc: t('knowledgeEditor.video.directInputUploadDesc'),
  },
  {
    value: 'url',
    label: t('knowledgeEditor.video.directInputUrl'),
    desc: t('knowledgeEditor.video.directInputUrlDesc'),
  },
])
// 选中的一档的说明也显示在选择器下面：下拉收起后仍然能看到它承诺了什么。
const selectedDirectInputDescription = computed(() => {
  switch (normalizeVideoDirectInput(formData.value?.videoConfig?.directInput)) {
    case 'base64':
      return t('knowledgeEditor.video.directInputBase64Desc')
    case 'upload':
      return t('knowledgeEditor.video.directInputUploadDesc')
    case 'url':
      return t('knowledgeEditor.video.directInputUrlDesc')
    default:
      return t('knowledgeEditor.video.directInputAutoDesc')
  }
})

const navItems = computed(() => {
  const items: { key: string; icon: string; label: string; badge?: number }[] = [
    { key: 'basic', icon: 'info-circle', label: t('knowledgeEditor.sidebar.basic') },
    { key: 'models', icon: 'control-platform', label: t('knowledgeEditor.sidebar.models') },
    // VectorStore binding section — present in both create and edit
    // modes. Create mode shows a dropdown; edit mode shows the bound
    // store read-only with an immutability hint.
    { key: 'vectorStore', icon: 'data-base', label: t('knowledgeEditor.sidebar.vectorStore') }
  ]
  if (formData.value?.type === 'faq') {
    items.push({ key: 'faq', icon: 'help-circle', label: t('knowledgeEditor.sidebar.faq') })
  } else {
    items.push(
      { key: 'parser', icon: 'file-search', label: t('settings.parserEngine') },
      { key: 'multimodal', icon: 'image', label: t('knowledgeEditor.sidebar.multimodal') },
      { key: 'asr', icon: 'sound', label: t('knowledgeEditor.sidebar.asr') },
      { key: 'video', icon: 'video', label: t('knowledgeEditor.sidebar.video') },
      { key: 'storage', icon: 'cloud', label: t('knowledgeEditor.sidebar.storage') },
      { key: 'chunking', icon: 'file-copy', label: t('knowledgeEditor.sidebar.chunking') },
      { key: 'graph', icon: 'chart-bubble', label: t('knowledgeEditor.sidebar.graph') },
      { key: 'advanced', icon: 'setting', label: t('knowledgeEditor.sidebar.advanced') }
    )
    if (editorMode.value === 'edit' && activeKbId.value) {
      items.push({ key: 'datasource', icon: 'cloud-download', label: t('knowledgeEditor.sidebar.datasource'), badge: dsCount.value || undefined })
    }
  }
  if (editorMode.value === 'edit' && activeKbId.value && !authStore.isLiteMode) {
    items.push({ key: 'share', icon: 'share', label: t('knowledgeEditor.sidebar.share') })
  }
  if (canViewActivity.value) {
    items.push({ key: 'activity', icon: 'history', label: t('knowledgeEditor.sidebar.activity') })
  }
  return items
})

// 左侧导航分组（与 AgentEditorModal 对齐）
const navGroups = computed(() => {
  const itemMap = new Map(navItems.value.map((item) => [item.key, item]))
  const pickItems = (keys: string[]) =>
    keys.map((key) => itemMap.get(key)).filter(Boolean) as typeof navItems.value
  return [
    {
      key: 'basic',
      label: t('knowledgeEditor.navGroups.basic'),
      items: pickItems(['basic', 'models', 'vectorStore', 'faq']),
    },
    {
      key: 'processing',
      label: t('knowledgeEditor.navGroups.processing'),
      items: pickItems(['parser', 'chunking', 'multimodal', 'asr', 'video', 'graph', 'advanced']),
    },
    {
      key: 'data',
      label: t('knowledgeEditor.navGroups.data'),
      items: pickItems(['storage', 'datasource']),
    },
    {
      key: 'integration',
      label: t('knowledgeEditor.navGroups.integration'),
      items: pickItems(['share']),
    },
    {
      key: 'management',
      label: t('knowledgeEditor.navGroups.management'),
      items: pickItems(['activity']),
    },
  ].filter((group) => group.items.length > 0)
})

// 模型配置引用
const modelConfigRef = ref<InstanceType<typeof KBModelConfig>>()
const advancedSettingsRef = ref<InstanceType<typeof KBAdvancedSettings>>()

// 表单数据
const formData = ref<any>(null)
// 图片向量只在向量模型能处理图片时生效；模型列表里查不到（未加载、跨租户共享）时
// 不报警，后端会按实际模型判断。
const embeddingTakesImages = computed(() => {
  const id = formData.value?.modelConfig.embeddingModelId
  const model = id ? allModels.value.find((m) => m.id === id) : undefined
  return !model || !!model.capabilities?.input?.includes('image')
})
const isFAQ = computed(() => formData.value?.type === 'faq')

const kbCreateNeedsEmbedding = computed(() => {
  if (!formData.value || formData.value.type === 'faq') return false
  const s = formData.value.indexingStrategy
  return Boolean(s?.vectorEnabled || s?.keywordEnabled)
})

const applyDefaultModelsIfEmpty = () => {
  if (!formData.value || editorMode.value !== 'create') return
  const chatModelId = selectInitialModelId(allModels.value, 'KnowledgeQA')
  const embeddingModelId = selectInitialModelId(allModels.value, 'Embedding')
  const vlmModelId = selectInitialModelId(allModels.value, 'VLLM')
  const asrModelId = selectInitialModelId(allModels.value, 'ASR')
  if (!formData.value.modelConfig.llmModelId && chatModelId) {
    formData.value.modelConfig.llmModelId = chatModelId
  }
  if (!formData.value.modelConfig.embeddingModelId && embeddingModelId) {
    formData.value.modelConfig.embeddingModelId = embeddingModelId
  }
  if (!formData.value.multimodalConfig.vllmModelId && vlmModelId) {
    formData.value.multimodalConfig.vllmModelId = vlmModelId
  }
  if (!formData.value.asrConfig.modelId && asrModelId) {
    formData.value.asrConfig.modelId = asrModelId
  }
}

watch(
  () => formData.value?.type,
  (newType, oldType) => {
    if (!formData.value) return
    if (newType === 'faq') {
      if (!formData.value.faqConfig) {
        formData.value.faqConfig = { indexMode: 'question_only', questionIndexMode: 'separate' }
      }
      if (!['basic', 'models', 'faq'].includes(currentSection.value)) {
        currentSection.value = 'faq'
      }
    } else if (oldType === 'faq' && currentSection.value === 'faq') {
      currentSection.value = 'basic'
    }
  }
)

// 初始化表单数据
const initFormData = (type: 'document' | 'faq' = 'document') => {
  return {
    type,
    name: '',
    description: '',
    faqConfig: {
      indexMode: 'question_only',
      questionIndexMode: 'separate'
    },
    modelConfig: {
      llmModelId: '',
      embeddingModelId: '',
      wikiSynthesisModelId: '',
    },
    chunkingConfig: {
      chunkSize: 512,
      // 80 ≈ 15% of chunkSize — community-recommended sweet spot.
      // Aligned with chunker.DefaultChunkOverlap on the backend.
      chunkOverlap: 80,
      separators: ['\n\n', '\n', '。', '！', '？', ';', '；'],
      parserEngineRules: undefined as any,
      enableParentChild: true,
      parentChunkSize: 4096,
      childChunkSize: 384,
      // New KBs default to the adaptive auto-strategy. User can change in the UI.
      strategy: 'auto' as string,
      tokenLimit: 0,
      languages: [] as string[],
      tableMetadataInstructions: ''
    },
    storageBackendId: '' as string,
    storageProvider: '' as string,
    multimodalConfig: {
      enabled: false,
      vllmModelId: '',
      descriptionLanguage: '',
      customInstructions: ''
    },
    // 图片解析方案：方案选择与各方案的设置由 ImagePipelineSettings 编辑，每条
    // 设置都存在声明它的那个方案的槽位里（见 pipelineParamKey），所以切走再切回
    // 不会丢设置；其余配置（model_id 等）按加载时的快照原样回传，避免把 API 侧
    // 写入的设置洗掉。新建模式也必须用完整默认动作初始化——imageActions.ocr
    // .on 直接被面板渲染，缺省会让面板读空列表。
    imageAttrsEnabled: false,
    // 图片向量默认关闭：能处理图片的向量模型也常只用来编码文本。
    imageVectorEnabled: false,
    imageActions: mergeImageActions(),
    // 方案没有「留空」选项：多模态开关决定是否处理图片，开了就一定要有
    // 方案可跑，所以默认落在 default（内部名，UI 显示为「传统」）。选中的
    // 方案决定旧观察开关的取值（见 onPipelineChange）。
    imagePipeline: IMAGE_PIPELINE_DEFAULT,
    imagePipelineParams: {} as Record<string, unknown>,
    imageProcessingConfigSnapshot: null as Record<string, unknown> | null,
    asrConfig: {
      enabled: false,
      modelId: '',
      language: ''
    },
    // 视频解析：默认关闭。mode 始终显式发送，免得老行（mode 缺省）在保存后
    // 被后端归一成别的读法；modelId/language 是视频页自己的配置，留空表示
    // 没有可用的 ASR 模型 / 自动检测，都不回退到「音频处理」。vlm 是画面描
    // 述自己的视觉模型与要求，同样不回退到「图像处理」的 vlm_config。
    // maxFrames / frameIntervalSeconds 是抽帧策略：默认最多 12 帧，间隔 0
    // 表示按视频时长与帧数上限自动计算（后端同样会夹取范围和默认值）。
    videoConfig: {
      enabled: false,
      mode: 'audio_only' as string,
      modelId: '' as string,
      language: '' as string,
      // 视频直读（video_direct）：视频模型、传输方式与追加要求，都是视频页自己的设置。
      videoModelId: '' as string,
      // 传输方式默认「自动」：按文件大小选 base64 内联或上传临时存储，
      // 与后端 NormalizeVideoDirectInput 的归一结果一致。
      directInput: 'auto' as string,
      directPrompt: '' as string,
      maxFrames: 12,
      frameIntervalSeconds: 0,
      vlm: {
        modelId: '' as string,
        descriptionLanguage: '' as string,
        customInstructions: '' as string
      }
    },
    nodeExtractConfig: {
      enabled: false,
      text: '',
      tags: [] as string[],
      nodes: [] as Array<{
        name: string
        attributes: string[]
      }>,
      relations: [] as Array<{
        node1: string
        node2: string
        type: string
      }>,
      customInstructions: ''
    },
    questionGenerationConfig: {
      modelId: '',
      enabled: true,
      questionCount: 3,
      customInstructions: ''
    },
    autoTagConfig: {
      enabled: false,
      modelId: '',
      maxTags: 3,
      skipIfTagged: true
    },
    profileConfig: {
      enabled: false,
      modelId: '',
      customInstructions: ''
    },
    wikiConfig: {
      autoGenerate: true,
      synthesisModelId: '',
      maxPagesPerIngest: 0,
      extractionGranularity: 'standard' as 'focused' | 'standard' | 'exhaustive',
      contentInstructions: '',
      extractionInstructions: '',
    },
    indexingStrategy: {
      vectorEnabled: true,
      keywordEnabled: true,
      wikiEnabled: false,
      graphEnabled: false,
    },
    // Vector-store binding. Empty string means "use the env-configured
    // store"; create mode defaults to that, edit mode loads the
    // existing binding from the KB response below.
    vectorStoreId: '' as string,
    vectorStoreInfo: {
      source: undefined as string | undefined,
      name: undefined as string | undefined,
      engineType: undefined as string | undefined,
      status: undefined as string | undefined,
    },
  }
}

// 加载所有模型
const loadAllModels = async (force = false) => {
  try {
    await chatResources.ensureModels(force)
    allModels.value = chatResources.allModels || []
  } catch (error) {
    console.error('Failed to load model list:', error)
    MessagePlugin.error(t('knowledgeEditor.messages.loadModelsFailed'))
    allModels.value = []
  }
}

let kbEditorLoadGeneration = 0

const isCurrentKBLoad = (generation: number, kbId: string) => (
  generation === kbEditorLoadGeneration
  && props.visible
  && activeKbId.value === kbId
)

// 加载知识库数据（编辑模式）
const loadKBData = async (
  kbIdOverride?: string,
  generation = kbEditorLoadGeneration,
) => {
  const kbId = kbIdOverride ?? activeKbId.value
  if (editorMode.value !== 'edit' || !kbId) return
  
  loading.value = true
  try {
    const [kbInfo, filesResult] = await Promise.all([
      getKnowledgeBaseById(kbId),
      listKnowledgeFiles(kbId, { page: 1, page_size: 1 })
    ])

    if (!isCurrentKBLoad(generation, kbId)) return
    
    if (!kbInfo || !kbInfo.data) {
      throw new Error(t('knowledgeEditor.messages.notFound'))
    }

    const kb = kbInfo.data
    hasFiles.value = (filesResult as any)?.total > 0
    generatedProfile.value = (kb as any).generated_profile || null
    kbCreatorId.value = (kb as any).creator_id || ''
    kbTenantId.value = Number((kb as any).tenant_id || 0)

    // 设置表单数据
    const kbType = (kb.type as 'document' | 'faq') || 'document'
    formData.value = {
      type: kbType,
      name: kb.name || '',
      description: kb.description || '',
      faqConfig: {
        indexMode: kb.faq_config?.index_mode || 'question_only',
        questionIndexMode: kb.faq_config?.question_index_mode || 'separate'
      },
      modelConfig: {
        llmModelId: kb.summary_model_id || '',
        embeddingModelId: kb.embedding_model_id || '',
        wikiSynthesisModelId: kb.wiki_config?.synthesis_model_id || ''
      },
      chunkingConfig: {
        chunkSize: kb.chunking_config?.chunk_size || 512,
        // Fallback only used when the loaded KB has no chunk_overlap stored.
        // Aligned with chunker.DefaultChunkOverlap on the backend.
        chunkOverlap: kb.chunking_config?.chunk_overlap ?? 80,
        separators: kb.chunking_config?.separators || ['\n\n', '\n', '。', '！', '？', ';', '；'],
        parserEngineRules: kb.chunking_config?.parser_engine_rules || undefined,
        enableParentChild: kb.chunking_config?.enable_parent_child || false,
        parentChunkSize: kb.chunking_config?.parent_chunk_size || 4096,
        childChunkSize: kb.chunking_config?.child_chunk_size || 384,
        // Existing KBs without strategy field render as empty (= legacy behavior).
        // The user has to actively pick a value to opt in to the new tiers.
        strategy: kb.chunking_config?.strategy || '',
        tokenLimit: kb.chunking_config?.token_limit || 0,
        languages: kb.chunking_config?.languages || [],
        tableMetadataInstructions: kb.chunking_config?.table_metadata_instructions || ''
      },
      storageBackendId: (kb.storage_backend_id || '') as string,
      storageProvider: (kb.storage_provider_config?.provider || kb.storage_config?.provider || 'local') as string,
      multimodalConfig: {
        enabled: !!kb.vlm_config?.enabled,
        vllmModelId: kb.vlm_config?.model_id || '',
        descriptionLanguage: kb.vlm_config?.description_language || '',
        customInstructions: kb.vlm_config?.custom_instructions || ''
      },
      // 旧库迁移：本选择器出现之前保存的知识库没有 image_pipeline，按后端
      // ResolveImagePipelineID 的同一规则落到具体方案——观察开关开着就是
      // smartocr，其余（包括根本没有 image_processing_config 的老库）落到
      // default。存过的 id 还可能是更名前的 caption_ocr / ob_cap_ocr，
      // 归一化规则在 resolveKbImagePipeline 里，与上传/重新解析弹窗共用。
      imagePipeline: resolveKbImagePipeline(kb),
      // 旧观察开关与选中的方案保持同一个意思：只有智能模式把它点亮。
      imageAttrsEnabled: resolveKbImagePipeline(kb) === IMAGE_PIPELINE_SMARTOCR,
      imageVectorEnabled:
        !!(kb as Record<string, any>).image_processing_config?.image_vector_enabled,
      imageActions: mergeImageActions(
        (kb as Record<string, any>).image_processing_config?.image_actions,
      ),
      // 方案的设置原样带过来：面板读槽位，运行时也读槽位，两侧看的是同一份。
      // 槽位里没有的字段由面板按声明取默认值——和运行时一致。
      imagePipelineParams:
        ((kb as Record<string, any>).image_processing_config?.image_pipeline_params as Record<
          string,
          unknown
        >) ?? {},
      imageProcessingConfigSnapshot:
        (kb as Record<string, any>).image_processing_config || null,
      asrConfig: {
        enabled: !!kb.asr_config?.enabled,
        modelId: kb.asr_config?.model_id || '',
        language: kb.asr_config?.language || ''
      },
      videoConfig: {
        // Absent on knowledge bases saved before the switch existed; the
        // backend default is off, so mirror it instead of inventing an opt-in.
        enabled: !!kb.video_config?.enabled,
        // An old row decodes to an empty mode; the server treats that as
        // audio_only, and so does the dropdown.
        mode: normalizeVideoMode(kb.video_config?.mode),
        // Empty means "no video ASR model": the backend no longer borrows the
        // audio section's model, so the warning shows until one is chosen.
        modelId: kb.video_config?.model_id || '',
        // Empty means auto-detection; the hint never comes from asr_config.
        language: kb.video_config?.language || '',
        // The direct mode's own model and extra requirements. Empty means the
        // mode has no video model, and the pipeline then archives instead of
        // borrowing the ASR or frame model.
        videoModelId: kb.video_config?.video_model_id || '',
        // Rows saved before the transport existed decode to empty, which the
        // backend reads as auto; show the same value instead of an empty select.
        directInput: normalizeVideoDirectInput(kb.video_config?.direct_input),
        directPrompt: kb.video_config?.direct_prompt || '',
        // Rows saved before the knobs existed decode to 0; show the effective
        // defaults instead of an empty input, and keep 0 as "auto interval".
        maxFrames: kb.video_config?.max_frames || 12,
        frameIntervalSeconds: kb.video_config?.frame_interval_seconds ?? 0,
        // The video's own frame-description settings. Both fields are read
        // regardless of the stored enabled flag: the mode decides whether
        // frames are described, and the model id is what the page shows.
        vlm: {
          modelId: kb.video_config?.vlm_config?.model_id || '',
          descriptionLanguage: kb.video_config?.vlm_config?.description_language || '',
          customInstructions: kb.video_config?.vlm_config?.custom_instructions || ''
        }
      },
      nodeExtractConfig: {
        enabled: kb.extract_config?.enabled || false,
        text: kb.extract_config?.text || '',
        tags: kb.extract_config?.tags || [],
        nodes: (kb.extract_config?.nodes || []).map((node: any) => ({
          name: node.name,
          attributes: node.attributes || []
        })),
        relations: kb.extract_config?.relations || [],
        customInstructions: kb.extract_config?.custom_instructions || ''
      },
      questionGenerationConfig: {
        modelId: kb.question_generation_config?.model_id || '',
        enabled: kb.question_generation_config?.enabled || false,
        questionCount: kb.question_generation_config?.question_count || 3,
        customInstructions: kb.question_generation_config?.custom_instructions || ''
      },
      autoTagConfig: {
        enabled: kb.auto_tag_config?.enabled || false,
        modelId: kb.auto_tag_config?.model_id || '',
        maxTags: kb.auto_tag_config?.max_tags || 3,
        // Absent on knowledge bases saved before the toggle existed; the
        // backend treats that as "skip", so mirror it here.
        skipIfTagged: kb.auto_tag_config?.skip_if_tagged ?? true
      },
      profileConfig: {
        enabled: kb.profile_config?.enabled || false,
        modelId: kb.profile_config?.model_id || '',
        customInstructions: kb.profile_config?.custom_instructions || ''
      },
      wikiConfig: {
        autoGenerate: kb.wiki_config?.auto_generate ?? true,
        synthesisModelId: kb.wiki_config?.synthesis_model_id || '',
        maxPagesPerIngest: kb.wiki_config?.max_pages_per_ingest || 0,
        extractionGranularity: (
          kb.wiki_config?.extraction_granularity === 'focused' ||
          kb.wiki_config?.extraction_granularity === 'exhaustive'
            ? kb.wiki_config.extraction_granularity
            : 'standard'
        ) as 'focused' | 'standard' | 'exhaustive',
        contentInstructions: kb.wiki_config?.content_instructions || '',
        extractionInstructions: kb.wiki_config?.extraction_instructions || '',
      },
      indexingStrategy: {
        vectorEnabled: kb.indexing_strategy?.vector_enabled ?? true,
        keywordEnabled: kb.indexing_strategy?.keyword_enabled ?? true,
        wikiEnabled: kb.indexing_strategy?.wiki_enabled ?? false,
        graphEnabled: kb.indexing_strategy?.graph_enabled ?? false,
      },
      // Vector-store binding. vectorStoreId is editor-only state; it
      // is only included in the create request, never the update
      // request, because the binding is immutable after creation.
      // vectorStoreInfo carries the read-only display fields that the
      // edit view renders below; they come straight from the KB
      // response.
      vectorStoreId: '',
      vectorStoreInfo: {
        source: kb.vector_store_source,
        name: kb.vector_store_name,
        engineType: kb.vector_store_engine_type,
        status: kb.vector_store_status,
      },
    }
    // 拉取后端属性注册表，驱动属性面板的动态渲染（编辑模式有 kbId）。
    loadImageAttrSchema(kbId)
    initialStorageProvider.value = formData.value.storageProvider
    initialIndexingStrategy.value = { ...formData.value.indexingStrategy }
  } catch (error) {
    if (!isCurrentKBLoad(generation, kbId)) return
    console.error('Failed to load knowledge base data:', error)
    MessagePlugin.error(t('knowledgeEditor.messages.loadDataFailed'))
    handleClose()
  } finally {
    if (isCurrentKBLoad(generation, kbId)) {
      loading.value = false
      modalShell.markClean()
    }
  }
}

// 处理配置更新
const handleModelConfigUpdate = (config: any) => {
  if (formData.value) {
    formData.value.modelConfig = { ...config }
  }
}

// 粒度选择器：从 formData.wikiConfig 读出并规范化，未知值回退到 'standard'，
// 与后端 WikiExtractionGranularity.Normalize() 的契约保持一致。
const resolvedGranularity = computed<'focused' | 'standard' | 'exhaustive'>(() => {
  const g = formData.value?.wikiConfig?.extractionGranularity
  if (g === 'focused' || g === 'standard' || g === 'exhaustive') {
    return g
  }
  return 'standard'
})

const granularityHint = computed<string>(() => {
  switch (resolvedGranularity.value) {
    case 'focused':
      return t('knowledgeEditor.wiki.granularityFocusedHint')
    case 'exhaustive':
      return t('knowledgeEditor.wiki.granularityExhaustiveHint')
    default:
      return t('knowledgeEditor.wiki.granularityStandardHint')
  }
})

const handleGranularityChange = (value: string | number | boolean) => {
  if (!formData.value) return
  const next: 'focused' | 'standard' | 'exhaustive' =
    value === 'focused' || value === 'exhaustive'
      ? (value as 'focused' | 'exhaustive')
      : 'standard'
  formData.value.wikiConfig = {
    ...formData.value.wikiConfig,
    extractionGranularity: next,
  }
}

const isIndexingLocked = computed(() => editorMode.value === 'edit' && hasFiles.value)

const toggleVectorIndexing = () => {
  if (!formData.value) return
  if (isIndexingLocked.value) return
  const next = !formData.value.indexingStrategy.vectorEnabled
  formData.value.indexingStrategy.vectorEnabled = next
  formData.value.indexingStrategy.keywordEnabled = next
}

const toggleWikiIndexing = () => {
  if (!formData.value) return
  if (isIndexingLocked.value) return
  formData.value.indexingStrategy.wikiEnabled = !formData.value.indexingStrategy.wikiEnabled
}

const handleChunkingConfigUpdate = (config: any) => {
  if (formData.value) {
    formData.value.chunkingConfig = { ...config }
    // 用户已经手动触达分块设置，后续索引策略切换不再覆盖这些值
    chunkingDirty.value = true
  }
}

// 判断当前是否为「仅 Wiki 索引」：只开了 Wiki，关了向量/关键词检索
const isWikiOnlyStrategy = computed(() => {
  const s = formData.value?.indexingStrategy
  if (!s) return false
  return !!s.wikiEnabled && !s.vectorEnabled && !s.keywordEnabled
})

// 仅在创建模式、用户未改过分块设置时，随索引策略自动应用/撤销 Wiki-only 预设。
// 编辑模式严格保持后端已有配置不变，避免误改。
watch(isWikiOnlyStrategy, (wikiOnly) => {
  if (editorMode.value !== 'create') return
  if (!formData.value) return
  if (chunkingDirty.value) return
  const preset = wikiOnly ? WIKI_ONLY_CHUNKING_PRESET : DEFAULT_CHUNKING_PRESET
  formData.value.chunkingConfig = {
    ...formData.value.chunkingConfig,
    ...preset,
  }
})

const handleParserEngineRulesUpdate = (rules: any[]) => {
  if (formData.value) {
    formData.value.chunkingConfig.parserEngineRules = rules?.length ? rules : undefined
  }
}

const handleMultimodalToggle = () => {
  if (formData.value && !formData.value.multimodalConfig.enabled) {
    formData.value.multimodalConfig.vllmModelId = ''
  }
}

/**
 * 知识库存量配置到方案 id 的解析规则已抽到 utils/imageProcessingConfig
 * （与后端 ResolveImagePipelineID 一致），供本弹窗与上传/重解析弹窗共用。
 */

/**
 * 方案私有参数按槽位存放，切换方案不清理：每个方案读自己的键，切走再切回
 * 正好找回上次在这里选的设置。这里只负责让旧的观察开关跟上选择——只有观察
 * 属性流水线把它点亮，这样无论从哪个控件看，知识库读到的是同一个意思，下方
 * 的属性面板也跟随这个开关显隐。
 */
const onPipelineChange = (value: string) => {
  if (!formData.value) return
  formData.value.imagePipeline = value
  formData.value.imageAttrsEnabled = value === IMAGE_PIPELINE_SMARTOCR
}

// 面板报上来的「选中的方案一个动作都没开」。只在多模态开启时阻止保存。
const imagePipelineInvalid = ref(false)
const onPipelineInvalidChange = (value: boolean) => {
  imagePipelineInvalid.value = value
}

const handleMultimodalVLLMChange = (modelId: string) => {
  if (formData.value) {
    formData.value.multimodalConfig.vllmModelId = modelId
  }
}

const handleAddVLLMModel = () => {
  uiStore.openSettings('models', 'vllm')
}

const handleAddASRModel = () => {
  uiStore.openSettings('models', 'asr')
}

const handleAddVideoModel = () => {
  uiStore.openSettings('models', 'video')
}

const handleAddWikiModel = () => {
  uiStore.openSettings('models', 'knowledgeqa')
}

const handleStorageProviderUpdate = (value: string) => {
  if (formData.value) {
    formData.value.storageProvider = editorMode.value === 'create'
      ? editorResources.resolveUsableStorageProvider(value || tenantDefaultStorageProvider.value)
      : (value || tenantDefaultStorageProvider.value || 'local')
  }
}

const handleStorageBackendUpdate = (value: string) => {
  if (formData.value) {
    formData.value.storageBackendId = value
  }
}

async function loadTenantDefaultStorageProvider(force = false) {
  try {
    await editorResources.ensureStorageEngine(force)
    tenantDefaultStorageProvider.value = editorResources.resolveUsableStorageProvider(
      editorResources.storageConfig?.default_provider,
    )
  } catch {
    tenantDefaultStorageProvider.value = editorResources.resolveUsableStorageProvider()
  }
}

/** Resolved storage provider for create payload (never silently default to local before tenant config loads). */
function resolvedStorageProvider(): string {
  const explicit = formData.value?.storageProvider?.trim()
  if (editorMode.value === 'create') {
    return editorResources.resolveUsableStorageProvider(explicit || tenantDefaultStorageProvider.value)
  }
  if (explicit) return explicit
  return tenantDefaultStorageProvider.value || 'local'
}

const handleVectorStoreIdUpdate = (id: string) => {
  if (formData.value) {
    // Empty string here means "use system default" (env-store fallback).
    // The create-payload assembly below converts this back to `omit` so
    // the backend stores NULL — keeping the wire shape identical to
    // pre-Phase-2 clients.
    formData.value.vectorStoreId = id || ''
  }
}

const handleQuestionGenerationUpdate = (config: any) => {
  if (formData.value) {
    formData.value.questionGenerationConfig = { ...config }
  }
}

// Regenerate the AI description now (synchronous: one aggregation + one
// small model call). The result replaces the card but never the manual
// description; "adopt" copies the gist over explicitly.
const handleGenerateProfile = async () => {
  const kbId = activeKbId.value
  if (!kbId || generatingProfile.value) return
  generatingProfile.value = true
  try {
    const result: any = await generateKnowledgeBaseProfile(kbId)
    if (!result?.success) {
      throw new Error(result?.message || t('knowledgeEditor.basic.profile.generateFailed'))
    }
    generatedProfile.value = result.data || null
    MessagePlugin.success(t('knowledgeEditor.basic.profile.generated'))
  } catch (error: any) {
    console.error('Generate knowledge base profile failed:', error)
    MessagePlugin.error(error?.message || t('knowledgeEditor.basic.profile.generateFailed'))
  } finally {
    generatingProfile.value = false
  }
}

const handleAdoptProfileGist = () => {
  const gist = generatedProfile.value?.gist
  if (!gist || !formData.value) return
  formData.value.description = gist.slice(0, 200)
  MessagePlugin.success(t('knowledgeEditor.basic.profile.adopted'))
}

const handleNodeExtractUpdate = (config: any) => {
  if (formData.value) {
    formData.value.nodeExtractConfig = { ...config }
  }
}

// 验证表单
const validateForm = (): boolean => {
  if (!formData.value) return false

  // 验证基本信息
  if (!formData.value.name || !formData.value.name.trim()) {
    MessagePlugin.warning(t('knowledgeEditor.messages.nameRequired'))
    currentSection.value = 'basic'
    return false
  }

  // 验证索引策略 — 文档类型至少需要开启一种
  if (formData.value.type !== 'faq') {
    const s = formData.value.indexingStrategy
    if (s && !s.vectorEnabled && !s.keywordEnabled && !s.wikiEnabled && !s.graphEnabled) {
      MessagePlugin.warning(t('knowledgeEditor.indexing.atLeastOne'))
      currentSection.value = 'basic'
      return false
    }
  }

  // 验证模型配置 - embedding 模型仅在检索索引启用时必须
  const needsEmbedding = formData.value.indexingStrategy?.vectorEnabled || formData.value.indexingStrategy?.keywordEnabled
  if (needsEmbedding && !formData.value.modelConfig.embeddingModelId) {
    MessagePlugin.warning(t('knowledgeEditor.indexing.embeddingRequired'))
    currentSection.value = 'models'
    return false
  }

  if (!formData.value.modelConfig.llmModelId) {
    MessagePlugin.warning(t('knowledgeEditor.messages.summaryRequired'))
    currentSection.value = 'models'
    return false
  }

  // 验证多模态配置（如果启用）
  if (formData.value.multimodalConfig.enabled && !formData.value.multimodalConfig.vllmModelId) {
    MessagePlugin.warning(t('knowledgeEditor.messages.multimodalInvalid'))
    currentSection.value = 'multimodal'
    return false
  }

  // 选中的解析方案违反了它自己的规则（如传统方案两个动作开关都关）：跑起来
  // 什么都不会做，属于配置错误而不是合法选择。提示文案与面板底部那几行同源，
  // 因此规则加得多、提示也就跟着变，这里不必跟着改。
  if (formData.value.multimodalConfig.enabled && imagePipelineInvalid.value) {
    MessagePlugin.warning(t('imagePipeline.errors.noActionEnabled'))
    currentSection.value = 'multimodal'
    return false
  }

  if (formData.value.type === 'faq' && !formData.value.faqConfig?.indexMode) {
    MessagePlugin.warning(t('knowledgeEditor.messages.indexModeRequired'))
    currentSection.value = 'faq'
    return false
  }

  return true
}

// 构建提交数据
const buildSubmitData = () => {
  if (!formData.value) return null

  const data: any = {
    name: formData.value.name,
    description: formData.value.description,
    type: formData.value.type,
    chunking_config: {
      chunk_size: formData.value.chunkingConfig.chunkSize,
      chunk_overlap: formData.value.chunkingConfig.chunkOverlap,
      separators: formData.value.chunkingConfig.separators,
      enable_parent_child: formData.value.chunkingConfig.enableParentChild,
      parent_chunk_size: formData.value.chunkingConfig.parentChunkSize,
      child_chunk_size: formData.value.chunkingConfig.childChunkSize,
      // Adaptive chunking fields are always sent (empty/zero values
      // included) so the user can clear them — backend uses pointer DTOs
      // to distinguish "not in payload" from "explicitly empty".
      strategy: formData.value.chunkingConfig.strategy ?? '',
      token_limit: formData.value.chunkingConfig.tokenLimit ?? 0,
      languages: formData.value.chunkingConfig.languages ?? [],
      table_metadata_instructions: formData.value.chunkingConfig.tableMetadataInstructions || '',
      ...(formData.value.chunkingConfig.parserEngineRules?.length
        ? { parser_engine_rules: formData.value.chunkingConfig.parserEngineRules }
        : {})
    },
    embedding_model_id: formData.value.modelConfig.embeddingModelId,
    summary_model_id: formData.value.modelConfig.llmModelId
  }

  // Vector-store binding. Only attach the field when the user actively
  // selected a non-default store. The server treats an empty string as
  // NULL, but keeping the field absent on the wire matches what a
  // client that doesn't know about this binding would send — which
  // makes A/B response diffs easier to read.
  if (formData.value.vectorStoreId) {
    data.vector_store_id = formData.value.vectorStoreId
  }

  // 添加多模态配置
  data.vlm_config = {
    enabled: formData.value.multimodalConfig.enabled,
    model_id: formData.value.multimodalConfig.enabled
      ? (formData.value.multimodalConfig.vllmModelId || '')
      : '',
    description_language: formData.value.multimodalConfig.descriptionLanguage || '',
    custom_instructions: formData.value.multimodalConfig.customInstructions || ''
  }

  // 图片属性观察配置：后端是整体替换语义（payload 不带该字段 = 保持不变）。
  // 面板编辑的是所选方案的槽位参数；属性表只装触发条件，未观察到怎么办是方案
  // 自己的设置（ocr_on_unobserved），随槽位一同回传。快照里用 API 自定义过的
  // on 原样保留，没有自定义时才取注册表默认值。合并规则见
  // buildImageProcessingConfig。
  {
    const built = buildImageProcessingConfig(formData.value.imageProcessingConfigSnapshot, {
      imageAttrsEnabled: formData.value.imageAttrsEnabled,
      imageVectorEnabled: formData.value.imageVectorEnabled,
      defaultOn: displaySchema.value.default_actions.ocr.on,
      // 多模态开关决定是否处理图片：关闭时不写流水线字段（buildImageProcessingConfig
      // 对空 pipelineId 的处理是删掉这两个字段），配置里只留下观察开关的语义。
      pipelineId: formData.value.multimodalConfig.enabled ? formData.value.imagePipeline : '',
      pipelineParams: formData.value.imagePipelineParams,
    })
    if (built) {
      data.image_processing_config = built
    }
  }

  // 添加ASR语音识别配置
  data.asr_config = {
    enabled: formData.value.asrConfig?.enabled || false,
    model_id: formData.value.asrConfig?.enabled
      ? (formData.value.asrConfig?.modelId || '')
      : '',
    language: formData.value.asrConfig?.language || ''
  }

  // 视频解析配置。mode 与 language 永远显式发送（清空语言也要生效）；
  // model_id 为空就是没配视频 ASR，后端不会回退到「音频处理」。
  // max_frames / frame_interval_seconds 是抽帧策略，后端会再夹取一次范围。
  // vlm_config 是视频自己的画面描述配置：enabled 只表达「这一节有没有选视觉
  // 模型」，真正决定要不要描述画面的是 mode；留空即清空，绝不继承「图像处理」。
  const videoVLM = formData.value.videoConfig?.vlm
  const videoVLMModelId = videoVLM?.modelId?.trim() || ''
  data.video_config = {
    enabled: formData.value.videoConfig?.enabled || false,
    mode: formData.value.videoConfig?.mode || 'audio_only',
    model_id: formData.value.videoConfig?.modelId || '',
    // 语言永远是字符串：空字符串表示自动检测，清空下拉后也发送 ''。
    language: normalizeVideoLanguage(formData.value.videoConfig?.language),
    // 直读的视频模型、传输方式与追加要求：留空即清空，绝不借用 ASR / VLM 的模型。
    video_model_id: formData.value.videoConfig?.videoModelId || '',
    // 传输方式总是显式发送：老行（字段缺省）保存后按 auto 落库，未知值由后端归一。
    direct_input: normalizeVideoDirectInput(formData.value.videoConfig?.directInput),
    direct_prompt: formData.value.videoConfig?.directPrompt || '',
    max_frames: formData.value.videoConfig?.maxFrames || 12,
    frame_interval_seconds: formData.value.videoConfig?.frameIntervalSeconds ?? 0,
    vlm_config: {
      enabled: !!videoVLMModelId,
      model_id: videoVLMModelId,
      description_language: videoVLM?.descriptionLanguage || '',
      custom_instructions: videoVLM?.customInstructions || ''
    }
  }

  // storage_backend_id is authoritative. Keep provider projection for old clients
  // and for rolling upgrades where a node has not picked up the new schema yet.
  if (formData.value.storageBackendId) {
    data.storage_backend_id = formData.value.storageBackendId
  }
  const storageProvider = resolvedStorageProvider()
  data.storage_provider_config = {
    provider: storageProvider
  }
  data.storage_config = {
    provider: storageProvider
  }

  // 添加知识图谱配置 — now synced via indexingStrategy.graphEnabled
  // extract_config is sent below along with indexing_strategy

  // 添加问题生成配置
  if (formData.value.questionGenerationConfig?.enabled) {
    data.question_generation_config = {
      model_id: formData.value.questionGenerationConfig?.modelId || '',
      enabled: true,
      question_count: formData.value.questionGenerationConfig.questionCount || 3,
      custom_instructions: formData.value.questionGenerationConfig.customInstructions || ''
    }
  } else {
    data.question_generation_config = {
      model_id: formData.value.questionGenerationConfig?.modelId || '',
      enabled: false,
      question_count: 3,
      custom_instructions: formData.value.questionGenerationConfig?.customInstructions || ''
    }
  }

  data.auto_tag_config = {
    enabled: formData.value.autoTagConfig?.enabled || false,
    model_id: formData.value.autoTagConfig?.modelId || '',
    max_tags: formData.value.autoTagConfig?.maxTags || 3,
    skip_if_tagged: formData.value.autoTagConfig?.skipIfTagged ?? true
  }

  data.profile_config = {
    enabled: formData.value.profileConfig?.enabled || false,
    model_id: formData.value.profileConfig?.modelId || '',
    custom_instructions: formData.value.profileConfig?.customInstructions || ''
  }

  if (formData.value.type === 'faq') {
    data.faq_config = {
      index_mode: formData.value.faqConfig?.indexMode || 'question_only',
      question_index_mode: formData.value.faqConfig?.questionIndexMode || 'separate'
    }
  }

  // Wiki enablement is carried solely by indexing_strategy.wiki_enabled.
  // wiki_config only holds wiki-specific tunables.
  if (formData.value.type !== 'faq') {
    data.wiki_config = {
      auto_generate: formData.value.wikiConfig?.autoGenerate ?? true,
      synthesis_model_id: formData.value.modelConfig?.wikiSynthesisModelId || '',
      max_pages_per_ingest: formData.value.wikiConfig?.maxPagesPerIngest || 0,
      extraction_granularity: formData.value.wikiConfig?.extractionGranularity || 'standard',
      content_instructions: formData.value.wikiConfig?.contentInstructions || '',
      extraction_instructions: formData.value.wikiConfig?.extractionInstructions || '',
    }
  }

  // Send indexing strategy
  if (formData.value.type !== 'faq') {
    data.indexing_strategy = {
      vector_enabled: formData.value.indexingStrategy?.vectorEnabled ?? true,
      keyword_enabled: formData.value.indexingStrategy?.keywordEnabled ?? true,
      wiki_enabled: formData.value.indexingStrategy?.wikiEnabled ?? false,
      graph_enabled: formData.value.indexingStrategy?.graphEnabled ?? false,
    }
  }

  // Always persist extract_config so the toggle state from GraphSettings is saved,
  // regardless of whether the graph indexing strategy is currently enabled.
  if (formData.value.nodeExtractConfig) {
    data.extract_config = {
      enabled: !!formData.value.nodeExtractConfig.enabled,
      text: formData.value.nodeExtractConfig.text || '',
      tags: formData.value.nodeExtractConfig.tags || [],
      nodes: formData.value.nodeExtractConfig.nodes || [],
      relations: formData.value.nodeExtractConfig.relations || [],
      custom_instructions: formData.value.nodeExtractConfig.customInstructions || ''
    }
  }

  return data
}

// 提交表单
const handleSubmit = async () => {
  if (!validateForm()) {
    return
  }

  // 编辑模式下，若已有文件且存储引擎发生了变化，弹窗确认
  if (
    editorMode.value === 'edit' &&
    hasFiles.value &&
    formData.value &&
    initialStorageProvider.value &&
    formData.value.storageProvider !== initialStorageProvider.value
  ) {
    const dialog = DialogPlugin.confirm({
      header: t('common.confirm'),
      body: t('knowledgeEditor.messages.storageChangeConfirm'),
      confirmBtn: t('common.confirm'),
      cancelBtn: t('common.cancel'),
      onConfirm: () => {
        dialog.destroy()
        doSubmit()
      },
      onCancel: () => {
        dialog.destroy()
      },
    })
    return
  }

  doSubmit()
}

const doSubmit = async () => {
  saving.value = true
  try {
    const data = buildSubmitData()
    if (!data) {
      throw new Error(t('knowledgeEditor.messages.buildDataFailed'))
    }

    if (editorMode.value === 'create') {
      // 创建模式：一次性创建知识库及所有配置
      const result: any = await createKnowledgeBase(data)
      if (!result.success || !result.data?.id) {
        throw new Error(result.message || t('knowledgeEditor.messages.createFailed'))
      }
      const createdKbId = result.data.id as string
      savedKbId.value = createdKbId
      currentSection.value = 'basic'
      await loadKBData(createdKbId)
      MessagePlugin.success(t('knowledgeEditor.messages.createSuccess'))
      markContextualGuideDone('kbCreate')
      emit('success', createdKbId)
    } else {
      // 编辑模式：分别更新基本信息和配置
      const kbId = activeKbId.value
      if (!kbId) {
        throw new Error(t('knowledgeEditor.messages.missingId'))
      }

      // 1. 更新基本信息（名称、描述）和 FAQ/Wiki 配置
      const updateConfig: any = {}
      if (formData.value.type === 'faq' && formData.value.faqConfig) {
        updateConfig.faq_config = {
          index_mode: formData.value.faqConfig.indexMode || 'question_only',
          question_index_mode: formData.value.faqConfig.questionIndexMode || 'separate'
        }
      }
      if (formData.value.wikiConfig && formData.value.type !== 'faq') {
        updateConfig.wiki_config = {
          auto_generate: formData.value.wikiConfig.autoGenerate ?? true,
          synthesis_model_id: formData.value.modelConfig?.wikiSynthesisModelId || '',
          max_pages_per_ingest: formData.value.wikiConfig.maxPagesPerIngest || 0,
          extraction_granularity: formData.value.wikiConfig.extractionGranularity || 'standard',
          content_instructions: formData.value.wikiConfig.contentInstructions || '',
          extraction_instructions: formData.value.wikiConfig.extractionInstructions || '',
        }
      }
      if (formData.value.type !== 'faq') {
        updateConfig.auto_tag_config = data.auto_tag_config
        updateConfig.profile_config = data.profile_config
        updateConfig.indexing_strategy = {
          vector_enabled: formData.value.indexingStrategy?.vectorEnabled ?? true,
          keyword_enabled: formData.value.indexingStrategy?.keywordEnabled ?? true,
          wiki_enabled: formData.value.indexingStrategy?.wikiEnabled ?? false,
          graph_enabled: formData.value.indexingStrategy?.graphEnabled ?? false,
        }
      }
      // 图片分类配置：buildSubmitData 只在与快照有差异时才产出该字段，带上即
      // 整体替换（后端语义：字段缺失 = 保持不变）。编辑模式此前漏带，导致 KB
      // 编辑器里对图片分类的修改被静默丢弃（新建时能存、之后再改无效）。
      if (data.image_processing_config) {
        updateConfig.image_processing_config = data.image_processing_config
      }
      await updateKnowledgeBase(kbId, {
        name: data.name,
        description: data.description,
        config: updateConfig
      })

      // 2. 更新完整配置（模型、分块、多模态、存储引擎、知识图谱等）
      const config: KBModelConfigRequest = {
        llmModelId: data.summary_model_id,
        embeddingModelId: data.embedding_model_id,
        vlm_config: data.vlm_config,
        asr_config: data.asr_config,
        video_config: data.video_config,
        documentSplitting: {
          chunkSize: data.chunking_config.chunk_size,
          chunkOverlap: data.chunking_config.chunk_overlap,
          separators: data.chunking_config.separators,
          parserEngineRules: data.chunking_config.parser_engine_rules || undefined,
          enableParentChild: data.chunking_config.enable_parent_child || false,
          parentChunkSize: data.chunking_config.parent_chunk_size || 4096,
          childChunkSize: data.chunking_config.child_chunk_size || 384,
          // Always send strategy / tokenLimit / languages — backend treats
          // empty/0/[] as a valid clear, so we must include them in the
          // payload to let users reset back to defaults.
          strategy: formData.value?.chunkingConfig.strategy ?? '',
          tokenLimit: formData.value?.chunkingConfig.tokenLimit ?? 0,
          languages: formData.value?.chunkingConfig.languages ?? [],
          tableMetadataInstructions: formData.value?.chunkingConfig.tableMetadataInstructions ?? ''
        },
        multimodal: {
          enabled: !!data.vlm_config?.enabled
        },
        storageBackendId: formData.value?.storageBackendId || '',
        storageProvider: data.storage_provider_config?.provider || data.storage_config?.provider || 'local',
        nodeExtract: {
          enabled: data.extract_config?.enabled || false,
          text: data.extract_config?.text || '',
          tags: data.extract_config?.tags || [],
          nodes: data.extract_config?.nodes || [],
          relations: data.extract_config?.relations || [],
          customInstructions: data.extract_config?.custom_instructions || ''
        },
        questionGeneration: {
          modelId: data.question_generation_config?.model_id || '',
          enabled: data.question_generation_config?.enabled || false,
          questionCount: data.question_generation_config?.question_count || 3,
          customInstructions: data.question_generation_config?.custom_instructions || ''
        }
      }

      await updateKBConfig(kbId, config)
      MessagePlugin.success(t('knowledgeEditor.messages.updateSuccess'))

      // Check if indexing strategy changed and offer rebuild
      if (hasFiles.value && initialIndexingStrategy.value && formData.value) {
        const curr = formData.value.indexingStrategy
        const prev = initialIndexingStrategy.value
        const strategyChanged = (
          curr.vectorEnabled !== prev.vectorEnabled ||
          curr.keywordEnabled !== prev.keywordEnabled ||
          curr.wikiEnabled !== prev.wikiEnabled ||
          curr.graphEnabled !== prev.graphEnabled
        )
        if (strategyChanged) {
          const dialog = DialogPlugin.confirm({
            header: t('knowledgeEditor.indexing.rebuildConfirmTitle'),
            body: t('knowledgeEditor.indexing.rebuildConfirmBody', { count: '...' }),
            confirmBtn: t('common.confirm'),
            cancelBtn: t('common.cancel'),
            onConfirm: async () => {
              dialog.destroy()
              try {
                const result: any = await rebuildKBIndex(kbId)
                const count = result?.data?.document_count ?? 0
                MessagePlugin.success(t('knowledgeEditor.indexing.rebuildSuccess', { count }))
              } catch (e) {
                console.error('Rebuild index failed:', e)
              }
            },
            onCancel: () => {
              dialog.destroy()
              MessagePlugin.info(t('knowledgeEditor.indexing.rebuildSkip'))
            },
          })
        }
      }

      emit('success', kbId)
      handleClose()
    }
  } catch (error: any) {
    console.error('Knowledge base operation failed:', error)
    // Vector-store-binding error codes from the server. Both indicate
    // the selected store cannot be used: 2200 is "the binding itself
    // is invalid" (e.g. unknown id, foreign tenant), 2201 is "the
    // store is currently unreachable". For either, swap in a localized
    // message and jump the user back to the Vector Store section so
    // they can pick a different store or fall back to the system
    // default.
    const code = error?.response?.data?.error?.code ?? error?.code
    if (code === 2200) {
      MessagePlugin.error(t('knowledgeEditor.errors.vectorStoreBindingInvalid'))
      currentSection.value = 'vectorStore'
    } else if (code === 2201) {
      MessagePlugin.error(t('knowledgeEditor.errors.vectorStoreUnavailable'))
      currentSection.value = 'vectorStore'
    } else {
      MessagePlugin.error(error?.message || t('common.operationFailed'))
    }
  } finally {
    saving.value = false
  }
}

// 重置所有状态
const resetState = () => {
  savedKbId.value = null
  currentSection.value = 'basic'
  formData.value = null
  hasFiles.value = false
  initialStorageProvider.value = ''
  tenantDefaultStorageProvider.value = 'local'
  initialIndexingStrategy.value = null
  saving.value = false
  loading.value = false
  chunkingDirty.value = false
  kbCreatorId.value = ''
  kbTenantId.value = 0
}

// 关闭弹窗
const handleClose = () => {
  emit('update:visible', false)
  setTimeout(() => {
    if (props.visible) return
    resetState()
  }, 300)
}

const modalShell = useModalShell({
  visible: () => props.visible,
  close: handleClose,
  snapshot: () => formData.value,
})

// 监听弹窗打开/关闭
watch(() => props.visible, async (newVal) => {
  const generation = ++kbEditorLoadGeneration
  if (newVal) {
    // 打开弹窗时，先重置状态
    resetState()
    modalShell.markClean()
    loading.value = true
    const targetKbId = props.kbId
    
    // 检查是否有初始 section，如果有则跳转
    if (uiStore.kbEditorInitialSection) {
      currentSection.value = uiStore.kbEditorInitialSection
    }
    
    // 加载模型列表与空间默认存储引擎（创建 KB 时即使用，不依赖是否打开「存储引擎」Tab）
    await Promise.all([loadAllModels(), loadTenantDefaultStorageProvider()])

    if (generation !== kbEditorLoadGeneration || !props.visible) return
    
    // 根据模式加载数据
    if (props.mode === 'edit' && targetKbId) {
      await loadKBData(targetKbId, generation)
    } else {
      // 创建模式：初始化空表单，并预填空间默认存储引擎
      formData.value = initFormData(props.initialType || 'document')
      formData.value.storageProvider = tenantDefaultStorageProvider.value
      hasFiles.value = false
      applyDefaultModelsIfEmpty()
      loading.value = false
      modalShell.markClean()
    }
  } else {
    // 关闭弹窗时，延迟重置状态（等待动画结束）
    setTimeout(() => {
      if (props.visible) return
      resetState()
      currentSection.value = 'basic' // 重置为默认 section
    }, 300)
  }
})

// 监听全局设置弹窗关闭后刷新模型列表
watch(
  () => uiStore.showSettingsModal,
  async (visible, previous) => {
    if (!visible && previous && props.visible) {
      await loadAllModels(true)
    }
  }
)

watch(() => chatResources.allModels, (list) => {
  if (props.visible) {
    allModels.value = list || []
    applyDefaultModelsIfEmpty()
  }
})
</script>

<style scoped lang="less">
// Wiki 生成要求 / 提取重点：按钮与字数计数放在输入框下方一行（左按钮右计数），
// 不再悬浮在框内，避免 .t-textarea__info_wrapper（字数统计条）撑高容器导致按钮压边框。
// 隐藏 TDesign 内置计数条（输入截断限制 maxlength 仍生效），自建 footer 展示计数。
.wiki-instructions-input {
  :deep(.t-textarea__info_wrapper) {
    display: none;
  }

  .wiki-instructions-footer {
    display: flex;
    align-items: center;
    justify-content: space-between;
    min-height: 24px;
    margin-top: 2px;
  }

  .wiki-instructions-counter {
    font-size: var(--app-text-xs);
    line-height: 1;
    color: var(--td-text-color-placeholder);
    user-select: none;
  }
}

// 图片属性面板（可观察属性 / OCR 触发条件 / 观察失败兜底）
// 文案全部来自后端属性注册表（人话名 + 每个取值的含义），前端只做翻译覆盖，
// 因此新增属性无需改这里。铺在所在设置区里、不套独立底色块（与整体风格一致）。
// 第三段（观察属性说明）与上方开关区之间的分割线：段与段之间才画线。
// 属性字典与流水线自己的说明同处一个折叠区，只留间距不画线：分割线只用在
// 段落之间（面板自己画），段内不画。
.image-attr-block {
  margin-top: 16px;
}

// .setting-row 自带下边框，那是给"一排互不相关的设置行"用的。图片流水线面板里
// 的行属于三个分段之一，分段之间才画线（① / ② 由面板内的 .image-pipeline-divider
// 画，② / ③ 由 .image-attr-block 的上边框画），所以段内的行显式去掉下边框 ——
// 否则「识别时开启思考」与「观察失败仍 OCR」之间会多出一条不属于任何分段的线。
.kb-multimodal-settings .setting-row.image-panel-flush {
  border-bottom: none;
}
// 折叠标题：收起时仍能读到这一段是什么、为什么有它。
// 属性字典的小标题。它现在活在面板的「附加说明」折叠区里，自己不再折叠，
// 所以没有指针与展开语义 —— 折叠由面板统一负责。
.image-attr-heading {
  label {
    font-weight: 500;
    color: var(--td-text-color-primary);
  }

  .desc {
    margin: 2px 0 0;
    font-size: var(--app-text-sm);
    line-height: 20px;
    color: var(--td-text-color-secondary);
  }
}
.image-attr-list,
.image-attr-value-list,
.image-attr-condition-list {
  margin: 0;
  padding: 0;
  list-style: none;
}
// 属性之间只留间距，不画线。
.image-attr-row + .image-attr-row {
  margin-top: 12px;
}
.image-attr-head {
  display: flex;
  align-items: baseline;
  gap: 6px;
  flex-wrap: wrap;
}
.image-attr-label {
  font-weight: 600;
  color: var(--td-text-color-primary);
}
// 原始属性名缩小并加括号，便于与处理轨迹里的字段对上，又不干扰阅读
.image-attr-name {
  font-family: ui-monospace, Menlo, Consolas, monospace;
  font-size: var(--app-text-xs);
  color: var(--td-text-color-placeholder);

  &::before {
    content: '(';
  }

  &::after {
    content: ')';
  }
}
.image-attr-desc {
  margin: 2px 0 0;
  font-size: var(--app-text-sm);
  line-height: 20px;
  color: var(--td-text-color-secondary);
}
// 每个取值一行：值（等宽，左列对齐）+ 冒号 + 人话解释
.image-attr-value-list {
  display: grid;
  grid-template-columns: max-content 1fr;
  column-gap: 2px;
  row-gap: 2px;
  margin-top: 6px;
  font-size: var(--app-text-sm);
}
// display: contents 让值与解释分别落进上面两列，取值因此左对齐成列
.image-attr-value {
  display: contents;

  code {
    font-family: ui-monospace, Menlo, Consolas, monospace;
    color: var(--td-text-color-primary);

    // 冒号紧跟取值，不留空隙：none: 没有文字
    &::after {
      content: ':';
    }
  }
}
.image-attr-value-label {
  color: var(--td-text-color-secondary);
}
.image-attr-section {
  margin-top: 14px;
}
// 一条 OCR 条件两行：人话在上，原始 property = value 在下
.image-attr-condition-list {
  margin-top: 6px;
  font-size: var(--app-text-sm);
}
.image-attr-condition + .image-attr-condition {
  margin-top: 6px;
}
.image-attr-condition-label {
  display: block;
  color: var(--td-text-color-primary);
}
.image-attr-condition-raw {
  display: block;
  margin-top: 1px;
  font-family: ui-monospace, Menlo, Consolas, monospace;
  font-size: var(--app-text-xs);
  color: var(--td-text-color-placeholder);
}

// 复用创建知识库的样式
/* 左侧导航：与 AgentEditorModal 对齐 */
.content-wrapper {
  flex: 1;
  overflow-y: auto;
  padding: 24px 32px;
}

.section {
  margin-bottom: 32px;

  &:last-child {
    margin-bottom: 0;
  }
}

.section-content {
  .section-header {
    margin-bottom: 16px;
  }

  .section-title {
    margin: 0 0 6px 0;
    font-family: var(--app-font-family);
    font-size: var(--app-text-3xl);
    font-weight: 600;
    color: var(--td-text-color-primary);
  }

  .section-desc {
    margin: 0;
    font-family: var(--app-font-family);
    font-size: var(--app-text-base);
    color: var(--td-text-color-placeholder);
    line-height: 22px;
  }

  .section-body {
    background: var(--td-bg-color-container);
  }
}

.form-item {
  margin-bottom: 16px;

  &:last-child {
    margin-bottom: 0;
  }
}

.form-label {
  display: block;
  margin-bottom: 8px;
  font-family: var(--app-font-family);
  font-size: var(--app-text-lg);
  font-weight: 500;
  color: var(--td-text-color-primary);

  &.required::after {
    content: '*';
    color: var(--td-error-color);
    margin-left: 4px;
  }
}

.form-tip {
  margin-top: 6px;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-placeholder);
}

.kb-id-field {
  display: flex;
  align-items: center;
  gap: 4px;
  width: 100%;
  max-width: 480px;
  margin-top: 8px;
  padding: 6px 8px 6px 12px;
  background: var(--td-bg-color-secondarycontainer);
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-sm);

  .kb-id-value {
    flex: 1;
    min-width: 0;
    margin: 0;
    padding: 0;
    background: none;
    border: none;
    font-family: var(--app-font-family-mono);
    font-size: var(--app-text-md);
    line-height: 1.5;
    color: var(--td-text-color-primary);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .kb-id-copy {
    flex-shrink: 0;
    color: var(--td-text-color-secondary);

    &:hover {
      color: var(--td-brand-color);
    }
  }
}

.granularity-radio-group {
  margin-top: 4px;
}

.granularity-hint {
  margin-top: 8px;
  line-height: 1.6;
  color: var(--td-text-color-secondary);
  white-space: normal;
  word-break: break-word;
}

.indexing-checks {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(260px, 1fr));
  gap: 12px;
  margin-top: 10px;
}

.indexing-check-item {
  display: flex;
  flex-direction: column;
  gap: 6px;
  padding: 12px 14px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-md);
  background: var(--td-bg-color-container);
  cursor: pointer;
  user-select: none;
  transition: border-color var(--app-motion-base) ease, background var(--app-motion-base) ease;

  &:hover {
    border-color: var(--td-brand-color);
  }

  &.is-checked {
    border-color: var(--td-brand-color);
    background: var(--td-brand-color-light);
  }

  &.is-disabled {
    cursor: not-allowed;
    background: var(--td-bg-color-secondarycontainer);

    &:hover {
      border-color: var(--td-component-stroke);
    }

    &.is-checked {
      border-color: var(--td-brand-color-focus);
      background: var(--td-brand-color-light);
    }

    &:not(.is-checked) {
      opacity: 0.6;
    }
  }

  :deep(.t-checkbox__label) {
    font-weight: 500;
    color: var(--td-text-color-primary);
  }
}

.locked-tip {
  display: flex;
  align-items: flex-start;
  gap: 6px;
  margin: 8px 0 0;
  font-size: var(--app-text-sm);
  line-height: 18px;
  color: var(--td-text-color-secondary);

  .locked-tip-icon {
    flex-shrink: 0;
    margin-top: 2px;
    font-size: var(--app-text-base);
    color: var(--td-text-color-placeholder);
  }
}

// 禁用内部 checkbox 自身的点击事件，统一由卡片处理
.indexing-check-box {
  pointer-events: none;
}

.indexing-check-title {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.indexing-new-badge {
  display: inline-flex;
  align-items: center;
  padding: 0 6px;
  height: 16px;
  border-radius: 3px;
  font-size: var(--app-text-2xs);
  font-weight: 600;
  line-height: 1;
  letter-spacing: 0.4px;
  color: var(--td-brand-color);
  background: var(--td-brand-color-light);
}

.indexing-check-desc {
  margin: 0;
  padding-left: 24px;
  font-size: var(--app-text-sm);
  line-height: 18px;
  color: var(--td-text-color-placeholder);
}

.faq-guide {
  margin-top: 20px;
  padding: 12px 16px;
  border-radius: var(--app-radius-md);
  background: var(--td-bg-color-secondarycontainer);
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-md);
  line-height: 20px;
}

// 过渡动画
// 多模态配置内联样式（与子组件 KBStorageSettings/KBAdvancedSettings 一致）
.kb-multimodal-settings {
  width: 100%;

  .section-header {
    margin-bottom: 20px;

    h2 {
      font-size: var(--app-text-3xl);
      font-weight: 600;
      color: var(--td-text-color-primary);
      margin: 0 0 6px 0;
    }

    .section-description {
      font-size: var(--app-text-base);
      color: var(--td-text-color-secondary);
      margin: 0;
      line-height: 1.5;
    }
  }

  .settings-group {
    display: flex;
    flex-direction: column;
  }

  .setting-row {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    padding: 16px 0;
    border-bottom: 1px solid var(--td-component-stroke);

    &:last-child {
      border-bottom: none;
    }
  }

  // 纵向行（类别 OCR 策略表用）：说明文字占满整行，表格换到下一行
  .setting-row-vertical {
    flex-direction: column;
    align-items: stretch;

    > .setting-info {
      max-width: 100%;
      padding-right: 0;
    }
  }

  .setting-info {
    flex: 1;
    max-width: 65%;
    padding-right: 24px;

    label {
      font-size: var(--app-text-lg);
      font-weight: 500;
      color: var(--td-text-color-primary);
      display: block;
      margin-bottom: 4px;
    }

    .desc {
      font-size: var(--app-text-md);
      color: var(--td-text-color-secondary);
      margin: 0;
      line-height: 1.5;
    }

    .desc-warning {
      margin-top: 4px;
      color: var(--td-warning-color);
    }
  }

  .setting-control {
    flex-shrink: 0;
    min-width: 280px;
    display: flex;
    justify-content: flex-end;
    align-items: center;
  }

  .required {
    color: var(--td-error-color);
    margin-left: 2px;
    font-weight: 500;
  }

  // 视频模型依赖：缺模型只影响可用性，不阻塞保存，所以用提示色而不是错误色。
  .video-asr-warning {
    color: var(--td-warning-color);
  }

  // 传输方式的成本 / 合规提示：与说明文字同色系，但单独起行，避免和
  // 「当前选中的一档」混成一段。
  .video-transport-cost {
    margin-top: 4px;
    color: var(--td-text-color-placeholder);
  }

  .video-model-hint {
    margin: var(--app-space-1) 0 0;
    font-size: var(--app-text-sm);
    line-height: 1.5;
    color: var(--td-text-color-placeholder);
  }

  // The selector and its fallback note stack in the right-hand column instead
  // of sitting side by side (setting-control is a flex row by default).
  .video-model-control {
    flex-direction: column;
    align-items: stretch;
    // A model selector sizes itself to its label, and the hint below it can be
    // a full sentence. Left unconstrained the control grows past the row and
    // squeezes the description column down to a few characters, so it takes
    // the same width every other control takes and wraps its own text.
    width: 320px;
    min-width: 320px;
    max-width: 320px;
  }

  .video-model-control > * {
    width: 100%;
  }
}

.kb-profile-card {
  padding: 12px 14px 8px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-md);
  background: var(--td-bg-color-container);

  &.is-empty {
    padding: 12px 14px;
    border-style: dashed;
    background: var(--td-bg-color-secondarycontainer);
  }

  .kb-profile-gist {
    margin: 0 0 10px;
    font-size: var(--app-text-base);
    line-height: 1.6;
    color: var(--td-text-color-primary);
  }

  .kb-profile-topics {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    margin-bottom: 10px;
  }

  .kb-profile-subtitle {
    margin: 0 0 4px;
    font-size: var(--app-text-sm);
    font-weight: 500;
    color: var(--td-text-color-secondary);
  }

  .kb-profile-questions ul {
    margin: 0 0 4px;
    padding-left: 18px;
    font-size: var(--app-text-md);
    line-height: 1.7;
    color: var(--td-text-color-secondary);
  }

  .kb-profile-error {
    margin: 4px 0 0;
    font-size: var(--app-text-sm);
    color: var(--td-error-color);
  }

  .kb-profile-footer {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    margin-top: 8px;
    padding-top: 8px;
    border-top: 1px solid var(--td-component-stroke);
  }

  .kb-profile-meta {
    min-width: 0;
    font-size: var(--app-text-sm);
    color: var(--td-text-color-placeholder);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .kb-profile-actions {
    display: flex;
    flex-shrink: 0;
    gap: 4px;
    align-items: center;
  }

  .kb-profile-empty {
    display: flex;
    align-items: center;
    gap: 12px;
  }

  .kb-profile-empty-icon {
    display: inline-flex;
    flex-shrink: 0;
    align-items: center;
    justify-content: center;
    width: 32px;
    height: 32px;
    border-radius: var(--app-radius-md);
    font-size: var(--app-text-2xl);
    color: var(--td-brand-color);
    background: var(--td-brand-color-light);
  }

  .kb-profile-empty-text {
    flex: 1;
    min-width: 0;

    p {
      margin: 0;
      font-size: var(--app-text-md);
      line-height: 1.5;
      color: var(--td-text-color-secondary);
    }
  }

}
</style>

<!-- Non-scoped: TDesign teleports the mode dropdown outside this component, so
     a scoped selector cannot reach its option rows. -->
<style lang="less">
.video-mode-popup,
.video-transport-popup {
  .t-select-option {
    // Options are two lines (label + cost note); the default 32px row clips.
    height: auto;
    min-height: 48px;
    padding: 8px 12px;
    line-height: 1.4;
    white-space: normal;
  }
}

.video-mode-option,
.video-transport-option {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
  width: 100%;

  &__label {
    font-size: var(--app-text-md);
    font-weight: 500;
    line-height: 1.4;
    color: var(--td-text-color-primary);
  }

  &__desc {
    font-size: var(--app-text-sm);
    line-height: 1.4;
    color: var(--td-text-color-secondary);
    white-space: normal;
    overflow-wrap: break-word;
  }
}
</style>
