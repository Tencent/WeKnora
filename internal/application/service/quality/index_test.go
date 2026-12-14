//go:build sqlite_fts5

package quality

import (
	"testing"

	"github.com/stretchr/testify/require"

	repo "github.com/Tencent/WeKnora/internal/application/repository/quality"
)

func TestPrivateArmsLeaveLiveIndexUntouched(t *testing.T) {
	s, db, a, r := runFixture(t, "index")
	before := db.Migrator().HasTable("lite_embeddings")
	out := executeFixture(t, s, a, r)
	require.Equal(t, 1, out.Comparable)
	require.Equal(t, before, db.Migrator().HasTable("lite_embeddings"))
	var n int64
	require.NoError(t, db.Model(&repo.Resource{}).Count(&n).Error)
	require.Zero(t, n)
}
