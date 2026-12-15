package handler_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/Tencent/WeKnora/internal/application/repository"
	repo "github.com/Tencent/WeKnora/internal/application/repository/quality"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/application/service/quality"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/database"
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/retrieval/trace"
	"github.com/Tencent/WeKnora/internal/router"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/Tencent/WeKnora/migrations"
)

const (
	qualityRoot = "/api/v1/quality"
	voteUp      = `{"vote":"up"}`
	voteDown    = `{"vote":"down","reasons":["incorrect"]}`
	sharedVote  = `{"vote":"down","share":{"enabled":true,"question":"住宿上限是多少？","target_kb_id":"kb"}}`
)

type qualityHTTP struct {
	http.Handler
	worker                                    *quality.Service
	db                                        *gorm.DB
	collector                                 *quality.Collector
	auth, other, key, owner, session, message string
}

// Every pooled connection must use the isolated schema, including concurrent requests.
// Use the production migration for the unique receipt and vote indexes.
func qualityPostgres(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("WEKNORA_REPOSITORY_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set WEKNORA_REPOSITORY_TEST_POSTGRES_DSN to run concurrent PostgreSQL requests")
	}
	cfg, err := pgx.ParseConfig(dsn)
	require.NoError(t, err)
	schema := "quality_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	cfg.RuntimeParams["search_path"] = schema
	pool := stdlib.OpenDB(*cfg)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: pool}), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.Exec("CREATE SCHEMA "+schema).Error)
	t.Cleanup(func() { require.NoError(t, db.Exec("DROP SCHEMA "+schema+" CASCADE").Error) })
	require.NoError(t, db.AutoMigrate(&types.Tenant{}, &types.User{}, &types.AuthToken{}, &types.TenantMember{},
		&types.TenantAPIKey{}, &types.Session{}, &types.Message{}, &types.KnowledgeBase{}))
	require.NoError(t, db.Exec("CREATE TABLE im_channel_sessions(session_id varchar(36))").Error)
	script, err := migrations.VersionedFS.ReadFile("versioned/000146_retrieval_quality.up.sql")
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(script)).Error)
	return db
}

func newQualityHTTP(t *testing.T, db *gorm.DB) *qualityHTTP {
	t.Helper()
	t.Setenv("WEKNORA_QUALITY_FEEDBACK", "41")
	t.Setenv("WEKNORA_QUALITY_STUDIO", "41")
	t.Setenv("WEKNORA_QUALITY_EVALUATION", "41")
	t.Setenv("WEKNORA_QUALITY_FINGERPRINT_KEY", strings.Repeat("k", 32))
	t.Setenv("LOCAL_STORAGE_BASE_DIR", t.TempDir())
	cfg := &config.Config{}
	tenants := service.NewTenantService(repository.NewTenantRepository(db), nil, nil)
	members := service.NewTenantMemberService(repository.NewTenantMemberRepository(db), nil, nil, nil)
	users := service.NewUserService(cfg, repository.NewUserRepository(db), repository.NewAuthTokenRepository(db),
		tenants, members, nil)
	keys := service.NewTenantAPIKeyService(repository.NewTenantAPIKeyRepository(db))
	store := repo.New(db)
	f := &qualityHTTP{db: db, collector: quality.NewCollector(store), owner: strings.Repeat("甲", 36)}
	f.worker = quality.New(quality.Dependencies{
		Store: store, Collector: f.collector, Members: members,
		Users: users, Tenants: tenants, KBs: repository.NewKnowledgeBaseRepository(db),
	})
	f.Handler = router.NewRouter(router.RouterParams{
		Config: cfg, SystemHandler: &handler.SystemHandler{}, QualityHandler: handler.NewQualityHandler(f.worker),
		TenantService: tenants, TenantMemberService: members, UserService: users, TenantAPIKeyService: keys,
	})
	require.NoError(t, db.Exec("INSERT INTO tenants (id,name,business) VALUES (41,'test','demo')").Error)
	require.NoError(t, db.Exec(`INSERT INTO knowledge_bases (id,name,tenant_id,embedding_model_id,summary_model_id)
		VALUES ('kb','知识库',41,'e','s')`).Error)
	login := func(id, role string) string {
		u := &types.User{ID: id, TenantID: 41, IsActive: true, Username: role, Email: role + "@example.test"}
		require.NoError(t, db.Create(u).Error)
		require.NoError(
			t,
			db.Exec("INSERT INTO tenant_members (user_id,tenant_id,role) VALUES (?,41,?)", id, role).Error,
		)
		token, _, err := users.GenerateTokens(t.Context(), u)
		require.NoError(t, err)
		return token
	}
	f.auth, f.other = login(f.owner, "viewer"), login(uuid.NewString(), "admin")
	key, err := keys.CreateAPIKey(t.Context(), interfaces.TenantAPIKeyCreateRequest{
		TenantID: 41, Name: "quality-test", FullAccess: true,
	})
	require.NoError(t, err)
	f.key = key.Token
	return f
}

