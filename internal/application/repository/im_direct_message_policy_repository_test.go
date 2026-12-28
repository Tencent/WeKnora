package repository

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newDirectPolicyTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&types.IMDirectMessagePolicy{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestIMDirectMessagePolicyRepository(t *testing.T) {
	ctx := context.Background()
	repo := NewIMDirectMessagePolicyRepository(newDirectPolicyTestDB(t))

	row, err := repo.GetByTenant(ctx, 7)
	if err != nil || row != nil {
		t.Fatalf("GetByTenant() = %+v, %v; want no row", row, err)
	}

	if err := repo.Upsert(ctx, 7, true, `["ou_a"]`); err != nil {
		t.Fatal(err)
	}
	row, err = repo.GetByTenant(ctx, 7)
	if err != nil || row == nil || !row.Enabled || row.AllowedOpenIDs != `["ou_a"]` {
		t.Fatalf("GetByTenant() = %+v, %v", row, err)
	}

	if err := repo.Upsert(ctx, 7, false, `["ou_b"]`); err != nil {
		t.Fatal(err)
	}
	row, err = repo.GetByTenant(ctx, 7)
	if err != nil || row == nil || row.Enabled || row.AllowedOpenIDs != `["ou_b"]` {
		t.Fatalf("upsert did not replace the policy: %+v, %v", row, err)
	}

	rows, err := repo.ListByTenant(ctx, 7)
	if err != nil || len(rows) != 1 {
		t.Fatalf("ListByTenant() = %+v, %v; want one row", rows, err)
	}

	if err := repo.Delete(ctx, 7); err != nil {
		t.Fatal(err)
	}
	row, err = repo.GetByTenant(ctx, 7)
	if err != nil || row != nil {
		t.Fatalf("GetByTenant() after delete = %+v, %v; want no row", row, err)
	}
}

func TestIMDirectMessagePolicyTenantIsolation(t *testing.T) {
	ctx := context.Background()
	repo := NewIMDirectMessagePolicyRepository(newDirectPolicyTestDB(t))

	if err := repo.Upsert(ctx, 7, true, `["ou_a"]`); err != nil {
		t.Fatal(err)
	}
	if err := repo.Upsert(ctx, 8, false, `[]`); err != nil {
		t.Fatal(err)
	}

	row7, err := repo.GetByTenant(ctx, 7)
	if err != nil || row7 == nil || !row7.Enabled {
		t.Fatalf("tenant 7 policy = %+v, %v", row7, err)
	}
	row8, err := repo.GetByTenant(ctx, 8)
	if err != nil || row8 == nil || row8.Enabled {
		t.Fatalf("tenant 8 policy = %+v, %v", row8, err)
	}
}
