package repository

import (
	"encoding/json"
	"os"

	gitlab "github.com/Tencent/WeKnora/internal/infrastructure/gitlabauth"
	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

type wikiProofDocument struct {
	ID, ParseStatus, EnableStatus, Channel, FileHash string
	Metadata                                         types.JSON
}

// Explicit rollout keeps old deployments fail-closed on error connectors.
func wikiGitLabLiveAuthorization() bool {
	return os.Getenv("KNOWHUB_GITLAB_LIVE_AUTHORIZATION") == "true"
}

func wikiGitLabBindings(
	db *gorm.DB,
	tenant uint64,
	kb string,
	docs []wikiProofDocument,
) (map[string]map[string]interface{}, error) {
	ids := map[string]bool{}
	targets := map[string][]gitlab.ReadTarget{}
	for _, d := range docs {
		if d.Channel != types.ConnectorTypeGitLab {
			continue
		}
		var m map[string]string
		if json.Unmarshal(d.Metadata, &m) != nil || m["datasource_id"] == "" {
			return nil, ErrWikiMCPUnverified
		}
		ids[m["datasource_id"]] = true
		targets[m["datasource_id"]] = append(
			targets[m["datasource_id"]],
			gitlab.ReadTarget{
				ProjectID: m["gitlab_project_id"],
				Ref:       m["gitlab_ref"],
				Path:      m["gitlab_path"],
				FileHash:  d.FileHash,
			},
		)
	}
	result := map[string]map[string]interface{}{}
	if len(ids) == 0 {
		return result, nil
	}
	keys := make([]string, 0, len(ids))
	for id := range ids {
		keys = append(keys, id)
	}
	var sources []map[string]interface{}
	if err := db.Table("data_sources").Select("id,tenant_id,knowledge_base_id,type,status,legacy_access_state,config").
		Where("id IN ? AND tenant_id=? AND knowledge_base_id=? AND type='gitlab' AND status IN ?",
			keys, tenant, kb, []string{"active", "error"}).
		Where("legacy_access_state IN ('unmanaged','active') AND deleted_at IS NULL").Find(&sources).Error; err != nil {
		return nil, err
	}
	if len(sources) != len(ids) {
		return nil, types.ErrLegacySourceRestricted
	}
	for _, source := range sources {
		id, ok := source["id"].(string)
		if !ok {
			return nil, ErrWikiMCPUnverified
		}
		var raw []byte
		switch v := source["config"].(type) {
		case string:
			raw = []byte(v)
		case []byte:
			raw = v
		default:
			raw, _ = json.Marshal(v)
		}
		ds := types.DataSource{
			ID:              id,
			TenantID:        tenant,
			KnowledgeBaseID: kb,
			Type:            types.ConnectorTypeGitLab,
			Config:          types.JSON(raw),
		}
		config, err := ds.ParseConfig()
		if err != nil {
			return nil, types.ErrLegacySourceRestricted
		}
		if err = gitlab.VerifyReadAccess(db.Statement.Context, config, targets[id]); err != nil {
			return nil, types.ErrLegacySourceRestricted
		}
		// Preserve the existing active seal identity after positive live checks.
		// Credentials/config and every document/chunk/epoch remain in the digest.
		source["status"] = "active"
		result[id] = source
	}
	return result, nil
}
