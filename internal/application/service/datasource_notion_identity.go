package service

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
)

type notionAttachmentPlanKey struct{}

type notionAttachmentRetirement struct {
	pageID   string
	previous *types.DataSourceIdentityMigration
}

type notionAttachmentPlan struct {
	dataSourceID string
	identities   map[string]string
	migrations   int
	retirements  []notionAttachmentRetirement
}

// The plan is local to one complete fetch. Persistent identity lives on the
// knowledge row, so a cursor reset cannot allocate the legacy slot twice.
func (s *DataSourceService) planNotionAttachmentIdentity(ctx context.Context, ds *types.DataSource,
	items []types.FetchedItem,
) ([]types.FetchedItem, *notionAttachmentPlan, error) {
	if ds.Type != types.ConnectorTypeNotion {
		return items, nil, nil
	}
	plan := &notionAttachmentPlan{dataSourceID: ds.ID, identities: map[string]string{}}
	items = slices.Clone(items)
	pages := map[string][]int{}
	complete := map[string]bool{}
	for i := range items {
		item := &items[i]
		if item.IsDeleted {
			continue
		}
		page := item.Metadata[types.MetaKeyNotionPageID]
		if item.Metadata["object_type"] == "page" && page != "" && page == item.ExternalID {
			if _, ok := pages[page]; !ok {
				pages[page] = nil
				complete[page] = true
			}
			complete[page] = complete[page] && item.Metadata[types.MetaKeyNotionAttachmentSnapshotComplete] == "true"
		}
		if item.Metadata["object_type"] != "attachment" {
			continue
		}
		if err := validateNotionAttachmentIdentity(item); err != nil {
			return nil, nil, err
		}
		if _, exists := plan.identities[item.ExternalID]; exists {
			return nil, nil, fmt.Errorf("duplicate Notion attachment block identity %s", item.ExternalID)
		}
		item.IdentityMigration = nil
		item.Metadata = cloneNotionAttachmentMetadata(item.Metadata)
		hash := md5.Sum(item.Content)
		plan.identities[item.ExternalID] = hex.EncodeToString(hash[:])
		if _, ok := pages[page]; !ok {
			complete[page] = true
		}
		complete[page] = complete[page] && item.Metadata[types.MetaKeyNotionAttachmentSnapshotComplete] == "true"
		pages[page] = append(pages[page], i)
	}
	if len(pages) == 0 {
		return items, nil, nil
	}
	pageIDs := make([]string, 0, len(pages))
	for page := range pages {
		pageIDs = append(pageIDs, page)
	}
	slices.Sort(pageIDs)
	for _, page := range pageIDs {
		if err := s.planNotionAttachmentPage(ctx, ds, page, items, pages[page], plan, complete[page]); err != nil {
			return nil, nil, err
		}
	}
	for _, item := range items {
		if item.IdentityMigration != nil {
			plan.migrations++
		}
	}
	// A failed migration must not be followed by fresh sibling insertion. Keep
	// migrations first, without changing the ordering of other connector items.
	slices.SortStableFunc(items, func(a, b types.FetchedItem) int {
		if (a.IdentityMigration != nil) == (b.IdentityMigration != nil) {
			return 0
		}
		if a.IdentityMigration != nil {
			return -1
		}
		return 1
	})
	return items, plan, nil
}

func validateNotionAttachmentIdentity(item *types.FetchedItem) error {
	page, block := item.Metadata[types.MetaKeyNotionPageID], item.Metadata[types.MetaKeyNotionBlockID]
	if page == "" || block == "" || strings.ContainsAny(page+block, "#") ||
		item.SourceResourceID != page || item.ExternalID != types.SubtreeChildID(page, "file", block) {
		return fmt.Errorf("invalid Notion attachment identity %s", item.ExternalID)
	}
	if len(item.Content) == 0 {
		return fmt.Errorf("notion attachment %s was not fetched completely", item.ExternalID)
	}
	return nil
}

func cloneNotionAttachmentMetadata(original map[string]string) map[string]string {
	metadata := make(map[string]string, len(original))
	for key, value := range original {
		if key != types.MetaKeyLegacyExternalID && key != types.MetaKeyNotionIdentityAssignment {
			metadata[key] = value
		}
	}
	return metadata
}

