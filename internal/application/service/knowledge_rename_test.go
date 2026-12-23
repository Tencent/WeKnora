package service

import (
	"context"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/access"
	werrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func renameTestContext() context.Context {
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))
	return (&access.KBAccess{
		KnowledgeBase:     &types.KnowledgeBase{ID: "kb-1", TenantID: 7},
		Caller:            types.CallerFromContext(ctx),
		EffectiveTenantID: 7,
		Permission:        types.OrgRoleEditor,
	}).Context(ctx)
}

func renameKnowledge(t *testing.T, record *types.Knowledge, title string) (*types.Knowledge, error) {
	t.Helper()
	record.ID = "knowledge-1"
	record.TenantID = 7
	record.KnowledgeBaseID = "kb-1"
	repo := &metadataUpdateKnowledgeRepo{knowledge: record}
	svc := &knowledgeService{repo: repo, kbService: metadataUpdateKBService{}}
	err := svc.UpdateKnowledge(renameTestContext(), &types.Knowledge{ID: "knowledge-1", Title: title})
	return repo.knowledge, err
}

func TestUpdateKnowledgeRenameSyncsFileName(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		record       types.Knowledge
		title        string
		wantTitle    string
		wantFileName string
	}{
		{
			name:         "file keeps its extension",
			record:       types.Knowledge{Type: "file", Title: "report.pdf", FileName: "report.pdf", FileType: "pdf"},
			title:        "Q3 财报",
			wantTitle:    "Q3 财报",
			wantFileName: "Q3 财报.pdf",
		},
		{
			name:         "extension typed by the user is not doubled",
			record:       types.Knowledge{Type: "file", Title: "report.pdf", FileName: "report.pdf"},
			title:        "final.PDF",
			wantTitle:    "final.PDF",
			wantFileName: "final.PDF",
		},
		{
			name:         "a different extension is kept as part of the name",
			record:       types.Knowledge{Type: "file", Title: "report.pdf", FileName: "report.pdf"},
			title:        "notes.docx",
			wantTitle:    "notes.docx",
			wantFileName: "notes.docx.pdf",
		},
		{
			name:         "dots inside the new name are kept",
			record:       types.Knowledge{Type: "file", Title: "a.md", FileName: "a.md"},
			title:        "v1.2 release notes",
			wantTitle:    "v1.2 release notes",
			wantFileName: "v1.2 release notes.md",
		},
		{
			name:         "file without an extension",
			record:       types.Knowledge{Type: "file", Title: "README", FileName: "README"},
			title:        "Overview",
			wantTitle:    "Overview",
			wantFileName: "Overview",
		},
		{
			name:         "surrounding whitespace is trimmed",
			record:       types.Knowledge{Type: "file", Title: "a.txt", FileName: "a.txt"},
			title:        "  spaced  ",
			wantTitle:    "spaced",
			wantFileName: "spaced.txt",
		},
		{
			name:         "file_url documents follow the same rule",
			record:       types.Knowledge{Type: "file_url", Title: "manual.pdf", FileName: "manual.pdf"},
			title:        "Install guide",
			wantTitle:    "Install guide",
			wantFileName: "Install guide.pdf",
		},
		{
			name:         "manual documents keep a .md file name",
			record:       types.Knowledge{Type: types.KnowledgeTypeManual, Title: "draft", FileName: "draft.md"},
			title:        "Onboarding",
			wantTitle:    "Onboarding",
			wantFileName: "Onboarding.md",
		},
		{
			name:         "url imports have no file name to rename",
			record:       types.Knowledge{Type: "url", Title: "Example Domain", Source: "https://example.com"},
			title:        "Example / Docs",
			wantTitle:    "Example / Docs",
			wantFileName: "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			record := tt.record
			got, err := renameKnowledge(t, &record, tt.title)
			require.NoError(t, err)
			require.Equal(t, tt.wantTitle, got.Title)
			require.Equal(t, tt.wantFileName, got.FileName)
			require.Equal(t, tt.record.FileType, got.FileType, "file type must not change")
		})
	}
}

func TestUpdateKnowledgeRenameRejectsInvalidTitles(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		title string
	}{
		{name: "whitespace only", title: "   "},
		{name: "control character", title: "bad\x00name"},
		{name: "script tag", title: "<script>alert(1)</script>"},
		{name: "slash", title: "a/b"},
		{name: "backslash", title: `a\b`},
		{name: "too long", title: strings.Repeat("文", 256)},
		{name: "too long once the extension is added", title: strings.Repeat("a", 252)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			record := &types.Knowledge{Type: "file", Title: "report.pdf", FileName: "report.pdf"}
			got, err := renameKnowledge(t, record, tt.title)
			require.Error(t, err)
			var appErr *werrors.AppError
			require.ErrorAs(t, err, &appErr)
			require.Equal(t, 400, appErr.HTTPCode)
			require.Equal(t, "report.pdf", got.Title)
			require.Equal(t, "report.pdf", got.FileName)
		})
	}
}

func TestUpdateKnowledgeRenameAcceptsMaxLength(t *testing.T) {
	t.Parallel()
	title := strings.Repeat("a", 251)
	got, err := renameKnowledge(t, &types.Knowledge{Type: "file", FileName: "r.pdf", Title: "r.pdf"}, title)
	require.NoError(t, err)
	require.Equal(t, title+".pdf", got.FileName)
	require.Len(t, got.FileName, 255)
}

func TestUpdateKnowledgeWithoutTitleKeepsFileName(t *testing.T) {
	t.Parallel()
	record := &types.Knowledge{
		ID: "knowledge-1", TenantID: 7, KnowledgeBaseID: "kb-1",
		Type: "file", Title: "report.pdf", FileName: "report.pdf",
	}
	repo := &metadataUpdateKnowledgeRepo{knowledge: record}
	svc := &knowledgeService{repo: repo, kbService: metadataUpdateKBService{}}
	err := svc.UpdateKnowledge(renameTestContext(), &types.Knowledge{
		ID: "knowledge-1", DescriptionSpecified: true, Description: "summary",
	})
	require.NoError(t, err)
	require.Equal(t, "report.pdf", repo.knowledge.Title)
	require.Equal(t, "report.pdf", repo.knowledge.FileName)
}