func (f *qualityHTTP) turn(t *testing.T) string {
	t.Helper()
	f.session, f.message = uuid.NewString(), uuid.NewString()
	require.NoError(t, f.db.Exec("INSERT INTO sessions (id,tenant_id,user_id,owner_auth_source) VALUES (?,41,?,'web')",
		f.session, f.owner).Error)
	require.NoError(t, f.db.Exec(`INSERT INTO messages (id,request_id,session_id,role,content,is_completed)
		VALUES (?,?,?,'assistant','private answer',true)`, f.message, uuid.NewString(), f.session).Error)
	return "/sessions/" + f.session + "/messages/" + f.message + "/feedback"
}

func (f *qualityHTTP) request(auth, method, path, key string, version int, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, qualityRoot+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if auth == f.key {
		req.Header.Set("X-API-Key", f.key)
	} else if auth != "" {
		req.Header.Set("Authorization", "Bearer "+auth)
	}
	req.Header.Set("X-Embed-Visitor", url.QueryEscape(f.owner))
	req.Header.Set("X-External-User-ID", url.QueryEscape(f.owner))
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
		req.Header.Set("If-Match", fmt.Sprintf(`"%d"`, version))
	}
	rec := httptest.NewRecorder()
	f.ServeHTTP(rec, req)
	return rec
}

func checkQuality(t *testing.T, rec *httptest.ResponseRecorder, code int) string {
	t.Helper()
	body := rec.Body.String()
	require.Equal(t, code, rec.Code, "%s", body)
	if code == 200 || code == 404 {
		require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	}
	if code >= 400 {
		require.NotContains(t, body, `"data"`)
	}
	return body
}

func TestQualityEdges(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			var db *gorm.DB
			if backend == "postgres" {
				db = qualityPostgres(t)
			} else {
				path := filepath.Join(t.TempDir(), "问答.sqlite")
				require.NoError(t, database.RunMigrationsWithOptions("", database.MigrationOptions{SQLiteDBPath: path}))
				var err error
				db, err = database.OpenSQLite(path, &gorm.Config{})
				require.NoError(t, err)
				t.Cleanup(func() { require.NoError(t, database.CloseDB(db)) })
			}
			f := newQualityHTTP(t, db)
			t.Run("principal", f.principal)
			t.Run("replay", f.replay)
			t.Run("concurrent", f.concurrent)
			t.Run("withdraw", f.withdraw)
			t.Run("transfer", f.transfer)
			t.Run("versions", f.versions)
			t.Run("derived", f.derived)
			t.Run("logout", f.logout)
		})
	}
}

func (f *qualityHTTP) principal(t *testing.T) {
	path := f.turn(t)
	checkQuality(t, f.request(f.auth, "PUT", path, "first", 0, voteDown), 200)
	for _, tc := range []struct {
		auth string
		code int
	}{{"", 401}, {f.key, 403}, {f.other, 404}} {
		checkQuality(t, f.request(tc.auth, "GET", path, "", 0, ""), tc.code)
		checkQuality(t, f.request(tc.auth, "PUT", path, "first", 0, voteDown), tc.code)
		checkQuality(t, f.request(tc.auth, "DELETE", path, "erase", 1, ""), tc.code)
	}
	query := "/sessions/" + f.session + "/feedback-query"
	body := fmt.Sprintf(`{"message_ids":[%q,%q]}`, f.message, uuid.NewString())
	checkQuality(t, f.request(f.auth, "POST", query, "", 0, body), 404)
	t.Run("suspended", func(t *testing.T) {
		const change = "UPDATE tenant_members SET status=? WHERE user_id=?"
		require.NoError(t, f.db.Exec(change, "suspended", f.owner).Error)
		t.Cleanup(func() { require.NoError(t, f.db.Exec(change, "active", f.owner).Error) })
		checkQuality(t, f.request(f.auth, "PUT", path, "first", 0, voteDown), 403)
	})
	state := checkQuality(t, f.request(f.auth, "GET", path, "", 0, ""), 200)
	require.Contains(t, state, `"vote":"down"`)
}

