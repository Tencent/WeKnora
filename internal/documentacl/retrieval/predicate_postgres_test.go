package retrieval

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/documentacl/policy"
	"github.com/Tencent/WeKnora/internal/documentacl/service"
	"github.com/Tencent/WeKnora/internal/documentacl/store"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestPostgresPredicateFiltersBeforeVectorAndBM25TopK(t *testing.T) {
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
	if err := db.Exec(`
CREATE EXTENSION IF NOT EXISTS vector;
CREATE EXTENSION IF NOT EXISTS pg_search;
CREATE TABLE embeddings (id bigint PRIMARY KEY, knowledge_id text, knowledge_base_id text, content ` +
		`text, embedding halfvec(3));
CREATE INDEX predicate_bm25_idx ON embeddings USING bm25 (id, content, knowledge_id, knowledge_base_id) ` +
		`WITH (key_field='id');
INSERT INTO users(id) VALUES ('predicate-user');
INSERT INTO knowledges (id,tenant_id,knowledge_base_id,deleted_at) VALUES
  ('pred-ordinary',1,'pred-kb',NULL), ('pred-secret',1,'pred-kb',NULL),
  ('pred-user',1,'pred-kb',NULL), ('pred-group',1,'pred-kb',NULL),
  ('pred-other-space',2,'pred-kb',NULL), ('pred-other-kb',1,'pred-other-kb',NULL),
  ('pred-external',1,'pred-kb',NULL), ('pred-pending',1,'pred-kb',NULL),
  ('pred-deleted',1,'pred-kb',now()), ('pred-orphan',1,'pred-kb',NULL);
UPDATE knowledges SET acl_protected=true WHERE id='pred-orphan';
INSERT INTO acl_external_identities (tenant_id,user_id,identity_namespace,external_subject_type,` +
		`external_subject_id,verified_at)
VALUES (1,'predicate-user','example:office','group','team',now()),
       (1,'predicate-user','example:other','group','team',now());
INSERT INTO embeddings VALUES
  (1,'pred-ordinary','pred-kb','alpha','[0,1,0]'), (2,'pred-secret','pred-kb','alpha alpha alpha','[1,0,0]'),
  (3,'pred-user','pred-kb','alpha','[0.8,0.6,0]'), (4,'pred-group','pred-kb','alpha','[0.6,0.8,0]'),
  (5,'pred-other-space','pred-kb','alpha','[1,0,0]'), (6,'pred-other-kb','pred-other-kb','alpha','[1,0,0]'),
  (7,'pred-external','pred-kb','alpha','[0.5,0.5,0]'), (8,'pred-pending','pred-kb','alpha','[1,0,0]'),
  (9,'pred-deleted','pred-kb','alpha','[1,0,0]'), (10,'pred-orphan','pred-kb','alpha','[1,0,0]'),
  (11,'no-document','pred-kb','alpha','[1,0,0]'), (12,'pred-user','forged-kb','alpha','[1,0,0]');
`).Error; err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	repo := store.New(db)
	p := policy.Principal{TenantID: 1, Kind: policy.User, ID: "predicate-user"}
	group := policy.Subject{Type: policy.ExternalGroup, ID: "team", Namespace: "example:office"}
	localGrants := map[string][]policy.Subject{
		"pred-secret": nil,
		"pred-user":   {{Type: policy.User, ID: p.ID}, group},
		"pred-group":  {group},
	}
	for id, grants := range localGrants {
		if _, err := repo.ReplaceLocal(ctx, 1, id, 0, policy.Restricted, grants, p.ID); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Exec(`
INSERT INTO acl_document_policies
  (tenant_id,knowledge_id,mode,status,source_id,source_revision,synced_at,expires_at)
  VALUES (1,'pred-external','external','active','source','v1',now(),now()+interval '1 hour');
INSERT INTO acl_external_bindings
  (tenant_id,knowledge_id,knowledge_base_id,source_id,external_document_id,identity_namespace)
  VALUES (1,'pred-external','pred-kb','source','remote','example:office');
INSERT INTO acl_document_grants (tenant_id,knowledge_id,subject_type,subject_id,identity_namespace)
  VALUES (1,'pred-external','external_group','team','example:office');
INSERT INTO acl_document_policies
  (tenant_id,knowledge_id,mode,status,source_id,source_revision,synced_at,expires_at)
  VALUES (1,'pred-pending','external','pending','source','v1',now(),now()+interval '1 hour');
INSERT INTO acl_external_bindings
  (tenant_id,knowledge_id,knowledge_base_id,source_id,external_document_id,identity_namespace)
  VALUES (1,'pred-pending','pred-kb','source','remote-pending','example:office');
`).Error; err != nil {
		t.Fatal(err)
	}
	predicate, err := NewPostgresPredicate([]Target{{KnowledgeBaseID: "pred-kb", TenantID: 1}}, p)
	if err != nil {
		t.Fatal(err)
	}
	checkVisible := func(want []string) {
		t.Helper()
		for _, test := range []struct {
			name string
			sql  func(int) (string, []any)
		}{
			{"set-oriented", predicate.SQL},
			{"ordered vector", predicate.OrderedVectorSQL},
		} {
			clause, args := test.sql(0)
			var got []string
			err := db.Table("embeddings").Where(clause, args...).Order("knowledge_id").Pluck("knowledge_id", &got).Error
			if err != nil || !slices.Equal(got, want) {
				t.Fatalf("%s: visible=%v want=%v err=%v", test.name, got, want, err)
			}
		}
		_, args := predicate.SQL(0)
		query := "WITH allowed AS MATERIALIZED (" + predicate.AuthorizedDocumentsSQL(
			0,
		) + `) SELECT embeddings.knowledge_id
			FROM embeddings
			WHERE ((embeddings.knowledge_id, embeddings.knowledge_base_id) IN (
				SELECT id, knowledge_base_id FROM allowed
			)) IS TRUE
			ORDER BY embeddings.knowledge_id`
		var exactDocuments []string
		if err := db.Raw(query, args...).Scan(&exactDocuments).Error; err != nil ||
			!slices.Equal(exactDocuments, want) {
			t.Fatalf("authorized document relation: visible=%v want=%v err=%v", exactDocuments, want, err)
		}
		candidateSQL, candidateArgs := predicate.SparseCandidateSQL(257)
		var candidates []string
		err := db.Raw(candidateSQL, candidateArgs...).Scan(&candidates).Error
		slices.Sort(candidates)
		if err != nil || !slices.Equal(slices.Compact(candidates), want) {
			t.Fatalf("fixture candidates=%v want=%v err=%v", candidates, want, err)
		}

		authorizer := service.New(repo, time.Now)
		for _, id := range want {
			allowed, err := authorizer.CheckAccess(
				ctx,
				service.Request{
					TenantID:        1,
					KnowledgeID:     id,
					KnowledgeBaseID: "pred-kb",
					NativeAllowed:   true,
					Principal:       p,
				},
			)
			if err != nil || !allowed {
				t.Fatalf("predicate admitted %q but evaluator denied: %v", id, err)
			}
		}
	}
	checkVisible([]string{"pred-external", "pred-group", "pred-ordinary", "pred-user"})
	t.Run("exact recovery keeps all authorized knowledge bases", func(t *testing.T) {
		multi, err := NewPostgresPredicate([]Target{
			{KnowledgeBaseID: "pred-kb", TenantID: 1},
			{KnowledgeBaseID: "pred-other-kb", TenantID: 1},
		}, p)
		if err != nil {
			t.Fatal(err)
		}
		_, args := multi.SQL(0)
		query := "SELECT id FROM (" + multi.AuthorizedDocumentsSQL(0) + ") AS allowed ORDER BY id"
		var got []string
		want := []string{"pred-external", "pred-group", "pred-ordinary", "pred-other-kb", "pred-user"}
		if err := db.Raw(query, args...).Scan(&got).Error; err != nil || !slices.Equal(got, want) {
			t.Fatalf("exact recovery visible=%v want=%v err=%v", got, want, err)
		}
	})
	clause, args := predicate.SQL(2)
	var vectorIDs []string
	if err := db.Raw(
		"SELECT knowledge_id FROM embeddings WHERE "+clause+" ORDER BY embedding <=> $1::halfvec(3) LIMIT 1",
		append([]any{"[1,0,0]"}, args...)...,
	).Scan(&vectorIDs).Error; err != nil ||
		!slices.Equal(vectorIDs, []string{"pred-user"}) {
		t.Fatalf("vector top result=%v err=%v", vectorIDs, err)
	}
	clause, args = predicate.SQL(0)
	var keywordIDs []string
	if err := db.Raw(
		"SELECT knowledge_id "+
			"FROM embeddings WHERE content ||| ? AND "+clause+" ORDER BY paradedb.score(id) DESC, id LIMIT 1",
		append([]any{"alpha"}, args...)...,
	).Scan(&keywordIDs).Error; err != nil ||
		!slices.Equal(keywordIDs, []string{"pred-ordinary"}) {
		t.Fatalf("keyword top result=%v err=%v", keywordIDs, err)
	}

	t.Run("corrupt external binding only excludes its own document", func(t *testing.T) {
		if err := db.Exec(
			"UPDATE acl_external_bindings SET identity_namespace='example:wrong' WHERE knowledge_id='pred-external'",
		).Error; err != nil {
			t.Fatal(err)
		}
		clause, args := predicate.SQL(0)
		var found []string
		if err := db.Table("embeddings").Where(clause, args...).Order("knowledge_id").
			Pluck("knowledge_id", &found).Error; err != nil {
			t.Fatal(err)
		}
		want := []string{"pred-group", "pred-ordinary", "pred-user"}
		if !slices.Equal(found, want) {
			t.Fatalf("retrieval visible=%v want=%v", found, want)
		}
		auth := service.New(repo, time.Now)
		scopeRequest := service.ScopeRequest{TenantID: 1, KnowledgeBaseID: "pred-kb", NativeAllowed: true, Principal: p}
		scope, err := auth.BuildScope(ctx, scopeRequest)
		if err != nil || !slices.Equal(scope.KnowledgeIDs, want) {
			t.Fatalf("list visible=%v want=%v err=%v", scope.KnowledgeIDs, want, err)
		}
		scope, err = auth.CheckDocuments(ctx, scopeRequest, []string{"pred-ordinary", "pred-external"})
		if err != nil || !slices.Equal(scope.KnowledgeIDs, []string{"pred-ordinary"}) {
			t.Fatalf("recheck visible=%v err=%v", scope.KnowledgeIDs, err)
		}
		allowed, err := auth.CheckAccess(ctx, service.Request{
			TenantID: 1, KnowledgeID: "pred-external", KnowledgeBaseID: "pred-kb", NativeAllowed: true, Principal: p,
		})
		if allowed || !errors.Is(err, store.ErrPolicyInconsistent) {
			t.Fatalf("direct access to broken binding: allowed=%v err=%v", allowed, err)
		}
		copyAllowed, err := auth.KnowledgeBaseUnrestrictedForTransfer(ctx, 1, "pred-kb")
		if copyAllowed || !errors.Is(err, store.ErrPolicyInconsistent) {
			t.Fatalf("copy on broken binding: allowed=%v err=%v", copyAllowed, err)
		}
		if err := db.Exec(
			"UPDATE acl_external_bindings SET identity_namespace=? WHERE knowledge_id='pred-external'",
			group.Namespace,
		).Error; err != nil {
			t.Fatal(err)
		}
	})
	for _, mutation := range []string{
		"verified_at = CURRENT_TIMESTAMP + interval '1 hour'",
		"verified_at = CURRENT_TIMESTAMP - interval '2 hours', expires_at = CURRENT_TIMESTAMP - interval '1 hour'",
		"expires_at = NULL, status = 'revoked'",
	} {
		if err := db.Exec("UPDATE acl_external_identities SET " + mutation +
			" WHERE user_id='predicate-user' AND identity_namespace='example:office'").Error; err != nil {
			t.Fatal(err)
		}
		// The group ID is also mapped in a different namespace. It must
		// never substitute for the matching mapping.
		checkVisible([]string{"pred-ordinary", "pred-user"})
	}
}
