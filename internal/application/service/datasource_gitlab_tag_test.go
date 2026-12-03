package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

// recordingTagService captures every tag the sync asks for so a test can
// assert which tag name each document type resolves to.
type recordingTagService struct {
	interfaces.KnowledgeTagService
	lookedUp []string
	created  map[string]*types.KnowledgeTag
}

func (s *recordingTagService) FindOrCreateTagByName(
	_ context.Context, _ string, name string,
) (*types.KnowledgeTag, error) {
	s.lookedUp = append(s.lookedUp, name)
	if tag, ok := s.created[name]; ok {
		return tag, nil
	}
	tag := &types.KnowledgeTag{ID: "tag-" + name, Name: name}
	s.created[name] = tag
	return tag, nil
}

func TestGitLabSyncTagsFollowDocumentTypeNotDataSourceName(t *testing.T) {
	tags := &recordingTagService{created: map[string]*types.KnowledgeTag{}}
	svc := &DataSourceService{tagService: tags}
	ds := &types.DataSource{
		ID: "ds-1", KnowledgeBaseID: "kb-1", Name: "GitLab", Type: types.ConnectorTypeGitLab,
	}
	cache := map[string][]string{}

	requirement := &types.FetchedItem{
		FileName: "a.xlsx",
		Metadata: map[string]string{types.MetaKeyGitLabDocumentType: "requirement"},
	}
	config := &types.FetchedItem{
		FileName: "b.xlsx",
		Metadata: map[string]string{types.MetaKeyGitLabDocumentType: "config"},
	}

	got := svc.resolveItemTagIDs(context.Background(), ds, requirement, cache)
	require.Equal(t, []string{"tag-需求文档"}, got)
	got = svc.resolveItemTagIDs(context.Background(), ds, config, cache)
	require.Equal(t, []string{"tag-配置表"}, got)

	// The second lookup for the same type must reuse the cached tag instead of
	// asking the tag service again (a 500-item sync costs 2 lookups, not 500).
	before := len(tags.lookedUp)
	svc.resolveItemTagIDs(context.Background(), ds, requirement, cache)
	require.Equal(t, before, len(tags.lookedUp), "same document type must hit the per-sync cache")

	// No path_types configured: the connector omits the key and the effective
	// type is "requirement", so it still must not fall back to "GitLab".
	legacy := &types.FetchedItem{FileName: "c.xlsx"}
	got = svc.resolveItemTagIDs(context.Background(), ds, legacy, cache)
	require.Equal(t, []string{"tag-需求文档"}, got)

	// Other connectors keep the per-data-source tag and never touch this map.
	feishu := &types.DataSource{ID: "ds-2", KnowledgeBaseID: "kb-1", Name: "飞书", Type: types.ConnectorTypeFeishu}
	got = svc.resolveItemTagIDs(context.Background(), feishu, requirement, cache)
	require.Nil(t, got)

	// The data-source name is never used as a GitLab document tag.
	require.NotContains(t, tags.lookedUp, "GitLab")

	// GitLab must not get a per-data-source tag either: the sync-level
	// resolver stays empty so no "GitLab" tag is created on each run.
	tags.lookedUp = nil
	require.Empty(t, svc.resolveAutoTagIDs(context.Background(), ds))
	require.Empty(t, tags.lookedUp)

	// Other connectors still get their per-data-source tag.
	feishuTags := &recordingTagService{created: map[string]*types.KnowledgeTag{}}
	feishuSvc := &DataSourceService{tagService: feishuTags}
	feishuDS := &types.DataSource{ID: "ds-2", KnowledgeBaseID: "kb-1", Name: "飞书", Type: types.ConnectorTypeFeishu}
	require.Equal(t, []string{"tag-飞书"}, feishuSvc.resolveAutoTagIDs(context.Background(), feishuDS))
}
