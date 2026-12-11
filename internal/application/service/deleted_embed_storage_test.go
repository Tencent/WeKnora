package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	files "github.com/Tencent/WeKnora/internal/application/service/file"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// Use the real SQLite repositories, catalog and filesystem: success must mean
// the stored bytes disappeared, not merely that a delete stub was called.
func TestDeletedEmbedStorageSweepReclaimsBytesAndProtectsSharedFiles(t *testing.T) {
	catalog, db := newResourceCatalogForTest(t)
	require.NoError(t, db.AutoMigrate(&types.Session{}, &types.Message{}, &types.MessageArtifactRecord{}))
	ctx := types.WithExecutionTenant(t.Context(), 7)
	repo := repository.NewMessageRepository(db)
	disk := files.NewLocalFileService(t.TempDir(), "")
	fs := files.NewResourceCatalogFileService(disk, catalog)
	var paths []string
	var refs []string
	for i, name := range []string{"exclusive", "fork", "knowledge", "foreign", "live", "missing"} {
		ref, err := fs.SaveBytes(ctx, []byte(name), 7, name+".txt", false)
		require.NoError(t, err)
		refs = append(refs, ref)
		path, _, err := catalog.ResolvePath(ctx, ref)
		require.NoError(t, err)
		paths = append(paths, path)
		if name == "missing" {
			require.NoError(t, disk.DeleteFile(ctx, path))
		}
		session := &types.Session{ID: name, TenantID: 7, OwnerAuthSource: types.AuthSourceEmbed}
		if name != "live" {
			session.DeletedAt = gorm.DeletedAt{Time: time.Now(), Valid: true}
		}
		if name == "foreign" {
			session.TenantID = 8
		}
		require.NoError(t, db.Session(&gorm.Session{SkipHooks: true}).Create(session).Error)
		require.NoError(t, db.Create(&types.Message{ID: name, SessionID: name, Role: "assistant"}).Error)
		require.NoError(t, db.Create(&types.MessageArtifactRecord{
			ID: fmt.Sprint(i), SessionID: name, MessageID: name, URL: ref,
		}).Error)
		require.NoError(t, catalog.Bind(ctx, ref, types.ResourceOwnerMessage, name, "artifact"))
		if name == "knowledge" {
			require.NoError(t, catalog.Bind(ctx, ref, types.ResourceOwnerKnowledge, "kb-document", "source_file"))
		}
		if name == "fork" {
			require.NoError(t, db.Session(&gorm.Session{SkipHooks: true}).
				Create(&types.Session{ID: "fork-copy", TenantID: 7}).Error)
			require.NoError(t, db.Create(&types.Message{
				ID: "fork-copy", SessionID: "fork-copy", Role: "assistant",
			}).Error)
			require.NoError(t, db.Create(&types.MessageArtifactRecord{
				ID: "fork-copy", SessionID: "fork-copy", MessageID: "fork-copy", URL: ref,
			}).Error)
		}
	}
	cleaner := NewDeletedEmbedStorageCleaner(repo, &messageService{messageRepo: repo}, catalog, fs, nil, nil)
	require.NoError(t, cleaner.Sweep(t.Context()))
	for i := range refs {
		r, err := disk.GetFile(ctx, paths[i])
		if i == 0 || i == 5 {
			require.ErrorIs(t, err, os.ErrNotExist)
			continue
		}
		require.NoError(t, err)
		require.NoError(t, r.Close())
	}
	// A retained fork becomes reclaimable once its final row is tombstoned.
	require.NoError(t, db.Model(&types.MessageArtifactRecord{}).Where("id = ?", "fork-copy").
		Update("deleted_at", time.Now()).Error)
	require.NoError(t, cleaner.Sweep(t.Context()))
	_, err := disk.GetFile(ctx, paths[1])
	require.ErrorIs(t, err, os.ErrNotExist)
	require.NoError(t, cleaner.Sweep(t.Context()), "repeated collection is idempotent")
}

