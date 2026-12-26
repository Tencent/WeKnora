package service

import (
	"context"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	werrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Tag names are stored in knowledge_tags.name (varchar(128)). An over-limit
// name must fail as a validation error before any database access instead of
// surfacing SQLSTATE 22001 as a 500.

func TestCreateTag_RejectsNameOverColumnLimit(t *testing.T) {
	svc := &knowledgeTagService{}
	name := strings.Repeat("标", types.MaxTagNameRunes+1)
	tag, err := svc.CreateTag(context.Background(), "kb-1", name, "", 0)
	require.Error(t, err)
	assert.Nil(t, tag)
	var appErr *werrors.AppError
	require.ErrorAs(t, err, &appErr)
	assert.Equal(t, 400, appErr.HTTPCode)
	assert.Contains(t, appErr.Message, "128")
}

func TestUpdateTag_RejectsNameOverColumnLimit(t *testing.T) {
	svc := &knowledgeTagService{}
	name := strings.Repeat("t", types.MaxTagNameRunes+1)
	tag, err := svc.UpdateTag(context.Background(), "tag-1", &name, nil, nil)
	require.Error(t, err)
	assert.Nil(t, tag)
	var appErr *werrors.AppError
	require.ErrorAs(t, err, &appErr)
	assert.Equal(t, 400, appErr.HTTPCode)
	assert.Contains(t, appErr.Message, "128")
}

// Wiki folders store a materialized path in wiki_folders.path
// (varchar(1024)) and each name in wiki_folders.name (varchar(255)). The
// guards must reject over-limit values before the first write so a rename
// cannot leave a partially rewritten subtree.

type folderLengthRepo struct {
	interfaces.WikiPageRepository

	parent   *types.WikiFolder
	folders  []*types.WikiFolder
	childErr error
	inserts  int
	updates  int
}

func (r *folderLengthRepo) GetFolderByID(_ context.Context, _ string, id string) (*types.WikiFolder, error) {
	for _, f := range r.folders {
		if f.ID == id {
			return f, nil
		}
	}
	if r.parent != nil && r.parent.ID == id {
		return r.parent, nil
	}
	return nil, repository.ErrWikiFolderNotFound
}

func (r *folderLengthRepo) GetChildFolderByName(
	_ context.Context, _ string, _ string, _ string,
) (*types.WikiFolder, error) {
	if r.childErr != nil {
		return nil, r.childErr
	}
	return nil, repository.ErrWikiFolderNotFound
}

func (r *folderLengthRepo) ListAllFolders(_ context.Context, _ string) ([]*types.WikiFolder, error) {
	return r.folders, nil
}

func (r *folderLengthRepo) CreateFolder(_ context.Context, _ *types.WikiFolder) error {
	r.inserts++
	return nil
}

func (r *folderLengthRepo) UpdateFolder(_ context.Context, _ *types.WikiFolder) error {
	r.updates++
	return nil
}

func TestCreateFolder_RejectsNameOverColumnLimit(t *testing.T) {
	svc := &wikiPageService{}
	name := strings.Repeat("n", types.MaxNameRunes+1)
	folder, err := svc.CreateFolder(context.Background(), "kb-1", 7, types.WikiFolderRootID, name)
	require.Error(t, err)
	assert.Nil(t, folder)
	var appErr *werrors.AppError
	require.ErrorAs(t, err, &appErr)
	assert.Equal(t, 400, appErr.HTTPCode)
	assert.Contains(t, appErr.Message, "255")
}

func TestCreateFolder_RejectsComposedPathOverColumnLimit(t *testing.T) {
	repo := &folderLengthRepo{
		parent: &types.WikiFolder{
			ID:   "parent-1",
			Path: strings.Repeat("p", 1000),
		},
	}
	svc := &wikiPageService{repo: repo}
	folder, err := svc.CreateFolder(context.Background(), "kb-1", 7, "parent-1", strings.Repeat("n", 30))
	require.Error(t, err)
	assert.Nil(t, folder)
	var appErr *werrors.AppError
	require.ErrorAs(t, err, &appErr)
	assert.Equal(t, 400, appErr.HTTPCode)
	assert.Contains(t, appErr.Message, "1024")
	assert.Zero(t, repo.inserts, "no folder may be inserted when the composed path overflows")
}

func TestRenameOrMoveFolder_RejectsDescendantPathOverflowBeforeWrites(t *testing.T) {
	oldPath := "old"
	repo := &folderLengthRepo{
		parent: &types.WikiFolder{
			ID:   "new-parent",
			Path: strings.Repeat("q", 100),
		},
		folders: []*types.WikiFolder{
			{ID: "folder-1", Name: "old", Path: oldPath, ParentID: types.WikiFolderRootID},
			{ID: "child-1", Name: "child", Path: oldPath + "/" + strings.Repeat("c", 950), ParentID: "folder-1"},
		},
	}
	svc := &wikiPageService{repo: repo}
	// The new path itself fits (100 + 1 + 50), but the descendant path would
	// become 100 + 1 + 50 + 1 + 950 > 1024.
	folder, err := svc.RenameOrMoveFolder(
		context.Background(), "kb-1", "folder-1", strings.Repeat("n", 50), "new-parent", true,
	)
	require.Error(t, err)
	assert.Nil(t, folder)
	var appErr *werrors.AppError
	require.ErrorAs(t, err, &appErr)
	assert.Equal(t, 400, appErr.HTTPCode)
	assert.Contains(t, appErr.Message, "1024")
	assert.Zero(t, repo.updates, "a rejecting rename must not rewrite any folder row")
}

func TestFindOrCreateFolderPath_RejectsOverLongSegment(t *testing.T) {
	repo := &folderLengthRepo{}
	svc := &wikiPageService{repo: repo}
	id, clean, err := svc.FindOrCreateFolderPath(
		context.Background(), "kb-1", 7, []string{strings.Repeat("s", 300)},
	)
	require.Error(t, err)
	assert.Empty(t, id)
	assert.Empty(t, clean)
	var appErr *werrors.AppError
	require.ErrorAs(t, err, &appErr)
	assert.Equal(t, 400, appErr.HTTPCode)
	assert.Zero(t, repo.inserts)
}
