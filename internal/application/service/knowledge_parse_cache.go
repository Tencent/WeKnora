package service

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
)

// knowledgeParseCacheVersion is part of the fingerprint. Bumping it invalidates
// every stored object at once, which is the escape hatch for a payload shape
// change or a parser output format change that the other inputs cannot detect.
const knowledgeParseCacheVersion = "v1"

// knowledgeParseCacheSuffix keeps the stored object identifiable in storage.
const knowledgeParseCacheSuffix = ".json.gz"

// knowledgeParseCachePayload is the on-disk envelope. The version is stored
// alongside the result so an object written by an older build is rejected even
// if a fingerprint collides.
type knowledgeParseCachePayload struct {
	Version string            `json:"version"`
	Result  *types.ReadResult `json:"result"`
}

// knowledgeParseCacheFingerprint returns a stable sha256 over everything that
// changes DocReader output: the source file content, the file type, the parser
// engine and the effective engine overrides (tenant + upload + rule derived).
// Chunking parameters are deliberately absent: changing them must hit the cache,
// which is the whole point of this feature.
func knowledgeParseCacheFingerprint(
	fileHash, fileType, parserEngine string, overrides map[string]string,
) string {
	keys := make([]string, 0, len(overrides))
	for key := range overrides {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	var b bytes.Buffer
	b.WriteString(knowledgeParseCacheVersion)
	for _, part := range []string{fileHash, fileType, parserEngine} {
		b.WriteByte('|')
		b.WriteString(part)
	}
	for _, key := range keys {
		b.WriteByte('|')
		b.WriteString(key)
		b.WriteByte('=')
		b.WriteString(overrides[key])
	}

	sum := sha256.Sum256(b.Bytes())
	return hex.EncodeToString(sum[:])
}

// knowledgeParseCacheEligible reports whether the current run may read or write
// a parse cache. URL imports have no file hash; audio needs ASR over raw bytes;
// images go through the VLM path. None of them benefit from replaying a stored
// ReadResult.
func knowledgeParseCacheEligible(isURL bool, fileType string, knowledge *types.Knowledge) bool {
	if isURL || knowledge == nil || knowledge.FileHash == "" {
		return false
	}
	return !IsAudioType(fileType) && !IsImageType(fileType)
}

// loadKnowledgeParseCache replays a previously stored parse result. It returns
// nil when there is no usable cache entry; every failure is logged and treated
// as a miss so the caller falls back to the real parser.
func (s *knowledgeService) loadKnowledgeParseCache(
	ctx context.Context,
	kb *types.KnowledgeBase,
	knowledge *types.Knowledge,
	fingerprint string,
) *types.ReadResult {
	path := knowledge.ParseCachePath
	if path == "" || knowledge.ParseCacheFingerprint != fingerprint {
		return nil
	}

	fileSvc := s.resolveFileServiceForPath(ctx, kb, path)
	object, err := fileSvc.GetFile(ctx, path)
	if err != nil {
		logger.Warnf(ctx, "[parse-cache] open failed knowledge=%s path=%s: %v", knowledge.ID, path, err)
		return nil
	}
	defer object.Close()

	gz, err := gzip.NewReader(object)
	if err != nil {
		logger.Warnf(ctx, "[parse-cache] gzip open failed knowledge=%s path=%s: %v", knowledge.ID, path, err)
		return nil
	}
	defer gz.Close()

	var payload knowledgeParseCachePayload
	if err := json.NewDecoder(gz).Decode(&payload); err != nil {
		logger.Warnf(ctx, "[parse-cache] decode failed knowledge=%s path=%s: %v", knowledge.ID, path, err)
		return nil
	}
	if payload.Version != knowledgeParseCacheVersion || payload.Result == nil {
		logger.Warnf(ctx, "[parse-cache] unusable object knowledge=%s path=%s version=%q",
			knowledge.ID, path, payload.Version)
		return nil
	}

	result := payload.Result
	result.AudioData = nil
	sanitizeReadResult(result)
	if result.Error != "" {
		return nil
	}
	return result
}

// storeKnowledgeParseCache persists a successful parse result and points the
// row at it. It is best effort: a storage or database failure only means the
// next reparse pays for the parser again.
func (s *knowledgeService) storeKnowledgeParseCache(
	ctx context.Context,
	kb *types.KnowledgeBase,
	knowledge *types.Knowledge,
	fingerprint string,
	result *types.ReadResult,
) {
	if result == nil || result.Error != "" {
		return
	}
	data, err := encodeKnowledgeParseCache(result)
	if err != nil {
		logger.Warnf(ctx, "[parse-cache] encode failed knowledge=%s: %v", knowledge.ID, err)
		return
	}

	name := fmt.Sprintf("parse-cache-%s%s", fingerprint[:16], knowledgeParseCacheSuffix)
	fileSvc := s.resolveFileService(ctx, kb)
	path, err := fileSvc.SaveBytes(ctx, data, knowledge.TenantID, name, false)
	if err != nil {
		logger.Warnf(ctx, "[parse-cache] save failed knowledge=%s name=%s: %v", knowledge.ID, name, err)
		return
	}

	if err := s.repo.UpdateKnowledgeColumns(ctx, knowledge.ID, map[string]interface{}{
		"parse_cache_path":        path,
		"parse_cache_fingerprint": fingerprint,
		"updated_at":              time.Now(),
	}); err != nil {
		logger.Warnf(ctx, "[parse-cache] persist columns failed knowledge=%s path=%s: %v",
			knowledge.ID, path, err)
		// The row still points at the previous object (if any); drop the new one
		// so a failed cache write does not leak storage.
		if delErr := fileSvc.DeleteFile(ctx, path); delErr != nil {
			logger.Warnf(ctx, "[parse-cache] cleanup failed knowledge=%s path=%s: %v",
				knowledge.ID, path, delErr)
		}
		return
	}

	if old := knowledge.ParseCachePath; old != "" && old != path {
		oldSvc := s.resolveFileServiceForPath(ctx, kb, old)
		if delErr := oldSvc.DeleteFile(ctx, old); delErr != nil {
			logger.Warnf(ctx, "[parse-cache] delete stale object knowledge=%s path=%s: %v",
				knowledge.ID, old, delErr)
		}
	}
	knowledge.ParseCachePath = path
	knowledge.ParseCacheFingerprint = fingerprint
}

// deleteKnowledgeParseCache removes the cached object for a knowledge row that
// is being deleted or re-created. It clears the in-memory pointers so the same
// struct is not reused with a dangling path.
func (s *knowledgeService) deleteKnowledgeParseCache(
	ctx context.Context,
	kb *types.KnowledgeBase,
	knowledge *types.Knowledge,
) {
	if knowledge == nil || knowledge.ParseCachePath == "" {
		return
	}
	path := knowledge.ParseCachePath
	fileSvc := s.resolveFileServiceForPath(ctx, kb, path)
	if err := fileSvc.DeleteFile(ctx, path); err != nil {
		logger.Warnf(ctx, "[parse-cache] delete failed knowledge=%s path=%s: %v", knowledge.ID, path, err)
	}
	knowledge.ParseCachePath = ""
	knowledge.ParseCacheFingerprint = ""
}

// encodeKnowledgeParseCache serializes a parse result as gzip-compressed JSON.
func encodeKnowledgeParseCache(result *types.ReadResult) ([]byte, error) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if err := json.NewEncoder(gz).Encode(knowledgeParseCachePayload{
		Version: knowledgeParseCacheVersion,
		Result:  result,
	}); err != nil {
		_ = gz.Close()
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