func (f *qualityHTTP) replay(t *testing.T) {
	for name, stmt := range map[string]string{
		"deleted":   "UPDATE messages SET deleted_at=CURRENT_TIMESTAMP WHERE session_id=?",
		"ownerless": "UPDATE sessions SET user_id='' WHERE id=?",
		"channel":   "UPDATE sessions SET owner_auth_source='embed' WHERE id=?",
	} {
		t.Run(name, func(t *testing.T) {
			path := f.turn(t)
			checkQuality(t, f.request(f.auth, "PUT", path, "replay", 0, voteUp), 200)
			require.NoError(t, f.db.Exec(stmt, f.session).Error)
			checkQuality(t, f.request(f.auth, "GET", path, "", 0, ""), 404)
			checkQuality(t, f.request(f.auth, "PUT", path, "replay", 0, voteUp), 404)
		})
	}
}

func (f *qualityHTTP) concurrent(t *testing.T) {
	path := f.turn(t)
	token := f.session + "-" + f.message
	race := func(version int, keys, votes [2]string) [2]*httptest.ResponseRecorder {
		start := make(chan struct{})
		var out [2]*httptest.ResponseRecorder
		var wg sync.WaitGroup
		for i := range out {
			wg.Go(func() {
				<-start
				out[i] = f.request(f.auth, "PUT", path, keys[i], version, votes[i])
			})
		}
		close(start)
		wg.Wait()
		return out
	}
	pair := race(0, [2]string{token, token}, [2]string{voteDown, voteDown})
	receipt := checkQuality(t, pair[0], 200)
	require.JSONEq(t, receipt, checkQuality(t, pair[1], 200))
	checkQuality(t, f.request(f.auth, "PUT", path, token, 0, voteUp), 409)
	checkQuality(t, f.request(f.auth, "PUT", path, "stale", 0, voteUp), 412)
	var row repo.Feedback
	require.NoError(t, f.db.Where("message_id=?", f.message).Take(&row).Error)
	require.Equal(t, 1, row.Version)
	require.Equal(t, "down", row.Vote)
	var ops []repo.Operation
	require.NoError(t, f.db.Where("resource_id=?", row.ID).Find(&ops).Error)
	require.Len(t, ops, 1)
	require.Equal(t, token, ops[0].Token)
	require.Equal(t, row.Version, ops[0].ResultVersion)

	// The invalid share fails after the vote has changed inside the transaction.
	bad := strings.Replace(sharedVote, `"kb"`, `"missing"`, 1)
	checkQuality(t, f.request(f.auth, "PUT", path, "rollback", 1, bad), 404)
	var n int64
	require.NoError(t, f.db.Model(&repo.Operation{}).Where("token='rollback'").Count(&n).Error)
	require.Zero(t, n)
	keys, votes := [2]string{"left", "right"}, [2]string{voteUp, voteDown}
	pair = race(1, keys, votes)
	winner := 0
	if pair[1].Code == 200 {
		winner = 1
	}
	checkQuality(t, pair[winner], 200)
	checkQuality(t, pair[1-winner], 412)
	require.NoError(t, f.db.Where("message_id=?", f.message).Take(&row).Error)
	require.Equal(t, 2, row.Version)
	require.Equal(t, []string{"up", "down"}[winner], row.Vote)
	require.NoError(t, f.db.Where("resource_id=? AND result_version=2", row.ID).Find(&ops).Error)
	require.Len(t, ops, 1)
	require.Equal(t, keys[winner], ops[0].Token)
}

func (f *qualityHTTP) source(t *testing.T) repo.Source {
	t.Helper()
	var src repo.Source
	row := f.db.Model(&repo.Feedback{}).Select("id").Where("message_id=?", f.message)
	require.NoError(t, f.db.Where("feedback_id IN (?)", row).Take(&src).Error)
	return src
}

