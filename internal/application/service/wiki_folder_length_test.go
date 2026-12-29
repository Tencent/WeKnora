package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestWikiFolderWritesRejectValuesOverColumnWidth(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&types.WikiFolder{}, &types.WikiPage{}, &types.WikiPageRevision{}))

	ctx := context.Background()
	repo := repository.NewWikiPageRepository(db)
	svc := NewWikiPageService(repo, nil, nil, nil, nil, nil)

	requireBadRequest := func(err error, want string) {
		t.Helper()
		require.Error(t, err)
		var appErr *apperrors.AppError
		require.True(t, errors.As(err, &appErr), "expected an app error, got %T: %v", err, err)
		require.Equal(t, http.StatusBadRequest, appErr.HTTPCode)
		require.Contains(t, appErr.Message, want)
	}

	// Creation rejects a name wider than wiki_folders.name before writing.
	_, err = svc.CreateFolder(ctx, "kb", 1, types.WikiFolderRootID,
		strings.Repeat("a", types.MaxWikiFolderNameRunes+1))
	requireBadRequest(err, fmt.Sprintf("%d", types.MaxWikiFolderNameRunes))
	folders, err := repo.ListAllFolders(ctx, "kb")
	require.NoError(t, err)
	require.Empty(t, folders)

	// Build X(200) > Y(250), and a separate branch ending at a 803-character leaf.
	x, err := svc.CreateFolder(ctx, "kb", 1, types.WikiFolderRootID, strings.Repeat("x", 200))
	require.NoError(t, err)
	y, err := svc.CreateFolder(ctx, "kb", 1, x.ID, strings.Repeat("y", 250))
	require.NoError(t, err)

	parentID := types.WikiFolderRootID
	leafPath := ""
	for i := 0; i < 4; i++ {
		leaf, err := svc.CreateFolder(ctx, "kb", 1, parentID, strings.Repeat(fmt.Sprintf("%d", i), 200))
		require.NoError(t, err)
		parentID = leaf.ID
		leafPath = leaf.Path
	}
	require.Len(t, []rune(leafPath), 803)

	// Moving X under the leaf keeps X's own path at 1004 characters, but Y would
	// reach 1255. The whole move must be rejected without touching either row.
	_, err = svc.RenameOrMoveFolder(ctx, "kb", x.ID, "", parentID, true)
	requireBadRequest(err, fmt.Sprintf("%d", types.MaxWikiFolderPathRunes))

	storedX, err := repo.GetFolderByID(ctx, "kb", x.ID)
	require.NoError(t, err)
	require.Equal(t, types.WikiFolderRootID, storedX.ParentID)
	require.Equal(t, x.Path, storedX.Path)
	require.Equal(t, x.Depth, storedX.Depth)
	storedY, err := repo.GetFolderByID(ctx, "kb", y.ID)
	require.NoError(t, err)
	require.Equal(t, x.ID, storedY.ParentID)
	require.Equal(t, y.Path, storedY.Path)
	require.Equal(t, y.Depth, storedY.Depth)

	// Creating a child directly under the deep leaf is rejected when the
	// composed path, not the segment, overflows.
	_, err = svc.CreateFolder(ctx, "kb", 1, parentID, strings.Repeat("z", 221))
	requireBadRequest(err, fmt.Sprintf("%d", types.MaxWikiFolderPathRunes))

	// Renaming an existing folder to a 256-character name is rejected too.
	_, err = svc.RenameOrMoveFolder(ctx, "kb", y.ID,
		strings.Repeat("n", types.MaxWikiFolderNameRunes+1), "", false)
	requireBadRequest(err, fmt.Sprintf("%d", types.MaxWikiFolderNameRunes))
}
