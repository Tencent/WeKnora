package store

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/Tencent/WeKnora/internal/documentacl/policy"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestLocalACLWaitsForMoveCheckpoint(t *testing.T) {
	dsn := os.Getenv("WEKNORA_ACL_TEST_DSN")
	if dsn == "" {
		t.Skip("WEKNORA_ACL_TEST_DSN is not set")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	const doc = "acl-store-move-claim"
	if err := db.Exec(`INSERT INTO knowledges (id, tenant_id, metadata)
		VALUES (?, 1, '{"_knowledge_transfer":{"operation":"move","phase":"moving"}}')`, doc).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Exec("DELETE FROM knowledges WHERE id = ?", doc) })
	s := New(db)
	ctx := context.Background()
	if _, err := s.ReplaceLocal(ctx, 1, doc, 0, policy.Restricted, nil, "manager"); !errors.Is(err, ErrMoveInProgress) {
		t.Fatalf("ACL update during a persisted move: %v", err)
	}
	state, err := s.Lookup(ctx, 1, doc)
	if err != nil || state.Protected || state.Policy != nil {
		t.Fatalf("rejected ACL update changed the document: %#v, %v", state, err)
	}
	if err := db.Exec(`UPDATE knowledges SET metadata = '{"_knowledge_transfer":{"operation":"move","phase":"done"}}'
		WHERE id = ?`, doc).Error; err != nil {
		t.Fatal(err)
	}
	if version, err := s.ReplaceLocal(ctx, 1, doc, 0, policy.Restricted, nil, "manager"); version != 1 || err != nil {
		t.Fatalf("ACL update after move: version %d, %v", version, err)
	}
}
