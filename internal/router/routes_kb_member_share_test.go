package router

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	filesvc "github.com/Tencent/WeKnora/internal/application/service/file"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	secutils "github.com/Tencent/WeKnora/internal/utils"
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

func TestKBMemberShareRoutes(t *testing.T) {
	t.Run("SQLite", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "members.db")
		runKBMemberShareRoutes(t, sqlite.Open("file:"+path+"?_foreign_keys=on&_busy_timeout=5000&_journal_mode=WAL"),
			"sqlite", "000058")
	})
	t.Run("PostgreSQL", func(t *testing.T) {
		dsn := os.Getenv("WEKNORA_KB_MEMBER_TEST_POSTGRES_DSN")
		if dsn == "" {
			t.Skip("set WEKNORA_KB_MEMBER_TEST_POSTGRES_DSN to test PostgreSQL")
		}
		config, err := pgx.ParseConfig(dsn)
		require.NoError(t, err)
		admin := stdlib.OpenDB(*config)
		t.Cleanup(func() { _ = admin.Close() })
		schema := "kb_member_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
		_, err = admin.Exec("CREATE SCHEMA " + schema)
		require.NoError(t, err)
		t.Cleanup(func() {
			if _, err := admin.Exec("DROP SCHEMA " + schema + " CASCADE"); err != nil {
				t.Error(err)
			}
		})
		config.RuntimeParams["search_path"] = schema
		conn := stdlib.OpenDB(*config)
		t.Cleanup(func() { _ = conn.Close() })
		runKBMemberShareRoutes(t, postgres.New(postgres.Config{Conn: conn}), "versioned", "000145")
	})
}

