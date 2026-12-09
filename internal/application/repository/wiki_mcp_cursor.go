package repository

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

// ErrWikiCursorChanged requires a new traversal after a coverage change.
var ErrWikiCursorChanged = errors.New("wiki cursor snapshot changed; restart without cursor")

// ErrWikiCursorInvalid rejects expired, tampered or differently scoped tokens.
var ErrWikiCursorInvalid = errors.New("invalid or expired wiki cursor")

// WikiCursorWindow contains verified results and their bounded continuation.
type WikiCursorWindow struct {
	Pages           []*types.WikiPage
	NextCursor      string
	Snapshot        string
	Scanned         int
	Reasons         []string
	RestartRequired bool
}

type wikiCursorState struct {
	Version  int      `json:"v"`
	Snapshot string   `json:"s"`
	Offset   int      `json:"o"`
	Binding  string   `json:"b"`
	Expires  int64    `json:"e"`
	Reasons  []string `json:"r,omitempty"`
	scanned  int
	more     bool
}

var wikiCursorKey struct {
	sync.Once
	value []byte
}

func wikiCursorEncryptionKey() []byte {
	wikiCursorKey.Do(func() {
		if secret := os.Getenv("JWT_SECRET"); secret != "" {
			h := sha256.Sum256([]byte("knowhub/wiki-cursor/v1\x00" + secret))
			wikiCursorKey.value = h[:]
		} else {
			wikiCursorKey.value = make([]byte, 32)
			if _, err := rand.Read(wikiCursorKey.value); err != nil {
				panic(err)
			}
		}
	})
	return wikiCursorKey.value
}

func encodeWikiCursor(state *wikiCursorState) (string, error) {
	raw, err := json.Marshal(state)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(wikiCursorEncryptionKey())
	if err != nil {
		return "", err
	}
	sealed, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, sealed.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(sealed.Seal(nonce, nonce, raw, []byte("knowhub/wiki-cursor/v1"))), nil
}

func openWikiCursor(token string) (*wikiCursorState, error) {
	if len(token) > 2048 {
		return nil, ErrWikiCursorInvalid
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return nil, ErrWikiCursorInvalid
	}
	block, err := aes.NewCipher(wikiCursorEncryptionKey())
	if err != nil {
		return nil, ErrWikiCursorInvalid
	}
	sealed, err := cipher.NewGCM(block)
	if err != nil || len(raw) < sealed.NonceSize()+sealed.Overhead() {
		return nil, ErrWikiCursorInvalid
	}
	plain, err := sealed.Open(nil, raw[:sealed.NonceSize()], raw[sealed.NonceSize():], []byte("knowhub/wiki-cursor/v1"))
	if err != nil {
		return nil, ErrWikiCursorInvalid
	}
	var state wikiCursorState
	if json.Unmarshal(plain, &state) != nil || state.Version != 1 || state.Offset < 0 ||
		state.Offset > wikiMCPMaxPages ||
		len(state.Snapshot) != 64 ||
		state.Expires <= time.Now().Unix() ||
		state.Expires > time.Now().Add(16*time.Minute).Unix() {
		return nil, ErrWikiCursorInvalid
	}
	return &state, nil
}

func decodeWikiCursor(token, binding string) (*wikiCursorState, error) {
	state, err := openWikiCursor(token)
	if err != nil {
		return nil, err
	}
	if state.Binding != binding {
		return nil, ErrWikiCursorInvalid
	}
	return state, nil
}

// ExtendWikiCursorReasons carries output/link omissions into later pages.
// This can only add diagnostics to an already authenticated position; it does
// not change its caller binding, snapshot, scan position or original expiry.
func ExtendWikiCursorReasons(token string, reasons []string) (string, error) {
	state, err := openWikiCursor(token)
	if err != nil {
		return "", err
	}
	seen := map[string]bool{}
	for _, r := range append(append([]string{}, state.Reasons...), reasons...) {
		switch r {
		case "missing_provenance", "invalid_provenance", "source_version_changed", "unauthorized_source",
			"page_validation_failed", "verification_required", "source_verification_required":
			seen[r] = true
		}
	}
	state.Reasons = nil
	for r := range seen {
		state.Reasons = append(state.Reasons, r)
	}
	sort.Strings(state.Reasons)
	return encodeWikiCursor(state)
}

type wikiCursorContextKey struct{}

// WikiCursorSupported reports whether the store provides stable snapshots.
func (s *PersonalWikiStore) WikiCursorSupported() bool {
	return s != nil && s.DB != nil && s.DB.Name() == "postgres"
}