func (f *qualityHTTP) transfer(t *testing.T) {
	path := f.turn(t)
	checkQuality(t, f.request(f.auth, "PUT", path, "before", 0, sharedVote), 200)
	src := f.source(t)
	list := func() string {
		return checkQuality(t, f.request(f.other, "GET", "/cases?kb_id=kb", "", 0, ""), 200)
	}
	require.Contains(t, list(), src.CaseID)
	require.NoError(t, f.db.Exec(`UPDATE sessions SET user_id=(SELECT id FROM users WHERE username='admin')
		WHERE id=?`, f.session).Error)
	checkQuality(t, f.request(f.auth, "PUT", path, "before", 0, sharedVote), 404)
	state := checkQuality(t, f.request(f.other, "GET", path, "", 0, ""), 200)
	require.Contains(t, state, `"version":0`)
	require.NotContains(t, state, `"vote":"down"`)
	checkQuality(t, f.request(f.other, "GET", "/cases/"+src.CaseID, "", 0, ""), 404)
	require.NotContains(t, list(), src.CaseID)
}

func (f *qualityHTTP) logout(t *testing.T) {
	path := f.turn(t)
	checkQuality(t, f.request(f.auth, "PUT", path, "old", 0, voteUp), 200)
	require.NoError(t, f.db.Exec("UPDATE users SET is_active=false WHERE id=?", f.owner).Error)
	checkQuality(t, f.request(f.auth, "PUT", path, "old", 0, voteUp), 401)
	require.NoError(t, f.db.Exec("UPDATE users SET is_active=true WHERE id=?", f.owner).Error)
	require.NoError(t, f.db.Model(&types.AuthToken{}).Where("user_id=?", f.owner).Update("is_revoked", true).Error)
	checkQuality(t, f.request(f.auth, "GET", path, "", 0, ""), 401)
	checkQuality(t, f.request(f.auth, "PUT", path, "old", 0, voteUp), 401)
}