type sweepSessionsRepo struct {
	interfaces.MessageRepository
	sessions []*types.Session
	cursors  []string
	err      error
}

func (r *sweepSessionsRepo) ListDeletedEmbedSessions(
	_ context.Context, after string, limit int,
) ([]*types.Session, error) {
	r.cursors = append(r.cursors, after)
	if r.err != nil {
		return nil, r.err
	}
	var out []*types.Session
	for _, s := range r.sessions {
		if s.ID > after {
			out = append(out, s)
			if len(out) == limit {
				break
			}
		}
	}
	return out, nil
}

type sweepMessages struct {
	interfaces.MessageService
	calls []string
	fail  bool
}

func (s *sweepMessages) PrepareDeletedEmbedArtifacts(
	ctx context.Context, id string, _ types.ArtifactPurgeCursor,
) (*types.ArtifactPurgePage, error) {
	s.calls = append(s.calls, fmt.Sprintf("%d:%s", types.MustTenantIDFromContext(ctx), id))
	if s.fail {
		return nil, errors.New("database unavailable")
	}
	return &types.ArtifactPurgePage{}, nil
}

func TestDeletedEmbedStorageSweepBoundsWorkAndRetriesAfterWrap(t *testing.T) {
	repo := &sweepSessionsRepo{}
	for i := range 51 {
		repo.sessions = append(repo.sessions, &types.Session{ID: fmt.Sprintf("s%03d", i), TenantID: 7})
	}
	messages := &sweepMessages{fail: true}
	cleaner := NewDeletedEmbedStorageCleaner(repo, messages, nil, nil, nil, nil)
	require.Error(t, cleaner.Sweep(t.Context()))
	require.Len(t, messages.calls, 50)
	messages.fail = false
	require.NoError(t, cleaner.Sweep(t.Context()))
	require.Len(t, messages.calls, 51)
	require.NoError(t, cleaner.Sweep(t.Context()))
	require.Equal(t, []string{"", "s049", ""}, repo.cursors)
	require.Equal(t, "7:s000", messages.calls[51])
	repo.err = errors.New("offline")
	require.ErrorIs(t, cleaner.Sweep(t.Context()), repo.err)
}

type failedSweepCatalog struct{ interfaces.ResourceCatalog }

func (failedSweepCatalog) ResolvePath(context.Context, string) (string, *types.StoredResource, error) {
	return "", nil, errors.New("catalog offline")
}

type pagedSweepMessages struct {
	interfaces.MessageService
	cursors []types.ArtifactPurgeCursor
}

func (s *pagedSweepMessages) PrepareDeletedEmbedArtifacts(
	_ context.Context, _ string, after types.ArtifactPurgeCursor,
) (*types.ArtifactPurgePage, error) {
	s.cursors = append(s.cursors, after)
	if after.MessageID != "" {
		return &types.ArtifactPurgePage{}, nil
	}
	return &types.ArtifactPurgePage{
		Next: &types.ArtifactPurgeCursor{MessageID: "next"},
		Candidates: []types.ArtifactPurgeCandidate{{ArtifactBlobRef: types.ArtifactBlobRef{
			URL: types.BuildResourcePath("abcdefghijklmnopqrstuv"), MessageIDs: []string{"m"},
		}}},
	}, nil
}

func TestDeletedEmbedStorageSweepContinuesPagesAfterStorageFailure(t *testing.T) {
	repo := &sweepSessionsRepo{sessions: []*types.Session{{ID: "s", TenantID: 7}}}
	messages := &pagedSweepMessages{}
	cleaner := NewDeletedEmbedStorageCleaner(repo, messages, failedSweepCatalog{}, nil, nil, nil)
	require.Error(t, cleaner.Sweep(t.Context()))
	require.Len(t, messages.cursors, 2, "a failed object must not starve subsequent pages")
	require.Equal(t, "next", messages.cursors[1].MessageID)
	require.Error(t, cleaner.Sweep(t.Context()))
	require.Empty(t, messages.cursors[2].MessageID, "retry must restart from durable tombstones")
}