func runKBMemberShareRoutes(t *testing.T, dialect gorm.Dialector, migrationDir, migrationNumber string) {
	t.Helper()
	db, err := gorm.Open(dialect, &gorm.Config{Logger: gormlogger.Default.LogMode(gormlogger.Silent)})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	defer sqlDB.Close()
	// A small existing schema plus the real migration exercises dialect SQL and
	// avoids requiring unrelated storage/vector extensions for this feature.
	for _, statement := range []string{
		"CREATE TABLE tenants (id bigint PRIMARY KEY, default_storage_backend_id varchar(36), deleted_at timestamp)",
		"INSERT INTO tenants (id) VALUES (1), (2)",
		"CREATE TABLE knowledge_bases (id varchar(36) PRIMARY KEY, creator_id varchar(36), tenant_id bigint NOT NULL DEFAULT 1, name text, type text NOT NULL DEFAULT 'document', is_temporary boolean NOT NULL DEFAULT false, created_at timestamp, deleted_at timestamp)",
		"CREATE TABLE organizations (id varchar(36) PRIMARY KEY, deleted_at timestamp)",
		"CREATE TABLE organization_tenant_members (organization_id varchar(36), tenant_id bigint, PRIMARY KEY(organization_id, tenant_id))",
		"CREATE TABLE kb_shares (id varchar(36) PRIMARY KEY, knowledge_base_id varchar(36), organization_id varchar(36), source_tenant_id bigint, shared_by_user_id text, permission text, created_at timestamp, updated_at timestamp, deleted_at timestamp)",
		"CREATE TABLE knowledges (id text PRIMARY KEY, tenant_id bigint, knowledge_base_id text, file_path text, type text, file_name text, description text, metadata text, parse_status text, deleted_at timestamp)",
		"CREATE TABLE chunks (id text PRIMARY KEY, tenant_id bigint, knowledge_base_id text, content text, source_content text, metadata text, image_info text, video_info text, deleted_at timestamp)",
		"CREATE TABLE chunk_revisions (tenant_id bigint, knowledge_base_id text, chunk_id text, content text)",
		"CREATE TABLE wiki_pages (id text PRIMARY KEY, tenant_id bigint, knowledge_base_id text, content text, summary text, page_metadata text, deleted_at timestamp)",
		"CREATE TABLE wiki_page_revisions (tenant_id bigint, knowledge_base_id text, page_id text, content text, summary text)",
		"CREATE TABLE users (id varchar(36) PRIMARY KEY, email varchar(255), username text, is_active boolean, deleted_at timestamp)",
		"INSERT INTO knowledge_bases (id, creator_id, name) VALUES ('library', 'founder', 'Library'), ('other', 'founder', 'Other')",
		"INSERT INTO users (id,email,username,is_active) VALUES ('founder','founder@example.com','Founder',true), ('invitee','invitee@example.com','Invitee',true), ('other-user','other@example.com','Other user',true), ('inactive','inactive@example.com','Inactive',false)",
	} {
		require.NoError(t, db.Exec(statement).Error)
	}
	migration := func(direction string) {
		t.Helper()
		path := filepath.Join("..", "..", "migrations", migrationDir, migrationNumber+"_kb_member_shares."+direction+".sql")
		body, err := os.ReadFile(path)
		require.NoError(t, err)
		require.NoError(t, db.Exec(string(body)).Error)
	}
	migration("up")

	repo := repository.NewKBMemberShareRepository(db)
	require.NoError(t, db.AutoMigrate(&types.StoredResource{}, &types.ResourceAccessGrant{}, &types.ResourceBinding{}, &types.StorageBackend{}))
	router := gin.New()
	router.Use(middleware.ErrorHandler(), func(c *gin.Context) {
		if userID := c.GetHeader("X-Test-User"); userID != "" {
			caller := types.Caller{TenantID: 1, UserID: userID, Role: types.TenantRoleAdmin}
			if userID == "invitee" {
				caller.TenantID, caller.Role = 2, types.TenantRoleContributor
			}
			ctx := types.WithCaller(c.Request.Context(), caller)
			principal := types.Principal{Type: types.PrincipalWebUser, ID: userID}
			if c.GetHeader("X-Test-API-Key") != "" {
				principal.Type = types.PrincipalAPITenant
			}
			c.Request = c.Request.WithContext(types.WithPrincipal(ctx, principal))
		}
	})
	registerKBMemberShareRoutes(router.Group("/api/v1"), handler.NewKBMemberShareHandler(service.NewKBMemberShareService(repo)))

	const membersPath = "/api/v1/knowledge-bases/library/member-shares"
	const invitesPath = "/api/v1/knowledge-base-invitations"
	const outgoingPath = "/api/v1/outgoing-shared-knowledge-bases"
	do := func(method, path, user, payload string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Test-User", strings.TrimSuffix(user, ":machine"))
		if strings.HasSuffix(user, ":machine") {
			req.Header.Set("X-Test-API-Key", "true")
		}
		result := httptest.NewRecorder()
		router.ServeHTTP(result, req)
		return result
	}
	check := func(expected int, method, path, user, payload string, dst any) {
		t.Helper()
		result := do(method, path, user, payload)
		require.Equal(t, expected, result.Code, result.Body.String())
		require.Equal(t, "no-store", result.Header().Get("Cache-Control"))
		require.NotContains(t, result.Body.String(), "token_hash")
		if dst != nil {
			var envelope struct {
				Success bool
				Data    json.RawMessage
			}
			require.NoError(t, json.Unmarshal(result.Body.Bytes(), &envelope))
			require.True(t, envelope.Success)
			require.NoError(t, json.Unmarshal(envelope.Data, dst))
		}
	}
	issue := func(payload string) types.KBMemberInviteResult {
		t.Helper()
		var issued types.KBMemberInviteResult
		check(http.StatusCreated, http.MethodPost, membersPath, "founder", payload, &issued)
		require.Len(t, issued.InviteToken, 43)
		return issued
	}
	tokenJSON := func(token string) string { return fmt.Sprintf(`{"token":%q}`, token) }

	var capabilities struct {
		Enabled bool `json:"enabled"`
	}
	check(http.StatusOK, http.MethodGet, invitesPath, "invitee", "", &capabilities)
	require.True(t, capabilities.Enabled)
	check(http.StatusUnauthorized, http.MethodGet, invitesPath, "", "", nil)
	check(http.StatusUnauthorized, http.MethodGet, invitesPath, "founder:machine", "", nil)
	var outgoing []types.OutgoingKnowledgeBaseShare
	check(http.StatusUnauthorized, http.MethodGet, outgoingPath, "", "", nil)
	check(http.StatusUnauthorized, http.MethodGet, outgoingPath, "founder:machine", "", nil)
	check(http.StatusOK, http.MethodGet, outgoingPath, "founder", "", &outgoing)
	require.Empty(t, outgoing)

	var list types.KBMemberShareList
	check(http.StatusOK, http.MethodGet, membersPath, "founder", "", &list)
	require.Equal(t, types.OrgRoleViewer, list.DefaultPermission)
	require.NotNil(t, list.Members)
	check(http.StatusUnauthorized, http.MethodGet, membersPath, "founder:machine", "", nil)
	check(http.StatusNotFound, http.MethodGet, membersPath, "other-user", "", nil)
	check(http.StatusNotFound, http.MethodPatch, membersPath, "other-user", `{"default_permission":"editor"}`, nil)
	check(http.StatusOK, http.MethodPatch, membersPath, "founder", `{"default_permission":"editor"}`, nil)
	check(http.StatusBadRequest, http.MethodPost, membersPath, "founder", `{"recipient_email":"inactive@example.com"}`, nil)
	check(http.StatusBadRequest, http.MethodPost, membersPath, "founder", `{"recipient_email":"invitee@"}`, nil)
	check(http.StatusBadRequest, http.MethodPost, membersPath, "founder", `{"user_id":"invitee","permission":"admin"}`, nil)

	const legacyFile = "local://1/library/legacy.pdf"
	const legacyImage = "local://1/exports/legacy.png"
	const legacyAbsoluteFile = "1/library/absolute.pdf"
	files := setupHistoricalMemberFiles(t, db, router, legacyFile, legacyAbsoluteFile)
	require.NoError(t, db.Exec("INSERT INTO kb_shares (id, knowledge_base_id, organization_id, source_tenant_id) VALUES ('old-order', 'other', 'some-org', 1)").Error)
	require.NoError(t, db.Exec("INSERT INTO knowledges (id, tenant_id, knowledge_base_id, file_path, type, file_name) VALUES (?, 1, 'library', ?, 'file', 'original.txt'), (?, 1, 'other', ?, 'file', 'original.txt')",
		files.wrappedDoc, files.wrapped, uuid.NewString(), files.wrapped).Error)
	files.assert(t, "founder", "preview", files.wrappedDoc, http.StatusOK)
	legacyRows, err := repository.NewKBShareRepository(db).ListByKnowledgeBase(context.Background(), "other")
	require.NoError(t, err)
	require.Len(t, legacyRows, 1)

	require.NoError(t, db.Exec("INSERT INTO knowledges (id, tenant_id, knowledge_base_id, file_path) VALUES ('old-doc', 1, 'library', ?)", legacyFile).Error)
	require.NoError(t, db.Exec("INSERT INTO knowledges (id, tenant_id, knowledge_base_id, file_path) VALUES ('old-absolute', 1, 'library', ?), ('other-doc', 1, 'other', ?), ('old-handle', 1, 'library', ?)",
		filepath.Join(files.root, legacyAbsoluteFile), legacyFile, files.handleOnly).Error)
	require.NoError(t, db.Exec("INSERT INTO chunks (id, tenant_id, knowledge_base_id, image_info) VALUES ('old-chunk', 1, 'library', ?)",
		fmt.Sprintf(`[{"url":%q}]`, legacyImage)).Error)
	assertUnbound := func() {
		t.Helper()
		result := do(http.MethodPost, membersPath, "founder", `{"recipient_email":"invitee@example.com"}`)
		require.Equal(t, http.StatusConflict, result.Code, result.Body.String())
		require.Contains(t, result.Body.String(), `"reason":"unbound_legacy_file"`)
		var enabled bool
		require.NoError(t, db.Table("knowledge_bases").Where("id = ?", "library").Pluck("member_sharing_enabled", &enabled).Error)
		require.False(t, enabled)
		var grants int64
		require.NoError(t, db.Table("kb_member_shares").Where("knowledge_base_id = ?", "library").Count(&grants).Error)
		require.Zero(t, grants)
	}
	bindFile := func(id, path string) {
		t.Helper()
		require.NoError(t, db.Exec("INSERT INTO resources (id, tenant_id, handle, physical_path, location_hash, provider, state) VALUES (?, 1, ?, ?, ?, 'local', 'active')",
			id, id, path, fmt.Sprintf("%x", sha256.Sum256([]byte(path)))).Error)
		require.NoError(t, db.Exec("INSERT INTO resource_bindings (id, tenant_id, resource_id, owner_type, owner_id) VALUES (?, 1, ?, 'knowledge', 'old-doc')", "binding-"+id, id).Error)
	}
	assertUnbound()
	bindFile("longer-image-path", legacyImage+".backup")
	assertUnbound()
	bindFile("old-image", legacyImage)
	// An otherwise valid local locator cannot gain ownership from text,
	// even if a different document in the KB mentions it.
	for _, evidence := range []struct{ column, value string }{
		{"description", "local://1/library/unowned.pdf"},
		{"metadata", `{"original":"local://1/library/unowned.pdf"}`},
	} {
		require.NoError(t, db.Exec("UPDATE knowledges SET "+evidence.column+" = ? WHERE id = 'old-doc'", evidence.value).Error)
		assertUnbound()
		require.NoError(t, db.Exec("UPDATE knowledges SET "+evidence.column+" = NULL WHERE id = 'old-doc'").Error)
	}
	// Unidentified cloud locations and arbitrary addresses remain blocked
	// even when pasted into the dedicated column in historical data.
	for _, path := range []string{"https://example.test/1/library/remote.pdf", "s3://bucket/1/library/original.pdf", "local://2/library/foreign.pdf", "local://1//library/alias.pdf"} {
		require.NoError(t, db.Exec("UPDATE knowledges SET file_path = ? WHERE id = 'old-doc'", path).Error)
		assertUnbound()
	}
	require.NoError(t, db.Exec("UPDATE knowledges SET file_path = ? WHERE id = 'old-doc'", legacyFile).Error)
	_, inner, _ := types.ParseStorageBackendPath(files.wrapped)
	for _, wrong := range []string{
		types.BuildStorageBackendPath("unknown", inner),
		types.BuildStorageBackendPath("foreign", inner),
		types.BuildStorageBackendPath("cloud", inner),
		types.BuildStorageBackendPath("qa-local", strings.Replace(inner, "local://1/", "local://2/", 1)),
		types.BuildStorageBackendPath("qa-local", strings.Replace(inner, files.wrappedDoc, uuid.NewString(), 1)),
		types.BuildStorageBackendPath("qa-local", strings.Replace(inner, "local://", "local:/", 1)),
	} {
		require.NoError(t, db.Exec("UPDATE knowledges SET file_path = ? WHERE id = ?", wrong, files.wrappedDoc).Error)
		assertUnbound()
	}
	require.NoError(t, db.Exec("UPDATE knowledges SET file_path = ? WHERE id = ?", files.wrapped, files.wrappedDoc).Error)
	require.NoError(t, db.Exec("UPDATE storage_backends SET status = 'disabled' WHERE id = 'qa-local'").Error)
	assertUnbound()
	require.NoError(t, db.Exec("UPDATE storage_backends SET status = 'active' WHERE id = 'qa-local'").Error)
	files.assert(t, "", "wrapped-grant", files.wrapped, http.StatusOK)
	files.assert(t, "", "signed", files.wrapped, http.StatusOK)
	files.assert(t, "other-user", "library", legacyFile, http.StatusOK)
	files.assert(t, "", "signed", legacyFile, http.StatusOK)
	files.assert(t, "", "grant", legacyFile, http.StatusOK)

	// A pre-catalog upload has the same persisted path and no registry row.
	require.NoError(t, db.Exec("UPDATE resources SET deleted_at = CURRENT_TIMESTAMP WHERE id = ?", files.wrappedResourceID).Error)
	previous := issue(`{"recipient_email":"Invitee@example.com"}`)
	check(http.StatusOK, http.MethodGet, outgoingPath, "founder", "", &outgoing)
	require.Equal(t, []types.OutgoingKnowledgeBaseShare{
		{KnowledgeBaseID: "library", KnowledgeBaseName: "Library", Active: false},
	}, outgoing)
	check(http.StatusOK, http.MethodGet, outgoingPath, "other-user", "", &outgoing)
	require.Empty(t, outgoing)
	require.Equal(t, types.OrgRoleEditor, previous.Member.Permission)
	files.assert(t, "founder", "library", files.wrapped, http.StatusOK)
	files.assert(t, "", "signed", inner, http.StatusForbidden)
	require.NoError(t, db.Exec("UPDATE resources SET deleted_at = NULL WHERE id = ?", files.wrappedResourceID).Error)
	// Issuing the invitation first protects every alias, even when the
	// same bytes still have a second origin in an ordinary library.
	files.assert(t, "other-user", "raw", legacyFile, http.StatusForbidden)
	files.assert(t, "other-user", "other", legacyFile, http.StatusForbidden)
	files.assert(t, "other-user", "raw", "local://1//library/legacy.pdf", http.StatusForbidden)
	files.assert(t, "other-user", "message", legacyFile, http.StatusForbidden)
	files.assert(t, "", "signed", legacyFile, http.StatusForbidden)
	files.assert(t, "", "signed", filepath.Join(files.root, "1/library/legacy.pdf"), http.StatusForbidden)
	files.assert(t, "", "signed", "storage:/legacy-backend/local:/1/library/legacy.pdf", http.StatusForbidden)
	files.assert(t, "", "signed", "1/library/legacy.pdf", http.StatusForbidden)
	files.assert(t, "", "signed", "local://"+legacyAbsoluteFile, http.StatusForbidden)
	files.assert(t, "", "grant", legacyFile, http.StatusNotFound)
	files.assert(t, "other-user", "raw", files.wrapped, http.StatusForbidden)
	files.assert(t, "other-user", "other", files.wrapped, http.StatusForbidden)
	files.assert(t, "other-user", "message", files.wrapped, http.StatusForbidden)
	files.assert(t, "", "signed", files.wrapped, http.StatusForbidden)
	files.assert(t, "", "signed", inner, http.StatusForbidden)
	files.assert(t, "", "signed", filepath.Join(files.root, "scoped-local", strings.TrimPrefix(inner, "local://")), http.StatusForbidden)
	files.assert(t, "", "wrapped-grant", files.wrapped, http.StatusNotFound)
	files.assert(t, "founder", "library", "local://1/library/legacy.pdf.backup", http.StatusForbidden)
	check(http.StatusOK, http.MethodGet, membersPath, "founder", "", &list)
	require.Equal(t, types.OrgRoleEditor, list.DefaultPermission)
	require.Len(t, list.Members, 1)
	require.Equal(t, "invitee@example.com", list.Members[0].Email)
	require.Equal(t, "Invitee", list.Members[0].Username)
	require.Equal(t, "pending", list.Members[0].Status)
	require.Nil(t, list.Members[0].AcceptedAt)
	check(http.StatusOK, http.MethodPatch, membersPath, "founder", `{"default_permission":"viewer"}`, nil)
	check(http.StatusOK, http.MethodGet, membersPath, "founder", "", &list)
	require.Equal(t, types.OrgRoleViewer, list.DefaultPermission)
	require.Equal(t, types.OrgRoleEditor, list.Members[0].Permission)

	issued := issue(`{"recipient_email":"invitee@example.com"}`)
	require.Equal(t, types.OrgRoleViewer, issued.Member.Permission)
	require.NotEqual(t, previous.Member.ID, issued.Member.ID)
	check(http.StatusNotFound, http.MethodPost, invitesPath+"/accept", "invitee", tokenJSON(previous.InviteToken), nil)
	check(http.StatusNotFound, http.MethodPost, invitesPath+"/preview", "other-user", tokenJSON(issued.InviteToken), nil)
	check(http.StatusNotFound, http.MethodPost, invitesPath+"/accept", "founder", tokenJSON(issued.InviteToken), nil)
	check(http.StatusUnauthorized, http.MethodPost, invitesPath+"/accept", "", tokenJSON(issued.InviteToken), nil)
	check(http.StatusNotFound, http.MethodPatch, "/api/v1/knowledge-bases/other/member-shares/"+issued.Member.ID,
		"founder", `{"permission":"editor"}`, nil)

	require.NoError(t, db.Exec("UPDATE users SET email = ? WHERE id = ?", "renamed@example.com", "invitee").Error)
	var invitation types.KBMemberInvitationView
	check(http.StatusOK, http.MethodPost, invitesPath+"/preview", "invitee", tokenJSON(issued.InviteToken), &invitation)
	require.Equal(t, "Library", invitation.KnowledgeBaseName)
	require.Equal(t, "pending", invitation.Member.Status)
	check(http.StatusOK, http.MethodPatch, membersPath+"/"+issued.Member.ID, "founder", `{"permission":"editor"}`, nil)

	const concurrentCalls = 6
	results := make(chan *httptest.ResponseRecorder, concurrentCalls)
	for range concurrentCalls {
		go func() {
			results <- do(http.MethodPost, invitesPath+"/accept", "invitee", tokenJSON(issued.InviteToken))
		}()
	}
	var acceptedJSON string
	for range concurrentCalls {
		result := <-results
		require.Equal(t, http.StatusOK, result.Code, result.Body.String())
		if acceptedJSON == "" {
			acceptedJSON = result.Body.String()
		}
		require.JSONEq(t, acceptedJSON, result.Body.String())
	}
	check(http.StatusOK, http.MethodPost, invitesPath+"/accept", "invitee", tokenJSON(issued.InviteToken), &invitation)
	require.Equal(t, "accepted", invitation.Member.Status)
	require.NotNil(t, invitation.Member.AcceptedAt)
	require.Equal(t, types.OrgRoleEditor, invitation.Member.Permission)
	require.NoError(t, db.Exec("INSERT INTO knowledges (id, tenant_id, knowledge_base_id, parse_status) VALUES ('outgoing-ready', 1, 'library', 'completed'), ('outgoing-pending', 1, 'library', 'pending')").Error)
	check(http.StatusOK, http.MethodGet, outgoingPath, "founder", "", &outgoing)
	require.Equal(t, []types.OutgoingKnowledgeBaseShare{
		{KnowledgeBaseID: "library", KnowledgeBaseName: "Library", ReadyKnowledgeCount: 1, Active: true},
	}, outgoing)
	check(http.StatusOK, http.MethodGet, outgoingPath, "invitee", "", &outgoing)
	require.Empty(t, outgoing)
	for _, path := range []string{legacyFile, files.alias, files.handleOnly, filepath.Join(files.root, legacyAbsoluteFile), files.wrapped, files.wrappedHandle} {
		files.assert(t, "invitee", "library", path, http.StatusOK)
		files.assert(t, "invitee", "message", path, http.StatusOK)
	}
	files.assert(t, "founder", "raw", legacyFile, http.StatusOK)
	files.assert(t, "founder", "raw", "local://1//library/legacy.pdf", http.StatusForbidden)
	files.assert(t, "founder", "raw", files.alias, http.StatusOK)
	files.assert(t, "founder", "raw", files.wrapped, http.StatusOK)
	files.assert(t, "invitee", "preview", files.wrappedDoc, http.StatusOK)
	require.NoError(t, db.Exec("UPDATE knowledges SET file_path = ? WHERE id = ?", files.wrappedHandle, files.wrappedDoc).Error)
	files.assert(t, "invitee", "library", files.wrapped, http.StatusOK)
	require.NoError(t, db.Exec("UPDATE knowledges SET file_path = ? WHERE id = ?", files.wrapped, files.wrappedDoc).Error)
	require.NoError(t, db.Exec("UPDATE storage_backends SET deleted_at = CURRENT_TIMESTAMP WHERE id = 'qa-local'").Error)
	files.assert(t, "founder", "library", files.wrapped, http.StatusForbidden)
	files.assert(t, "", "signed", inner, http.StatusForbidden)
	require.NoError(t, db.Exec("UPDATE storage_backends SET deleted_at = NULL WHERE id = 'qa-local'").Error)
	var originalBindings int64
	require.NoError(t, db.Table("resource_bindings").
		Where("resource_id IN ?", []string{"old-original-alias", "old-handle-only", files.wrappedResourceID}).
		Count(&originalBindings).Error)
	require.Zero(t, originalBindings)
	check(http.StatusConflict, http.MethodPost, membersPath, "founder", `{"user_id":"invitee"}`, nil)
	check(http.StatusNotFound, http.MethodDelete, membersPath, "invitee", "", nil)

	pending := issue(`{"user_id":"other-user"}`)
	check(http.StatusOK, http.MethodDelete, membersPath+"/"+issued.Member.ID, "founder", "", nil)
	files.assert(t, "invitee", "message", legacyFile, http.StatusForbidden)
	files.assert(t, "invitee", "library", files.alias, http.StatusForbidden)
	files.assert(t, "invitee", "library", files.wrapped, http.StatusForbidden)
	files.assert(t, "invitee", "message", files.wrappedHandle, http.StatusForbidden)
	check(http.StatusNotFound, http.MethodPost, invitesPath+"/accept", "invitee", tokenJSON(issued.InviteToken), nil)
	check(http.StatusOK, http.MethodGet, outgoingPath, "founder", "", &outgoing)
	require.Equal(t, []types.OutgoingKnowledgeBaseShare{
		{KnowledgeBaseID: "library", KnowledgeBaseName: "Library", ReadyKnowledgeCount: 1},
	}, outgoing)
	check(http.StatusOK, http.MethodDelete, membersPath, "founder", "", nil)
	check(http.StatusOK, http.MethodGet, outgoingPath, "founder", "", &outgoing)
	require.Empty(t, outgoing)
	check(http.StatusNotFound, http.MethodPost, invitesPath+"/accept", "other-user", tokenJSON(pending.InviteToken), nil)
	check(http.StatusOK, http.MethodGet, membersPath, "founder", "", &list)
	require.Empty(t, list.Members)
	require.Equal(t, types.OrgRoleViewer, list.DefaultPermission)

	racing := issue(`{"user_id":"other-user"}`)
	go func() {
		results <- do(http.MethodPost, invitesPath+"/accept", "other-user", tokenJSON(racing.InviteToken))
	}()
	check(http.StatusOK, http.MethodDelete, membersPath, "founder", "", nil)
	racingResult := <-results
	require.Contains(t, []int{http.StatusOK, http.StatusNotFound}, racingResult.Code, racingResult.Body.String())
	check(http.StatusNotFound, http.MethodPost, invitesPath+"/accept", "other-user", tokenJSON(racing.InviteToken), nil)
	check(http.StatusOK, http.MethodGet, membersPath, "founder", "", &list)
	require.Empty(t, list.Members)

	orgConflict := func(method, path, user, payload string) {
		t.Helper()
		result := do(method, path, user, payload)
		require.Equal(t, http.StatusConflict, result.Code, result.Body.String())
		require.Contains(t, result.Body.String(), `"reason":"active_organization_share"`)
	}
	for _, statement := range []string{
		"INSERT INTO organizations (id, deleted_at) VALUES ('live-org', NULL), ('deleted-org', CURRENT_TIMESTAMP), ('lapsed-org', NULL)",
		"INSERT INTO organization_tenant_members (organization_id, tenant_id) VALUES ('live-org', 1), ('live-org', 2), ('deleted-org', 1)",
		"INSERT INTO kb_shares (id, knowledge_base_id, organization_id, source_tenant_id) VALUES ('live-share', 'library', 'live-org', 1), ('deleted-org-share', 'library', 'deleted-org', 1), ('missing-source-share', 'library', 'lapsed-org', 1)",
		"INSERT INTO knowledge_bases (id, creator_id, tenant_id, name) VALUES ('workspace-2', 'founder', 2, 'Other workspace')",
		"INSERT INTO kb_shares (id, knowledge_base_id, organization_id, source_tenant_id) VALUES ('other-org-share', 'other', 'live-org', 1), ('workspace-2-share', 'workspace-2', 'live-org', 2)",
	} {
		require.NoError(t, db.Exec(statement).Error)
	}
	check(http.StatusOK, http.MethodGet, outgoingPath, "founder", "", &outgoing)
	require.Equal(t, []types.OutgoingKnowledgeBaseShare{
		{KnowledgeBaseID: "other", KnowledgeBaseName: "Other", Active: true},
	}, outgoing)
	require.NoError(t, db.Exec("UPDATE kb_shares SET deleted_at = CURRENT_TIMESTAMP WHERE id = 'other-org-share'").Error)
	check(http.StatusOK, http.MethodGet, outgoingPath, "founder", "", &outgoing)
	require.Empty(t, outgoing)
	check(http.StatusOK, http.MethodGet, membersPath, "founder", "", &list)
	issuePayload := `{"recipient_email":"renamed@example.com"}`
	orgConflict(http.MethodPost, membersPath, "founder", issuePayload)
	check(http.StatusOK, http.MethodGet, membersPath, "founder", "", &list)
	require.Empty(t, list.Members)
	var activeOrgRows int64
	require.NoError(t, db.Table("kb_shares").Where("id = ? AND deleted_at IS NULL", "live-share").Count(&activeOrgRows).Error)
	require.EqualValues(t, 1, activeOrgRows)

	// Only an explicit organization revocation removes the conflict. Deleted
	// or lapsed organization paths can be left in place.
	require.NoError(t, db.Exec("UPDATE kb_shares SET deleted_at = CURRENT_TIMESTAMP WHERE id = 'live-share'").Error)
	afterOrgRevoked := issue(issuePayload)
	require.NoError(t, db.Exec("INSERT INTO kb_shares (id, knowledge_base_id, organization_id, source_tenant_id) VALUES ('reopened-share', 'library', 'live-org', 1)").Error)
	orgConflict(http.MethodPost, invitesPath+"/accept", "invitee", tokenJSON(afterOrgRevoked.InviteToken))
	check(http.StatusOK, http.MethodGet, membersPath, "founder", "", &list)
	require.Len(t, list.Members, 1)
	require.Equal(t, "pending", list.Members[0].Status)
	require.NoError(t, db.Exec("UPDATE kb_shares SET deleted_at = CURRENT_TIMESTAMP WHERE id = 'reopened-share'").Error)
	check(http.StatusOK, http.MethodPost, invitesPath+"/accept", "invitee", tokenJSON(afterOrgRevoked.InviteToken), &invitation)
	require.Equal(t, "accepted", invitation.Member.Status)
	check(http.StatusOK, http.MethodDelete, membersPath, "founder", "", nil)

	expiring := issue(`{"user_id":"invitee"}`)
	require.NoError(t, db.Exec("UPDATE kb_member_shares SET expires_at = ? WHERE id = ?", time.Now().Add(-time.Hour), expiring.Member.ID).Error)
	check(http.StatusOK, http.MethodGet, outgoingPath, "founder", "", &outgoing)
	require.Empty(t, outgoing)
	check(http.StatusNotFound, http.MethodPost, invitesPath+"/accept", "invitee", tokenJSON(expiring.InviteToken), nil)

	active := issue(`{"user_id":"invitee"}`)
	require.NoError(t, db.Exec("UPDATE knowledge_bases SET deleted_at = ? WHERE id = ?", time.Now(), "library").Error)
	check(http.StatusNotFound, http.MethodPost, invitesPath+"/accept", "invitee", tokenJSON(active.InviteToken), nil)
	check(http.StatusNotFound, http.MethodGet, membersPath, "founder", "", nil)
	migration("down")
}