func (f *qualityHTTP) withdraw(t *testing.T) {
	path := f.turn(t)
	checkQuality(t, f.request(f.other, "PUT", "/sampling", "optin", 0, `{"mode":"summary"}`), 200)
	origin := context.WithValue(t.Context(), types.TenantIDContextKey, uint64(41))
	origin = types.WithPrincipal(origin, types.Principal{Type: types.PrincipalWebUser, ID: f.owner})
	origin = types.WithPrincipalAuthSource(origin, types.AuthSourceWeb)
	session := &types.Session{ID: f.session, TenantID: 41, UserID: f.owner}
	late := map[string]*quality.Capture{}
	for _, status := range []string{"failed", "cancelled"} {
		ctx, capture := f.collector.Begin(t.Context(), origin, session, f.message, "private query", false)
		require.NotNil(t, capture)
		trace.Scope(ctx, "kb", []string{"kb"}, 1)
		late[status] = capture
	}

	checkQuality(t, f.request(f.auth, "PUT", path, "share", 0, sharedVote), 200)
	src := f.source(t)
	detail := "/cases/" + src.CaseID
	checkQuality(t, f.request(f.auth, "GET", detail, "", 0, ""), 403)
	body := checkQuality(t, f.request(f.other, "GET", detail, "", 0, ""), 200)
	require.Contains(t, body, "住宿上限")
	require.NotContains(t, body, "private answer")
	const triage = `{"diagnosis":"scope"}`
	checkQuality(t, f.request(f.other, "PATCH", detail, "triage", 1, triage), 200)

	// Simulate a crashed worker that still holds the one per-tenant slot.
	until := time.Now().UTC().Add(time.Minute)
	version := repo.TestVersion{
		Row: repo.NewRow(41), TestID: uuid.NewString(), Rev: 1,
		SourceID: src.ID, Spec: src.Submission,
	}
	run := repo.Run{Row: repo.NewRow(41), Status: "running", KBID: "kb", Deadline: until, ExpiresAt: until}
	item := repo.Item{
		Row: repo.NewRow(41), RunID: run.ID, TestID: version.TestID, TestRev: 1,
		Status: "running", RepeatNo: 1, Attempt: 1, LeaseToken: uuid.NewString(), LeaseUntil: &until,
	}
	slot := repo.Slot{Row: repo.NewRow(41), SlotType: "run", RunID: run.ID, LeaseUntil: until}
	for _, v := range []any{&version, &run, &item, &slot} {
		require.NoError(t, f.db.Create(v).Error)
	}
	cancelPath := "/runs/" + run.ID + "/cancel"
	checkQuality(t, f.request(f.other, "POST", cancelPath, "cancel", 1, ""), 200)
	checkQuality(t, f.request(f.auth, "DELETE", path, "revoke", 1, ""), 200)
	checkQuality(t, f.request(f.auth, "PUT", path, "late", 1, sharedVote), 412)
	state := checkQuality(t, f.request(f.auth, "GET", path, "", 0, ""), 200)
	require.Contains(t, state, `"share_state":"withdrawn"`)
	require.Contains(t, state, `"version":2`)
	checkQuality(t, f.request(f.other, "GET", detail, "", 0, ""), 404)

	// Drain the delayed capture only after withdrawal committed.
	for status, capture := range late {
		capture.Finish(status)
	}
	ticket := fmt.Sprintf(`{"tenant_id":41,"run_id":%q,"test_id":%q,"repeat":1,"generation":1}`, run.ID, item.TestID)
	require.NoError(t, f.worker.Handle(t.Context(), asynq.NewTask(types.TypeQualityEvaluate, []byte(ticket))))
	f.collector.Start()
	require.NoError(t, f.collector.Close())
	require.Zero(t, f.collector.Dropped())
	var n int64
	require.NoError(t, f.db.Model(&repo.Trace{}).Where("message_id=?", f.message).Count(&n).Error)
	require.Zero(t, n)
	require.NoError(t, f.db.Model(&repo.Slot{}).Where("run_id=?", run.ID).Count(&n).Error)
	require.Zero(t, n)
	var after repo.Source
	require.NoError(t, f.db.Where("id=?", src.ID).Take(&after).Error)
	require.Empty(t, after.Submission)
	require.NotNil(t, after.RevokedAt)
	var revoked repo.Item
	require.NoError(t, f.db.Where("id=?", item.ID).Take(&revoked).Error)
	require.Equal(t, "revoked", revoked.Status)
	require.Equal(t, item.Attempt, revoked.Attempt)
	require.Empty(t, revoked.Result)
	require.Empty(t, revoked.LeaseToken)
	require.Nil(t, revoked.LeaseUntil)
	var snapshot repo.TestVersion
	require.NoError(t, f.db.Where("id=?", version.ID).Take(&snapshot).Error)
	require.Empty(t, snapshot.Spec)
	require.NotNil(t, snapshot.RevokedAt)
	checkQuality(t, f.request(f.other, "PATCH", detail, "triage", 1, triage), 404)
}

func (f *qualityHTTP) postVersion(t *testing.T, path, key string, version int, input string) quality.Receipt {
	t.Helper()
	response := f.request(f.other, "POST", path, key, version, input)
	var envelope struct {
		Data quality.Receipt `json:"data"`
	}
	require.NoError(t, json.Unmarshal([]byte(checkQuality(t, response, 200)), &envelope))
	require.NotEmpty(t, envelope.Data.ID)
	require.Equal(t, version+1, envelope.Data.Version)
	return envelope.Data
}

// This chain uses the real DTO decoder, ETags and database primary keys.
func (f *qualityHTTP) versions(t *testing.T) {
	body := `{"question":"差旅提问","scope":{"knowledge_base_ids":["kb"]},"expect":{"behavior":"clarify"},
 "cohort":"holdout","severity":"normal"}`
	test := f.postVersion(t, "/tests", "first-test", 0, body)
	members := fmt.Sprintf(`{"name":"多语言问答","kb_id":"kb","members":[{"test_id":%q,"rev":1,"required":true}]}`, test.ID)
	suite := f.postVersion(t, "/suites", "first-suite", 0, members)
	next := strings.Replace(body, "差旅提问", "问题二", 1)
	path := "/tests/" + test.ID + "/versions"
	require.Equal(t, test.ID, f.postVersion(t, path, "second-test", 1, next).ID)
	checkQuality(t, f.request(f.other, "POST", path, "stale-test", 1, body), 412)
	suitePath := "/suites/" + suite.ID + "/versions"
	input := strings.Replace(members, `"rev":1`, `"rev":2`, 1)
	require.Equal(t, suite.ID, f.postVersion(t, suitePath, "second-suite", 1, input).ID)
	require.Contains(t, checkQuality(t, f.request(f.other, "GET", "/tests/"+test.ID+"?rev=1", "", 0, ""), 200), "差旅提问")
	require.Contains(t, checkQuality(t, f.request(f.other, "GET", "/tests/"+test.ID, "", 0, ""), 200), "问题二")
	require.Contains(
		t,
		checkQuality(t, f.request(f.other, "GET", "/suites/"+suite.ID+"?rev=1", "", 0, ""), 200),
		`"rev":1`,
	)
}

