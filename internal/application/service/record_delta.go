package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
)

const recordIdentityMetadataKey = "stable_record"

type stableRecord struct {
	Sheet       string `json:"sheet"`
	Key         string `json:"key"`
	ContentHash string `json:"content_hash"`
	ContextHash string `json:"context_hash"`
}

type recordReusePlan struct {
	Reused     []*types.Chunk
	Changed    []*types.Chunk
	RemovedIDs []string
	Usable     bool
}

func stableRecordKey(locators types.SourceLocators) (sheet, key string, ok bool) {
	if len(locators) != 1 {
		return "", "", false
	}
	locator := locators[0]
	if strings.TrimSpace(locator.Sheet) == "" || strings.TrimSpace(locator.SourceID) == "" ||
		locator.RowStart <= 0 || locator.RowStart != locator.RowEnd {
		return "", "", false
	}
	return locator.Sheet, locator.SourceID, true
}

func recordDigest(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func recordMetadata(locators types.SourceLocators, content, context string) (types.JSON, bool) {
	sheet, key, ok := stableRecordKey(locators)
	if !ok {
		return nil, false
	}
	raw, err := json.Marshal(stableRecord{
		Sheet: sheet, Key: key,
		ContentHash: recordDigest(content), ContextHash: recordDigest(context),
	})
	if err != nil {
		return nil, false
	}
	return raw, true
}

func storedStableRecord(chunk *types.Chunk) (stableRecord, bool) {
	var stored stableRecord
	if chunk == nil || len(chunk.Metadata) == 0 || json.Unmarshal(chunk.Metadata, &stored) != nil {
		return stableRecord{}, false
	}
	if stored.Sheet == "" || stored.Key == "" || stored.ContentHash == "" || stored.ContextHash == "" {
		return stableRecord{}, false
	}
	return stored, true
}

func planStableRecordReuse(existing []*types.Chunk, incoming []types.ParsedChunk) recordReusePlan {
	existingByKey := map[string]*types.Chunk{}
	for _, chunk := range existing {
		if chunk == nil || chunk.ChunkType != types.ChunkTypeText {
			continue
		}
		stored, ok := storedStableRecord(chunk)
		if !ok {
			return recordReusePlan{}
		}
		key := stored.Sheet + "\x00" + stored.Key
		if existingByKey[key] != nil {
			return recordReusePlan{}
		}
		existingByKey[key] = chunk
	}
	seen := map[string]bool{}
	plan := recordReusePlan{Usable: true}
	for _, parsed := range incoming {
		metadata, ok := recordMetadata(parsed.SourceLocators, parsed.Content, parsed.ContextHeader)
		if !ok {
			return recordReusePlan{}
		}
		var incomingRecord stableRecord
		_ = json.Unmarshal(metadata, &incomingRecord)
		key := incomingRecord.Sheet + "\x00" + incomingRecord.Key
		if seen[key] {
			return recordReusePlan{}
		}
		seen[key] = true
		if old := existingByKey[key]; old != nil {
			oldRecord, _ := storedStableRecord(old)
			if oldRecord.ContentHash == incomingRecord.ContentHash && oldRecord.ContextHash == incomingRecord.ContextHash {
				plan.Reused = append(plan.Reused, old)
				continue
			}
		}
		plan.Changed = append(plan.Changed, &types.Chunk{
			Content: parsed.Content, ContextHeader: parsed.ContextHeader,
			ChunkType: types.ChunkTypeText, Metadata: metadata,
			SourceLocators: parsed.SourceLocators, ChunkIndex: parsed.Seq,
			StartAt: parsed.Start, EndAt: parsed.End,
		})
	}
	for key, old := range existingByKey {
		if !seen[key] {
			plan.RemovedIDs = append(plan.RemovedIDs, old.ID)
		}
	}
	sort.Strings(plan.RemovedIDs)
	return plan
}