func (s *DataSourceService) planNotionAttachmentPage(ctx context.Context, ds *types.DataSource,
	page string, items []types.FetchedItem, indices []int, plan *notionAttachmentPlan, complete bool,
) error {
	rows, err := s.knowledgeService.GetRepository().FindByMetadataKeyPrefix(
		ctx, ds.TenantID, ds.KnowledgeBaseID, "external_id", page)
	if err != nil {
		return fmt.Errorf("read Notion attachment identities for page %s: %w", page, err)
	}
	indices = slices.Clone(indices)
	slices.SortFunc(indices, func(a, b int) int { return strings.Compare(items[a].ExternalID, items[b].ExternalID) })
	legacy, reserved, err := reserveNotionAttachmentRows(ds, page, items, indices, rows)
	if err != nil {
		return err
	}
	assigned, err := assignNotionAttachmentRows(ds, page, items, indices, legacy, reserved, plan.identities)
	if err != nil {
		return err
	}
	beforeRetirement := len(plan.retirements)
	if err := planNotionAttachmentRetirements(ds, page, items, indices, legacy, assigned, plan); err != nil {
		return err
	}
	if !complete && (len(assigned) > 0 || len(plan.retirements) > beforeRetirement) {
		return fmt.Errorf("incomplete Notion attachment snapshot for page %s; legacy migration must retry", page)
	}
	return nil
}

func reserveNotionAttachmentRows(ds *types.DataSource, page string, items []types.FetchedItem,
	indices []int, rows []*types.Knowledge,
) ([]*types.Knowledge, map[int]bool, error) {
	reserved := map[int]bool{}
	var legacy []*types.Knowledge
	for _, row := range rows {
		metadata := row.GetMetadata()
		if row.DeletedAt.Valid || row.TenantID != ds.TenantID || row.KnowledgeBaseID != ds.KnowledgeBaseID ||
			metadata["datasource_id"] != ds.ID || metadata["object_type"] != "attachment" {
			continue
		}
		external := metadata["external_id"]
		for _, index := range indices {
			if external == items[index].ExternalID {
				if reserved[index] {
					return nil, nil, fmt.Errorf("duplicate stored Notion attachment identity %s", external)
				}
				reserved[index] = true
			}
		}
		if row.Type == "file" && metadata["source_resource_id"] == page && strings.HasPrefix(external, page+":") {
			legacy = append(legacy, row)
		}
	}
	slices.SortFunc(legacy, func(a, b *types.Knowledge) int {
		if order := strings.Compare(a.GetMetadata()["external_id"], b.GetMetadata()["external_id"]); order != 0 {
			return order
		}
		return strings.Compare(a.ID, b.ID)
	})
	return legacy, reserved, nil
}

func assignNotionAttachmentRows(ds *types.DataSource, page string, items []types.FetchedItem,
	indices []int, legacy []*types.Knowledge, reserved map[int]bool, hashes map[string]string,
) (map[string]bool, error) {
	assigned := map[string]bool{}
	for _, matchHash := range []bool{true, false} {
		for _, row := range legacy {
			if assigned[row.ID] {
				continue
			}
			for _, index := range indices {
				item := &items[index]
				if reserved[index] || !notionLegacyMatches(row, item, page, matchHash, hashes[item.ExternalID]) {
					continue
				}
				if ds.ConflictStrategy == types.ConflictStrategySkip {
					return nil, notionAttachmentMigrationRequired(page)
				}
				item.IdentityMigration = notionIdentitySnapshot(row)
				item.Metadata[types.MetaKeyLegacyExternalID] = row.GetMetadata()["external_id"]
				assignment := "filename_fallback"
				if matchHash {
					assignment = "payload_match"
				}
				item.Metadata[types.MetaKeyNotionIdentityAssignment] = assignment
				assigned[row.ID], reserved[index] = true, true
				break
			}
		}
	}
	return assigned, nil
}

func planNotionAttachmentRetirements(ds *types.DataSource, page string, items []types.FetchedItem,
	indices []int, legacy []*types.Knowledge, assigned map[string]bool, plan *notionAttachmentPlan,
) error {
	for _, row := range legacy {
		if assigned[row.ID] {
			continue
		}
		covered := false
		for _, index := range indices {
			item := &items[index]
			hash := plan.identities[item.ExternalID]
			covered = covered || notionLegacyMatches(row, item, page, true, hash) ||
				notionLegacyMatches(row, item, page, false, hash)
		}
		if covered && ds.ConflictStrategy == types.ConflictStrategySkip {
			return notionAttachmentMigrationRequired(page)
		}
		if covered || ds.SyncDeletions {
			plan.retirements = append(plan.retirements, notionAttachmentRetirement{page, notionIdentitySnapshot(row)})
		}
	}
	return nil
}

