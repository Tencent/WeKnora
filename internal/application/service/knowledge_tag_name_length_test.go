package service

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/application/repository"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestKnowledgeTagNameRejectsValuesOverColumnWidth(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&types.KnowledgeTag{}))

	kb := &types.KnowledgeBase{ID: "kb-tag-name", TenantID: 7, Type: types.KnowledgeBaseTypeFAQ}
	svc := &knowledgeTagService{
		kbService: &writeKBLookup{kb: kb},
		repo:      repository.NewKnowledgeTagRepository(db),
	}
	ctx, err := access.WithKBTaskWrite(context.Background(), kb, kb.TenantID)
	require.NoError(t, err)
	ctx = context.WithValue(ctx, types.TenantIDContextKey, kb.TenantID)

	atLimit := strings.Repeat("标", types.MaxKnowledgeTagNameRunes)
	created, err := svc.CreateTag(ctx, kb.ID, atLimit, "", 0)
	require.NoError(t, err, "a %d-character tag name must be accepted", types.MaxKnowledgeTagNameRunes)

	oversized := atLimit + "签"
	_, err = svc.CreateTag(ctx, kb.ID, oversized, "", 0)
	var appErr *apperrors.AppError
	require.ErrorAs(t, err, &appErr)
	require.Equal(t, http.StatusBadRequest, appErr.HTTPCode)
	require.Contains(t, appErr.Message, fmt.Sprintf("%d", types.MaxKnowledgeTagNameRunes))

	_, err = svc.UpdateTag(ctx, created.ID, &oversized, nil, nil)
	appErr = nil
	require.ErrorAs(t, err, &appErr)
	require.Equal(t, http.StatusBadRequest, appErr.HTTPCode)
	require.Contains(t, appErr.Message, fmt.Sprintf("%d", types.MaxKnowledgeTagNameRunes))

	stored, err := svc.repo.GetByID(ctx, kb.TenantID, created.ID)
	require.NoError(t, err)
	require.Equal(t, atLimit, stored.Name, "a rejected rename must leave the stored name unchanged")
}
