package runs

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestEvaluationCorpusSealRequiresOwnedRun(t *testing.T) {
	for _, pg := range []bool{false, true} {
		name := "sqlite"
		if pg {
			name = "postgres"
		}
		t.Run(name, func(t *testing.T) {
			store, db := fixture(t, pg)
			require.NoError(t, db.Exec(`CREATE TABLE knowledge_bases(
 id TEXT PRIMARY KEY,tenant_id BIGINT,type TEXT,is_temporary BOOLEAN)`).Error)
			require.NoError(t, db.Exec(`INSERT INTO knowledge_bases VALUES
 ('retained',1,'document',false),('other',2,'document',false)`).Error)
			ctx := t.Context()
			row, err := store.Create(ctx, 1, "seal-fixture", map[string]any{"fixed": true}, 1, 2)
			require.NoError(t, err)
			row, err = store.Claim(ctx, 1, row.ID)
			require.NoError(t, err)
			require.NoError(t, store.Update(ctx, 1, row.ID, row.Owner, map[string]any{"kb_id": "retained"}))
			require.ErrorIs(t, store.SealCorpus(ctx, 1, row.ID, "wrong-owner", "retained"), ErrFence)
			require.ErrorIs(t, store.SealCorpus(ctx, 1, row.ID, row.Owner, "other"), ErrFence)
			require.NoError(t, store.SealCorpus(ctx, 1, row.ID, row.Owner, "retained"))
			var kind string
			require.NoError(t, db.Raw("SELECT type FROM knowledge_bases WHERE id='retained'").Scan(&kind).Error)
			require.Equal(t, "evaluation", kind)
			require.NoError(t, db.Raw("SELECT type FROM knowledge_bases WHERE id='other'").Scan(&kind).Error)
			require.Equal(t, "document", kind)
		})
	}
}
