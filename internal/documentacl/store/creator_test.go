package store

import (
	"context"
	"errors"
	"os"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestCreatorMappingIsImmutableAndTransactional(t *testing.T) {
	dsn := os.Getenv("WEKNORA_ACL_TEST_DSN")
	if dsn == "" {
		t.Skip("run tests/integration/test_repository.sh")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if err := db.Exec(
		"INSERT INTO knowledges (id,tenant_id) VALUES ('creator-doc'," +
			"1), ('creator-rollback',1); INSERT INTO users (id) VALUES ('creator-user'),('another-user')",
	).Error; err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	s := New(db)
	if _, err := s.Creator(ctx, 1, "creator-doc"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("legacy creator inferred: %v", err)
	}
	err = db.Transaction(func(tx *gorm.DB) error { return RecordCreator(ctx, tx, 1, "creator-doc", "creator-user") })
	if err != nil {
		t.Fatal(err)
	}
	err = db.Transaction(func(tx *gorm.DB) error { return RecordCreator(ctx, tx, 1, "creator-doc", "creator-user") })
	if err != nil {
		t.Fatal(err)
	}
	err = db.Transaction(func(tx *gorm.DB) error { return RecordCreator(ctx, tx, 1, "creator-doc", "another-user") })
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("creator overwritten: %v", err)
	}
	id, err := s.Creator(ctx, 1, "creator-doc")
	if err != nil || id != "creator-user" {
		t.Fatalf("creator %q %v", id, err)
	}
	sentinel := errors.New("rollback")
	err = db.Transaction(func(tx *gorm.DB) error {
		if err := RecordCreator(ctx, tx, 1, "creator-rollback", "creator-user"); err != nil {
			return err
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatal(err)
	}
	if _, err := s.Creator(ctx, 1, "creator-rollback"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("rollback creator: %v", err)
	}
}