// VerifiedPagesCursor scans at most 200 bodies per call. The authenticated encrypted
// position contains no unavailable page/source identifiers. Every continuation
// requires fresh caller authority, unchanged source epochs, page/proof metadata
// and connector bindings; proofs and output guards remain mandatory.
func (s *PersonalWikiStore) VerifiedPagesCursor(ctx context.Context, tenant uint64, kb string,
	authorized []string, scope, query string, limit int, token string,
) (*WikiCursorWindow, error) {
	if s.DB.Name() != "postgres" || len(scope) != 64 || limit < 1 || limit > 200 || len(query) > 4096 {
		return nil, ErrWikiCursorInvalid
	}
	ids := append([]string{}, authorized...)
	sort.Strings(ids)
	binding := wikiDigest([]any{tenant, kb, ids, scope, query})
	state := &wikiCursorState{Version: 1, Binding: binding, Expires: time.Now().Add(15 * time.Minute).Unix()}
	var err error
	if token != "" {
		state, err = decodeWikiCursor(token, binding)
		if err != nil {
			return nil, err
		}
	}
	ctx, diagnostics := WithWikiReadDiagnostics(ctx)
	for _, reason := range state.Reasons {
		RecordWikiReadReason(ctx, reason)
	}
	ctx = context.WithValue(ctx, wikiCursorContextKey{}, state)
	pages, _, err := s.verifiedPagesMatching(ctx, tenant, kb, authorized, "", query, "", nil, limit)
	if err != nil {
		return nil, err
	}
	// Catch writes that committed while candidate proofs were being computed.
	var current string
	err = s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var e error
		current, e = wikiCursorSnapshot(tx, tenant, kb)
		return e
	}, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	if current != state.Snapshot {
		if token != "" {
			return nil, ErrWikiCursorChanged
		}
		// During generation, preserve useful verified results on the first
		// request while explicitly declining complete/stable coverage. Live
		// output authorization and per-page proof revalidation still follow.
		reasons := diagnostics.Reasons()
		reasons = append(reasons, "coverage_snapshot_changed")
		return &WikiCursorWindow{
			Pages:           pages,
			Snapshot:        state.Snapshot,
			Scanned:         state.scanned,
			Reasons:         reasons,
			RestartRequired: true,
		}, nil
	}
	reasons := diagnostics.Reasons()
	state.Reasons = nil
	for _, r := range reasons {
		if r != "candidate_window_reached" {
			state.Reasons = append(state.Reasons, r)
		}
	}
	out := &WikiCursorWindow{Pages: pages, Snapshot: state.Snapshot, Scanned: state.scanned, Reasons: state.Reasons}
	if state.more {
		out.NextCursor, err = encodeWikiCursor(state)
		if err != nil {
			return nil, err
		}
		if state.scanned == 200 {
			out.Reasons = append(append([]string{}, out.Reasons...), "candidate_window_reached")
		}
	}
	return out, nil
}

func wikiCursorSnapshot(tx *gorm.DB, tenant uint64, kb string) (string, error) {
	if err := checkWikiMCPEpochCoverage(tx); err != nil {
		return "", err
	}
	epoch, err := readWikiMCPEpoch(tx, kb)
	if err != nil {
		return "", err
	}
	stamps, err := wikiDocumentInputStamps(tx, kb, tenant)
	if err != nil {
		return "", err
	}
	// PostgreSQL physical row stamps cover every proof-only write (including
	// delete/reinsert), without repeatedly detoasting historical 507-source
	// proof JSON. They invalidate a traversal; they never grant read authority.
	// ctid changes from maintenance may conservatively require a fresh cursor.
	var seals []struct {
		PageID, RowVersion, RowPosition string
		ProofSize                       int
	}
	if err = tx.Table("wiki_mcp_provenance").Select("page_id,xmin::text AS row_version,ctid::text AS "+
		"row_position,pg_column_size(source_versions) AS proof_size").
		Where("tenant_id=? AND knowledge_base_id=?", tenant, kb).
		Order("page_id").Limit(wikiMCPMaxPages + 1).Find(&seals).Error; err != nil {
		return "", err
	}
	if len(seals) > wikiMCPMaxPages {
		return "", ErrWikiMCPUnverified
	}
	var connectors []map[string]interface{}
	if err = tx.Table("data_sources").
		Select("id,type,status,legacy_access_state,md5(config::text) AS config_hash,deleted_at").
		Where("tenant_id=? AND knowledge_base_id=?", tenant, kb).
		Order("id").Limit(129).Find(&connectors).Error; err != nil {
		return "", err
	}
	if len(connectors) > 128 {
		return "", ErrWikiMCPUnverified
	}
	return wikiDigest([]any{tenant, kb, epoch, stamps, seals, connectors}), nil
}