func notionLegacyMatches(row *types.Knowledge, item *types.FetchedItem, page string, matchHash bool, hash string) bool {
	if !matchHash {
		return row.GetMetadata()["external_id"] == page+":"+item.FileName
	}
	if row.FileHash == "" || !strings.EqualFold(row.FileType, getFileType(item.FileName)) || len(item.Content) == 0 {
		return false
	}
	return strings.EqualFold(row.FileHash, hash)
}

func notionIdentitySnapshot(row *types.Knowledge) *types.DataSourceIdentityMigration {
	return &types.DataSourceIdentityMigration{
		PreviousKnowledgeID: row.ID,
		PreviousExternalID:  row.GetMetadata()["external_id"], PreviousUpdatedAt: row.UpdatedAt,
	}
}

func notionAttachmentMigrationRequired(page string) error {
	return fmt.Errorf("notion attachment identity migration required for page %s; "+
		"run synchronization with overwrite", page)
}

// Only a legacy transition needs the entire fetched snapshot accepted. New and
// already canonical items retain the usual permanent-rejection cursor policy.
func (plan *notionAttachmentPlan) hasLegacyChanges() bool {
	return plan != nil && (plan.migrations > 0 || len(plan.retirements) > 0)
}

func (s *DataSourceService) finishNotionAttachmentIdentity(ctx context.Context, ds *types.DataSource,
	plan *notionAttachmentPlan, result *types.SyncResult,
) error {
	if !plan.hasLegacyChanges() {
		return nil
	}
	if result.Failed > 0 {
		return fmt.Errorf("notion attachment identity migration requires all fetched items to be accepted")
	}
	for _, retirement := range plan.retirements {
		if err := s.knowledgeService.RetireNotionAttachment(ctx, ds.KnowledgeBaseID, ds.ID,
			retirement.pageID, retirement.previous); err != nil {
			return fmt.Errorf("retire legacy Notion attachment %s: %w", retirement.previous.PreviousKnowledgeID, err)
		}
	}
	return nil
}

func (s *DataSourceService) checkUnplannedNotionAttachment(ctx context.Context, ds *types.DataSource,
	item *types.FetchedItem,
) error {
	if ds.Type != types.ConnectorTypeNotion || item.Metadata["object_type"] != "attachment" {
		return nil
	}
	if err := validateNotionAttachmentIdentity(item); err != nil {
		return err
	}
	if plan, ok := ctx.Value(notionAttachmentPlanKey{}).(*notionAttachmentPlan); ok && plan.dataSourceID == ds.ID {
		if _, planned := plan.identities[item.ExternalID]; planned {
			return nil
		}
	}
	if item.IdentityMigration != nil {
		return fmt.Errorf("notion attachment identity migration requires a complete page plan")
	}
	page := item.Metadata[types.MetaKeyNotionPageID]
	previous, err := s.knowledgeService.GetRepository().FindByDataSourceExternalID(
		ctx, ds.TenantID, ds.KnowledgeBaseID, ds.ID, page+":"+item.FileName)
	if err != nil {
		return fmt.Errorf("check legacy Notion attachment: %w", err)
	}
	if previous != nil {
		return notionAttachmentMigrationRequired(page)
	}
	return nil
}

func preserveNotionIdentityAudit(ds *types.DataSource, item *types.FetchedItem,
	existing *types.Knowledge, metadata map[string]string,
) {
	if ds.Type != types.ConnectorTypeNotion || item.Metadata["object_type"] != "attachment" {
		return
	}
	stored := existing.GetMetadata()
	if stored["datasource_id"] != ds.ID ||
		stored[types.MetaKeyNotionPageID] != item.Metadata[types.MetaKeyNotionPageID] ||
		stored[types.MetaKeyNotionBlockID] != item.Metadata[types.MetaKeyNotionBlockID] {
		return
	}
	for _, key := range []string{types.MetaKeyLegacyExternalID, types.MetaKeyNotionIdentityAssignment} {
		if value := stored[key]; value != "" {
			metadata[key] = value
		}
	}
}