func (f *qualityHTTP) derived(t *testing.T) {
	path := f.turn(t)
	checkQuality(t, f.request(f.auth, "PUT", path, "share-original", 0, sharedVote), 200)
	src := f.source(t)
	const input = `{"question":"住宿上限是多少？","scope":{"knowledge_base_ids":["kb"]},
		"expect":{"behavior":"clarify"},"cohort":"incident","severity":"normal",%s}`
	link := fmt.Sprintf(`"case_id":%q,"source_id":%q`, src.CaseID, src.ID)
	original := f.postVersion(t, "/tests", "original", 0, fmt.Sprintf(input, link))

	// A report can supply just the pinned question, without copying case or source IDs.
	derive := func(rev int) string {
		return fmt.Sprintf(input, fmt.Sprintf(`"derived_from":{"test_id":%q,"rev":%d}`, original.ID, rev))
	}
	body := derive(original.Version)
	checkQuality(t, f.request(f.auth, "POST", "/tests", "viewer", 0, body), 403)
	derived := f.postVersion(t, "/tests", "derived", 0, body)
	require.NotEqual(t, original.ID, derived.ID)
	checkQuality(t, f.request(f.other, "POST", "/tests", "unpinned", 0, derive(0)), 400)
	checkQuality(t, f.request(f.other, "POST", "/tests", "missing-rev", 0, derive(original.Version+1)), 404)
	for _, id := range []string{original.ID, derived.ID} {
		res := checkQuality(t, f.request(f.other, "GET", "/tests/"+id+"?rev=1", "", 0, ""), 200)
		require.Contains(t, res, `"case_id":"`+src.CaseID+`"`)
		require.Contains(t, res, `"source_id":"`+src.ID+`"`)
	}
	// The authorized question preview is response-only and invalidated with the report,
	// including an all-skipped comparison that never acquired a worker slot.
	until := time.Now().UTC().Add(time.Hour)
	run := repo.Run{
		Row: repo.NewRow(41), KBID: "kb", Status: "succeeded", Verdict: "inconclusive",
		Report: types.JSON("{}"), ExpiresAt: until, Deadline: until,
	}
	require.NoError(t, f.db.Create(&run).Error)
	for _, arm := range []string{"baseline", "candidate"} {
		row := repo.Item{
			Row: repo.NewRow(41), RunID: run.ID, TestID: derived.ID, TestRev: 1,
			Status: "skipped", ErrorCode: "no_effect", Arm: arm, RepeatNo: 3,
		}
		require.NoError(t, f.db.Create(&row).Error)
	}
	url := "/runs/" + run.ID
	pair := url + "/items?test_id=" + derived.ID + "&repeat_no=3"
	for _, link := range []string{url, pair} {
		res := checkQuality(t, f.request(f.other, "GET", link, "", 0, ""), 200)
		require.Contains(t, res, "住宿上限是多少")
	}
	checkQuality(t, f.request(f.auth, "DELETE", path, "withdraw-original", 1, ""), 200)
	for _, link := range []string{url, pair} {
		res := checkQuality(t, f.request(f.other, "GET", link, "", 0, ""), 200)
		require.NotContains(t, res, "住宿上限是多少")
	}
	for _, id := range []string{original.ID, derived.ID} {
		checkQuality(t, f.request(f.other, "GET", "/tests/"+id+"?rev=1", "", 0, ""), 404)
	}
	for _, key := range []string{"derived", "derive-again"} {
		checkQuality(t, f.request(f.other, "POST", "/tests", key, 0, body), 404)
	}
}
