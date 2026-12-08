package router

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	files "github.com/Tencent/WeKnora/internal/application/service/file"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

type documentShareTestUsers struct{ interfaces.UserService }

func (documentShareTestUsers) ValidateToken(_ context.Context, token string) (*types.User, uint64, error) {
	switch token {
	case "issuer", "outsider":
		return &types.User{ID: token, TenantID: 1, IsActive: true}, 1, nil
	case "recipient":
		return &types.User{ID: token, IsActive: true}, 0, nil
	default:
		return nil, 0, fmt.Errorf("invalid session")
	}
}

type documentShareTestMembers struct {
	interfaces.TenantMemberService
	repo interfaces.TenantMemberRepository
}

func (m documentShareTestMembers) GetMembership(ctx context.Context, user string, tenant uint64) (*types.TenantMember, error) {
	return m.repo.Get(ctx, user, tenant)
}

func (m documentShareTestMembers) ListByUser(ctx context.Context, user string) ([]*types.TenantMember, error) {
	return m.repo.ListByUser(ctx, user)
}

type documentShareTestKBs struct {
	interfaces.KnowledgeBaseService
	repo interfaces.KnowledgeBaseRepository
}

func (s documentShareTestKBs) GetKnowledgeBaseByID(ctx context.Context, id string) (*types.KnowledgeBase, error) {
	return s.repo.GetKnowledgeBaseByID(ctx, id)
}

func (s documentShareTestKBs) GetKnowledgeBaseByIDOnly(ctx context.Context, id string) (*types.KnowledgeBase, error) {
	return s.repo.GetKnowledgeBaseByID(ctx, id)
}

func TestDocumentShareLinkRoutes(t *testing.T) {
	t.Run("SQLite", func(t *testing.T) {
		dsn := "file:" + filepath.Join(t.TempDir(), "links.db") + "?_foreign_keys=on"
		testDocumentShareLinkRoutes(t, sqlite.Open(dsn), "sqlite/000057")
	})
	t.Run("PostgreSQL", func(t *testing.T) {
		dsn := os.Getenv("WEKNORA_DOCUMENT_SHARE_TEST_POSTGRES_DSN")
		if dsn == "" {
			t.Skip("set WEKNORA_DOCUMENT_SHARE_TEST_POSTGRES_DSN to test PostgreSQL")
		}
		pgConfig, err := pgx.ParseConfig(dsn)
		require.NoError(t, err)
		admin := stdlib.OpenDB(*pgConfig)
		t.Cleanup(func() { require.NoError(t, admin.Close()) })
		schema := "document_links_" + strings.ReplaceAll(uuid.NewString(), "-", "")
		_, err = admin.Exec("CREATE SCHEMA " + schema)
		require.NoError(t, err)
		t.Cleanup(func() {
			_, err := admin.Exec("DROP SCHEMA " + schema + " CASCADE")
			require.NoError(t, err)
		})
		pgConfig.RuntimeParams["search_path"] = schema
		conn := stdlib.OpenDB(*pgConfig)
		t.Cleanup(func() { require.NoError(t, conn.Close()) })
		testDocumentShareLinkRoutes(t, postgres.New(postgres.Config{Conn: conn}), "versioned/000141")
	})
}

