package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
)

// Only the initial parse of an immutable uploaded file can be reused.
// URL/audio/image and explicit reparse tasks still take their existing path.
// Hash options instead of storing parser credentials in the checkpoint key.
func (s *knowledgeService) preparedParseFingerprint(
	ctx context.Context, p types.DocumentProcessPayload, k *types.Knowledge, eff types.EffectiveProcessConfig,
) string {
	if p.Attempt != 1 || k.Type != "file" || k.ProcessedAt != nil || k.StorageSize != 0 ||
		k.FileHash == "" || p.FilePath == "" || p.FilePath != k.FilePath ||
		p.FileName != k.FileName || p.FileType != k.FileType ||
		p.FileURL != "" || p.URL != "" || len(p.Passages) != 0 ||
		eff.EnableMultimodel || IsAudioType(p.FileType) || IsImageType(p.FileType) {
		return ""
	}
	o, err := k.ProcessOverrides()
	if err != nil {
		return ""
	}
	var uploadOverrides map[string]string
	if o != nil {
		uploadOverrides = o.ParserEngineOverrides
	}
	merged, err := documentParserOptions(
		s.getParserEngineOverridesFromContext(ctx), uploadOverrides, eff.ChunkingConfig, p.FileType,
	)
	if err != nil || validateParserEngineOverrideURLs(merged) != nil {
		return ""
	}
	raw, err := json.Marshal(struct {
		Version                       int
		Path, Hash, Name, Type, Title string
		Config                        types.EffectiveProcessConfig
		Overrides                     map[string]string
	}{1, k.FilePath, k.FileHash, k.FileName, k.FileType, k.Title, eff, merged})
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// A successful text-only parser response contains no external image or audio
// artifacts to restore. Keep source blocks so citation positions survive retry.
func eligiblePreparedResult(r *types.ReadResult) bool {
	if r == nil || r.Error != "" || r.MarkdownContent == "" || r.IsAudio ||
		len(r.AudioData) != 0 || len(r.ImageRefs) != 0 || r.ImageDirPath != "" {
		return false
	}
	lower := strings.ToLower(r.MarkdownContent)
	return !strings.Contains(lower, "![") && !strings.Contains(lower, "<img") &&
		!strings.Contains(lower, "data:image/")
}

func (s *knowledgeService) convertWithPreparedParse(
	ctx context.Context, payload types.DocumentProcessPayload,
	kb *types.KnowledgeBase, k *types.Knowledge, eff types.EffectiveProcessConfig,
	retryCount int, isLastRetry bool,
) (*types.ReadResult, error) {
	store, ok := s.repo.(repository.PreparedParseStore)
	if !ok {
		return s.convert(ctx, payload, kb, k, eff, isLastRetry)
	}
	key := s.preparedParseFingerprint(ctx, payload, k, eff)
	if key == "" {
		return s.convert(ctx, payload, kb, k, eff, isLastRetry)
	}
	if retryCount > 0 {
		raw, err := store.LoadPreparedParse(ctx, k, payload.Attempt, key)
		var restored types.ReadResult
		if err == nil && len(raw) != 0 && json.Unmarshal(raw, &restored) == nil && eligiblePreparedResult(&restored) {
			s.beginStage(ctx, k.ID, types.StageDocReader, types.JSONMap{"resumed": true})
			s.endStage(ctx, k.ID, types.StageDocReader, types.JSONMap{
				"resumed": true, "text_length": len(restored.MarkdownContent),
			})
			return &restored, nil
		}
		if err != nil {
			logger.Warnf(ctx, "Prepared parse lookup failed for knowledge %s", k.ID)
		}
	}
	result, err := s.convert(ctx, payload, kb, k, eff, isLastRetry)
	if err == nil && !isLastRetry && eligiblePreparedResult(result) {
		raw, marshalErr := json.Marshal(result)
		if marshalErr == nil && len(raw) <= repository.PreparedParseMaxBytes {
			if saveErr := store.SavePreparedParse(ctx, k, payload.Attempt, key, raw); saveErr != nil {
				// The checkpoint is an optimization; do not lose a successful
				// parse or introduce a new processing failure on a cache miss.
				logger.Warnf(ctx, "Prepared parse checkpoint failed for knowledge %s", k.ID)
			}
		}
	}
	return result, err
}