type historicalMemberFiles struct {
	root, alias, handleOnly, token                                      string
	wrapped, wrappedDoc, wrappedHandle, wrappedToken, wrappedResourceID string
	router                                                              *gin.Engine
}

func setupHistoricalMemberFiles(t *testing.T, db *gorm.DB, router *gin.Engine, legacyFile, legacyAbsoluteFile string) historicalMemberFiles {
	t.Helper()
	root := t.TempDir()
	t.Setenv("LOCAL_STORAGE_BASE_DIR", root)
	t.Setenv("STORAGE_TYPE", "local")
	t.Setenv("SYSTEM_AES_KEY", "historical-member-http-test-key")
	originalOnly := writeTestFile(t, root, "1/library/handle-only.pdf", "historical original")
	writeTestFile(t, root, strings.TrimPrefix(legacyFile, "local://"), "historical original")
	writeTestFile(t, root, legacyAbsoluteFile, "historical original")
	alias := types.BuildResourcePath("LegacyOriginal00000000")
	handleOnly := types.BuildResourcePath("LegacyOriginal00000001")
	for _, row := range []struct{ id, ref, path string }{
		{"old-original-alias", alias, legacyFile}, {"old-handle-only", handleOnly, originalOnly},
	} {
		handle, valid := types.ParseResourcePath(row.ref)
		require.True(t, valid, row.ref)
		require.NoError(t, db.Exec("INSERT INTO resources (id, tenant_id, handle, physical_path, location_hash, provider, state) VALUES (?, 1, ?, ?, ?, 'local', 'active')",
			row.id, handle, row.path, fmt.Sprintf("%x", sha256.Sum256([]byte(row.path)))).Error)
	}
	kbs := repository.NewKnowledgeBaseRepository(db)
	shareRepo := repository.NewKBShareRepository(db)
	shares := service.NewKBShareServiceWithMembers(shareRepo, nil, kbs, nil, nil, nil, repository.NewKBMemberSharePolicyRepository(db))
	memberLookup := shares.(access.KBMemberPolicyLookup)
	backendRepo := repository.NewStorageBackendRepository(db)
	backend := &types.StorageBackend{ID: "qa-local", TenantID: 1, Name: "QA default local", Provider: "local",
		Config: types.StorageBackendConfig{PathPrefix: "scoped-local"}}
	for _, row := range []*types.StorageBackend{
		backend,
		{ID: "legacy-local", TenantID: 1, Name: "Legacy local", Provider: "local", LegacyAlias: true},
		{ID: "foreign", TenantID: 2, Name: "Foreign local", Provider: "local"},
		{ID: "cloud", TenantID: 1, Name: "Cloud", Provider: "s3"},
	} {
		require.NoError(t, backendRepo.Create(t.Context(), row))
	}
	require.NoError(t, db.Exec("UPDATE tenants SET default_storage_backend_id = ? WHERE id = 1", backend.ID).Error)
	catalog := service.NewResourceCatalogWithStorage(repository.NewResourceRepository(db), backendRepo)
	resolver := service.NewStorageBackendServiceWithResources(backendRepo, db, catalog)
	catalog.(interface {
		SetResourceGrantKBLookup(func(context.Context, string) (*types.KnowledgeBase, error))
	}).SetResourceGrantKBLookup(kbs.GetKnowledgeBaseByID)
	tenant := &types.Tenant{ID: 1, DefaultStorageBackendID: &backend.ID, StorageEngineConfig: &types.StorageEngineConfig{
		DefaultProvider: "local", Local: &types.LocalEngineConfig{},
	}}
	tenants := &stubTenantService{get: func(_ context.Context, id uint64) (*types.Tenant, error) {
		if id != tenant.ID {
			return nil, os.ErrNotExist
		}
		return tenant, nil
	}}
	storage := filesvc.NewLocalFileService(root, "")
	stored, provider, err := resolver.ResolveFileService(t.Context(), tenant, "", "", root)
	require.NoError(t, err)
	require.Equal(t, "local", provider)
	wrappedDoc := uuid.NewString()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("file", "original.txt")
	require.NoError(t, err)
	_, err = part.Write([]byte("historical original"))
	require.NoError(t, err)
	require.NoError(t, form.Close())
	req := httptest.NewRequest(http.MethodPost, "/", &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	reader, header, err := req.FormFile("file")
	require.NoError(t, err)
	defer reader.Close()
	defer req.MultipartForm.RemoveAll()
	wrappedHandle, err := stored.SaveFile(t.Context(), header, tenant.ID, wrappedDoc)
	require.NoError(t, err)
	resource, err := catalog.Resolve(t.Context(), wrappedHandle)
	require.NoError(t, err)
	wrapped := resource.PhysicalPath
	require.Equal(t, backend.ID, resource.StorageBackendID)
	require.True(t, strings.HasPrefix(wrapped, "storage://"+backend.ID+"/local://1/"+wrappedDoc+"/"), wrapped)
	resourceRepo := repository.NewResourceRepository(db)
	count, err := resourceRepo.CountBindings(t.Context(), resource.ID)
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
	require.NoError(t, resourceRepo.DeleteBinding(t.Context(), resource.ID, types.ResourceOwnerKnowledge, wrappedDoc))

	policy := memberFilePolicy{lookup: memberLookup, bindings: catalog.(interfaces.MessageFileBindingLookup)}
	router.Use(func(c *gin.Context) {
		ctx := access.WithKBMemberPolicyLookup(c.Request.Context(), memberLookup)
		callerTenant := tenant
		if types.CallerFromContext(ctx).TenantID == 2 {
			callerTenant = &types.Tenant{ID: 2}
		}
		ctx = context.WithValue(ctx, types.TenantInfoContextKey, callerTenant)
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	})
	serveFilesWithResources(router, storage, resolver, catalog, policy)
	servePresignedFiles(router, tenants, resolver, policy)
	serveResourceGrants(router, catalog, tenants, storage, resolver)
	kbService := documentShareTestKBs{repo: kbs}
	tenantRepo := repository.NewTenantRepository(db)
	knowledge, err := service.NewKnowledgeService(nil, repository.NewKnowledgeRepository(db), nil, kbService, tenantRepo, tenants,
		nil, nil, nil, nil, storage, resolver, catalog,
		nil, nil, nil, nil, nil, nil, nil, shares, nil, nil, nil, nil, nil, nil)
	require.NoError(t, err)
	knowledgeHandler := handler.NewKnowledgeHandler(&config.Config{}, knowledge, kbService, shares, nil, nil, nil, nil, nil, nil, nil)
	router.GET("/knowledge/:id/preview", knowledgeHandler.PreviewKnowledgeFile)
	router.GET("/kb-files/:id", func(c *gin.Context) {
		ctx := c.Request.Context()
		kb, err := kbs.GetKnowledgeBaseByID(ctx, c.Param("id"))
		if err != nil {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		grant, err := access.ResolveKB(ctx, access.KBRequest{Caller: types.CallerFromContext(ctx)},
			kb, types.OrgRoleViewer, shares, nil)
		if err != nil {
			c.AbortWithStatus(http.StatusForbidden)
			return
		}
		c.Set(middleware.KBAccessContextKey, grant)
	}, newKBScopedFileServeHandlerWithResources(tenants, storage, resolver, catalog))

	router.GET("/sessions/:id/messages/:message_id/files", newMessageScopedFileServeHandler(
		&stubMessageFileLookup{get: func(_ context.Context, _, messageID string) (*types.Message, error) {
			return &types.Message{
				ID: messageID, Role: "assistant",
				Content:   strings.Join([]string{legacyFile, alias, handleOnly, wrapped, wrappedHandle}, " "),
				Artifacts: []types.MessageArtifact{{URL: filepath.Join(root, legacyAbsoluteFile)}},
			}, nil
		}},
		nil, tenants, storage, resolver, catalog, messageKBShareAuthorizer{ShareGuard: shares}))
	token, err := catalog.CreateAccessGrant(context.Background(), alias, time.Hour)
	require.NoError(t, err)
	wrappedToken, err := catalog.CreateAccessGrant(context.Background(), wrappedHandle, time.Hour)
	require.NoError(t, err)
	return historicalMemberFiles{
		root: root, alias: alias, handleOnly: handleOnly, token: token, router: router,
		wrapped: wrapped, wrappedDoc: wrappedDoc, wrappedHandle: wrappedHandle, wrappedToken: wrappedToken, wrappedResourceID: resource.ID,
	}
}

func (f historicalMemberFiles) assert(t *testing.T, user, route, file string, status int) {
	t.Helper()
	query := "?file_path=" + url.QueryEscape(file)
	var target string
	switch route {
	case "raw":
		target = "/files" + query
	case "message":
		target = "/sessions/session/messages/message/files" + query
	case "grant":
		target = "/r/" + f.token
	case "wrapped-grant":
		target = "/r/" + f.wrappedToken
	case "preview":
		target = "/knowledge/" + file + "/preview"
	case "signed":
		signed, err := secutils.SignFileURL("https://example.test", file, 1, time.Hour)
		if err != nil {
			require.Equal(t, http.StatusForbidden, status)
			require.ErrorContains(t, err, "invalid storage path or owner")
			return
		}
		u, err := url.Parse(signed)
		require.NoError(t, err)
		target = u.RequestURI()
	default:
		target = "/kb-files/" + route + query
	}
	request := httptest.NewRequest(http.MethodGet, target, nil)
	request.Header.Set("X-Test-User", user)
	response := httptest.NewRecorder()
	f.router.ServeHTTP(response, request)
	require.Equal(t, status, response.Code, "%s %s %s: %s", user, route, file, response.Body.String())
	if status == http.StatusOK {
		require.Equal(t, "historical original", response.Body.String())
	}
}