func testDocumentShareLinkRoutes(t *testing.T, dialect gorm.Dialector, migration string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(dialect, &gorm.Config{Logger: gormlogger.Default.LogMode(gormlogger.Silent)})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })

	exec := func(query string, args ...any) { t.Helper(); require.NoError(t, db.Exec(query, args...).Error) }
	for _, statement := range []string{
		"CREATE TABLE tenants (id bigint PRIMARY KEY, deleted_at timestamp)",
		"CREATE TABLE users (id varchar(36) PRIMARY KEY, email varchar(255), is_active boolean, deleted_at timestamp)",
		"CREATE TABLE tenant_members (id bigint PRIMARY KEY, tenant_id bigint, user_id varchar(36), status text, role text, joined_at timestamp, deleted_at timestamp)",
		"CREATE TABLE knowledge_bases (id varchar(36) PRIMARY KEY, tenant_id bigint, creator_id varchar(36), deleted_at timestamp)",
		"CREATE TABLE knowledges (id varchar(36) PRIMARY KEY, tenant_id bigint, knowledge_base_id varchar(36), title text, type text, file_name text, file_type text, file_path text, file_hash text, source text, metadata text, deleted_at timestamp)",
		"CREATE TABLE chunks (id varchar(36) PRIMARY KEY, tenant_id bigint, knowledge_base_id varchar(36), knowledge_id varchar(36), chunk_type text, chunk_index integer, status integer, content text, source_locators text, deleted_at timestamp)",
		"INSERT INTO tenants (id) VALUES (1)",
		"INSERT INTO users (id, email, is_active) VALUES ('issuer','issuer@example.com',true), ('recipient','member@example.com',true), ('outsider','outsider@example.com',true), ('inactive','inactive@example.com',false)",
		"INSERT INTO tenant_members (id, tenant_id, user_id, status, role) VALUES (1,1,'issuer','active','contributor'), (2,1,'outsider','active','admin')",
		"INSERT INTO knowledge_bases (id, tenant_id, creator_id) VALUES ('library',1,'issuer'), ('neighbor-library',1,'issuer')",
		`INSERT INTO knowledges (id, tenant_id, knowledge_base_id, title, type, file_name, file_type, file_path, file_hash, source, metadata) VALUES
			('doc',1,'library','Shared document','file','original.txt','txt','local://original.txt','original-hash','private-source','{"internal":"private-value"}'),
			('neighbor',1,'library','Unshared document','file','neighbor.txt','txt','local://neighbor.txt','','','{}')`,
		`INSERT INTO chunks (id, tenant_id, knowledge_base_id, knowledge_id, chunk_type, chunk_index, status, content, source_locators) VALUES
			('chunk',1,'library','doc','text',0,2,'Shared body','[{"type":"pdf","page":2,"source_id":"internal-locator","source_hash":"original-hash"},{"type":"pdf","page":9,"source_hash":"old"}]'),
			('neighbor-chunk',1,'library','neighbor','text',0,2,'Unshared body',NULL),
			('summary',1,'library','doc','summary',1,2,'Private summary',NULL)`,
	} {
		exec(statement)
	}

	migrate := func(direction string) {
		t.Helper()
		body, err := os.ReadFile(filepath.Join("..", "..", "migrations", migration+"_document_share_links."+direction+".sql"))
		require.NoError(t, err)
		exec(string(body))
	}
	migrate("up")
	local := t.TempDir()
	t.Setenv("LOCAL_STORAGE_BASE_DIR", local)
	require.NoError(t, os.WriteFile(filepath.Join(local, "original.txt"), []byte("original document bytes"), 0o600))
	knowledgeRepo := repository.NewKnowledgeRepository(db)
	kbRepo := repository.NewKnowledgeBaseRepository(db)
	kbs := documentShareTestKBs{repo: kbRepo}
	chunkRepo := repository.NewChunkRepository(db)
	chunks := service.NewChunkService(chunkRepo, knowledgeRepo, kbRepo, nil, nil, nil, nil, nil)
	tenantRepo := repository.NewTenantRepository(db)
	tenants := service.NewTenantService(tenantRepo, nil, nil)
	knowledge, err := service.NewKnowledgeService(nil, knowledgeRepo, nil, kbs, tenantRepo, tenants,
		chunks, chunkRepo, nil, nil, files.NewLocalFileService(local, ""), nil, nil,
		nil, nil, nil, nil, nil, nil, nil, nil,
		nil, nil, nil, nil, nil, nil)
	require.NoError(t, err)
	repo := repository.NewDocumentShareLinkRepository(db)
	links := handler.NewDocumentShareLinkHandler(service.NewDocumentShareLinkService(repo, knowledge, kbs, nil, chunks, tenants))
	r := NewRouter(RouterParams{
		Config: &config.Config{Tenant: &config.TenantConfig{}}, SystemHandler: &handler.SystemHandler{},
		TenantService: tenants, UserService: documentShareTestUsers{},
		TenantMemberService:      documentShareTestMembers{repo: repository.NewTenantMemberRepository(db)},
		DocumentShareLinkHandler: links,
	})

	const owner = "/api/v1/document-share-links"
	const public = "/api/v1/public/document-share-links"
	call := func(method, path, jwt, body string, headerTokens ...string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if jwt != "" {
			req.Header.Set("Authorization", "Bearer "+jwt)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		for _, value := range headerTokens {
			req.Header.Add(handler.DocumentShareLinkHeader, value)
		}
		if strings.HasSuffix(path, "/preview") {
			req.Header.Set("Range", "bytes=0-7")
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	status := func(w *httptest.ResponseRecorder, expected int) {
		t.Helper()
		require.Equal(t, expected, w.Code, w.Body.String())
	}
	issue := func(payload string) types.DocumentShareLinkIssueResult {
		t.Helper()
		w := call(http.MethodPost, owner, "issuer", payload)
		status(w, http.StatusCreated)
		var envelope struct {
			Data types.DocumentShareLinkIssueResult
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &envelope))
		require.Regexp(t, `^dls_[A-Za-z0-9_-]{43}$`, envelope.Data.Token)
		require.Equal(t, "doc", envelope.Data.KnowledgeID)
		require.Equal(t, "library", envelope.Data.KnowledgeBaseID)
		require.Equal(t, 7*24*time.Hour, envelope.Data.ExpiresAt.Sub(envelope.Data.CreatedAt))
		return envelope.Data
	}
	redeem := func(path, jwt, token string) *httptest.ResponseRecorder {
		return call(http.MethodPost, path+"/redeem", jwt, fmt.Sprintf(`{"token":%q}`, token))
	}

	status(call(http.MethodGet, owner+"/capabilities", "", ""), 401)
	status(call(http.MethodGet, owner+"/capabilities", "recipient", ""), 200)
	status(call(http.MethodPost, owner, "outsider", `{"knowledge_id":"doc"}`), 403)
	status(call(http.MethodPost, owner, "issuer", `{"knowledge_id":"doc","recipient_email":"inactive@example.com"}`), 400)
	original := issue(`{"knowledge_id":"doc"}`)
	named := issue(`{"knowledge_id":"doc","recipient_email":"MEMBER@example.com"}`)
	require.Equal(t, "MEMBER@example.com", named.RecipientEmail)

	var stored types.DocumentShareLink
	require.NoError(t, db.First(&stored, "id = ?", named.ID).Error)
	require.Len(t, stored.TokenHash, 64)
	require.NotEqual(t, named.Token, stored.TokenHash)
	require.NotNil(t, stored.RecipientUserID)
	require.Equal(t, "recipient", *stored.RecipientUserID)

	w := redeem(public, "", original.Token)
	status(w, 200)
	require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
	require.NotContains(t, w.Body.String(), "private-source")
	require.NotContains(t, w.Body.String(), "private-value")
	require.NotContains(t, w.Body.String(), "local://")
	var receipt struct {
		Data types.DocumentShareLinkReadResult
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &receipt))
	require.Equal(t, "doc", receipt.Data.Document.ID)
	require.Equal(t, "doc", receipt.Data.KnowledgeID)
	require.Equal(t, "library", receipt.Data.KnowledgeBaseID)

	w = call(http.MethodGet, public+"/chunks?knowledge_id=neighbor&page=1&page_size=12", "", "", original.Token)
	status(w, 200)
	var page struct {
		Data  []types.SharedDocumentChunk
		Total int
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &page))
	require.Equal(t, 1, page.Total)
	require.Len(t, page.Data, 1)
	require.Equal(t, "doc", page.Data[0].KnowledgeID)
	require.Equal(t, "text", page.Data[0].ChunkType)
	require.Equal(t, "Shared body", page.Data[0].Content)
	require.Len(t, page.Data[0].SourceLocators, 1)
	require.Equal(t, 2, page.Data[0].SourceLocators[0].Page)
	require.NotContains(t, w.Body.String(), "internal-locator")
	require.NotContains(t, w.Body.String(), "original-hash")

	w = call(http.MethodGet, public+"/preview", "", "", original.Token)
	status(w, 206)
	require.Equal(t, "original", w.Body.String())
	require.Equal(t, "bytes 0-7/23", w.Header().Get("Content-Range"))
	status(call(http.MethodGet, public+"/chunks", "", "", original.Token, named.Token), 404)
	status(call(http.MethodPost, public+"/redeem", "", fmt.Sprintf(`{"token":%q,"token":%q}`, original.Token, named.Token)), 400)
	status(call(http.MethodGet, public+"/chunks?token="+original.Token, "", ""), 404)
	status(call(http.MethodGet, "/api/v1/knowledge-bases/library", "", "", original.Token), 401)
	status(call(http.MethodGet, "/api/v1/agents", "", "", original.Token), 401)

	status(redeem(public, "", named.Token), 401)
	status(call(http.MethodGet, public+"/chunks", "", "", named.Token), 401)
	status(call(http.MethodGet, public+"/preview", "", "", named.Token), 401)
	status(redeem(owner, "outsider", named.Token), 404)
	exec("UPDATE users SET email = 'renamed@example.com' WHERE id = 'recipient'")
	status(redeem(owner, "recipient", named.Token), 200)
	status(call(http.MethodGet, owner+"/chunks", "recipient", "", named.Token), 200)

	for n := 0; n < 49; n++ {
		issue(`{"knowledge_id":"doc"}`)
	}
	w = call(http.MethodGet, owner, "issuer", "")
	status(w, 200)
	var listing struct{ Data []types.DocumentShareLink }
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &listing))
	require.Len(t, listing.Data, 50)
	require.NotContains(t, w.Body.String(), "dls_")
	w = call(http.MethodGet, owner+"?knowledge_id=doc", "issuer", "")
	status(w, 200)
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &listing))
	require.Len(t, listing.Data, 51)
	require.JSONEq(t, `{"success":true,"data":[]}`, call(http.MethodGet, owner, "outsider", "").Body.String())
	status(call(http.MethodDelete, owner+"/"+original.ID, "outsider", ""), 404)

	status(call(http.MethodDelete, owner+"/"+original.ID, "issuer", ""), 204)
	status(redeem(public, "", original.Token), 404)
	status(call(http.MethodGet, public+"/preview", "", "", original.Token), 404)
	exec("UPDATE document_share_links SET created_at = ?, expires_at = ? WHERE id = ?",
		time.Now().UTC().Add(-8*24*time.Hour), time.Now().UTC().Add(-24*time.Hour), original.ID)
	exec("UPDATE document_share_links SET revoked_at = NULL WHERE id = ?", original.ID)
	status(redeem(public, "", original.Token), 404)

	valid := issue(`{"knowledge_id":"doc"}`)
	exec("UPDATE tenant_members SET role = 'viewer' WHERE id = 1")
	status(redeem(public, "", valid.Token), 404)
	exec("UPDATE tenant_members SET role = 'contributor', status = 'suspended' WHERE id = 1")
	status(redeem(public, "", valid.Token), 404)
	exec("UPDATE tenant_members SET status = 'active', deleted_at = CURRENT_TIMESTAMP WHERE id = 1")
	status(redeem(public, "", valid.Token), 404)
	status(redeem(owner, "recipient", named.Token), 404)
	status(call(http.MethodGet, public+"/chunks", "", "", valid.Token), 404)
	status(call(http.MethodGet, public+"/preview", "", "", valid.Token), 404)
	exec("UPDATE tenant_members SET deleted_at = NULL WHERE id = 1")
	exec("UPDATE knowledge_bases SET creator_id = 'outsider' WHERE id = 'library'")
	status(redeem(public, "", valid.Token), 404)
	exec("UPDATE knowledge_bases SET creator_id = 'issuer' WHERE id = 'library'")
	exec("UPDATE knowledges SET knowledge_base_id = 'neighbor-library' WHERE id = 'doc'")
	status(redeem(public, "", valid.Token), 404)
	exec("UPDATE knowledges SET knowledge_base_id = 'library', deleted_at = CURRENT_TIMESTAMP WHERE id = 'doc'")
	status(redeem(public, "", valid.Token), 404)
	exec("UPDATE knowledges SET deleted_at = NULL WHERE id = 'doc'")
	exec("UPDATE knowledge_bases SET deleted_at = CURRENT_TIMESTAMP WHERE id = 'library'")
	status(redeem(public, "", valid.Token), 404)

	migrate("down")
	require.False(t, db.Migrator().HasTable("document_share_links"))
}
