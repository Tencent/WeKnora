// Package quality coordinates read-only retrieval experiments and human
// feedback. The online answer path does not depend on this service being up.
package quality

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/sirupsen/logrus"
	"go.uber.org/dig"

	repo "github.com/Tencent/WeKnora/internal/application/repository/quality"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// Public errors carry stable codes without SQL, model or user data.
var (
	ErrInvalid     = errors.New("invalid_quality_request")
	ErrDenied      = errors.New("quality_access_denied")
	ErrMissing     = errors.New("quality_resource_not_found")
	ErrUnavailable = errors.New("quality_unavailable")
	ErrConflict    = errors.New("quality_conflict")
	ErrStale       = errors.New("quality_stale_version")
	ErrBusy        = errors.New("quality_busy")
)

// Features describes the capabilities enabled for one tenant.
type Features struct {
	Withdrawal bool `json:"withdrawal,omitempty"`
	Drafts     bool `json:"drafts"`
	Apply      bool `json:"apply"`
	Studio     bool `json:"studio"`
	Feedback   bool `json:"feedback"`
	Evaluation bool `json:"evaluation"`
	Answers    bool `json:"answers"`
	Index      bool `json:"index"`
	Embed      bool `json:"embed"`
	IM         bool `json:"im"`
}

// FeaturesFor resolves dependent feature flags for the selected tenant.
// Tenant filters are checked server-side on every request, including workers.
func FeaturesFor(tenant uint64) Features {
	if tenant == 0 {
		return Features{}
	}
	enabled := func(name string) bool {
		for option := range strings.SplitSeq(os.Getenv("WEKNORA_QUALITY_"+name), ",") {
			switch strings.TrimSpace(option) {
			case "true", "*", strconv.FormatUint(tenant, 10):
				return true
			}
		}
		return false
	}
	studio := enabled("STUDIO")
	feedback := enabled("FEEDBACK")
	evaluation := studio && enabled("EVALUATION")
	return Features{
		Drafts: evaluation &&
			enabled("DRAFTS"),
		Apply:      evaluation && enabled("APPLY"),
		Studio:     studio,
		Feedback:   feedback,
		Evaluation: evaluation,
		Answers:    evaluation && enabled("ANSWERS"),
		Index:      evaluation && enabled("INDEX") && indexAvailable(),
		Embed:      feedback && enabled("EMBED"),
		IM:         feedback && enabled("IM"),
	}
}

// Dependencies groups the production adapters used by the quality service.
type Dependencies struct {
	dig.In
	Store     *repo.Store
	Tasks     interfaces.TaskEnqueuer
	Collector *Collector
	Wiki      interfaces.WikiPageService

	Runner    Runner
	Members   interfaces.TenantMemberService
	KBs       interfaces.KnowledgeBaseRepository
	Tags      interfaces.KnowledgeTagRepository
	Documents interfaces.KnowledgeService
	Chunks    interfaces.ChunkService
	Models    interfaces.ModelService
	Tenants   interfaces.TenantService
	Users     interfaces.UserService
	Audit     interfaces.AuditLogService
}

// Service coordinates authorized feedback, diagnosis and evaluation.
type Service struct {
	indexes experimentIndexes
	deps    Dependencies
	mu      sync.Mutex
	probes  map[uint64]int
	pending chan struct{}
	stop    chan struct{}
	done    chan struct{}
}

// New constructs the service without starting its dispatcher.
func New(d Dependencies) *Service {
	return &Service{
		deps:    d,
		probes:  make(map[uint64]int),
		pending: make(chan struct{}, 1),
		stop:    make(chan struct{}),
		done:    make(chan struct{}),
	}
}

// Actor identifies a verified Web principal or a channel-scoped voter.
type Actor struct {
	Tenant  uint64
	User    string
	Channel string
	Role    types.TenantRole
}

// Web enforces active membership even if the compatibility RBAC middleware
// permits a system administrator, an API key or a deployment with RBAC off.
func (s *Service) Web(ctx context.Context, role types.TenantRole) (Actor, error) {
	t, ok := types.TenantIDFromContext(ctx)
	uid, _ := types.UserIDFromContext(ctx)
	p, _ := types.PrincipalFromContext(ctx)
	if !ok || t == 0 || uid == "" || types.CallerFromContext(ctx).TenantID != t ||
		p.Type != types.PrincipalWebUser || p.ID != uid || p.ActingVia != "" ||
		types.PrincipalAuthSourceFromContext(ctx) != types.AuthSourceWeb {
		return Actor{}, ErrDenied
	}
	m, err := s.deps.Members.GetMembership(ctx, uid, t)
	if err != nil {
		return Actor{}, ErrUnavailable
	}
	if m == nil || m.Status != types.TenantMemberStatusActive || !m.Role.HasPermission(role) {
		return Actor{}, ErrDenied
	}
	return Actor{Tenant: t, User: uid, Role: m.Role}, nil
}

// OwnKB requires an owned, non-temporary document or FAQ base.
func (s *Service) OwnKB(ctx context.Context, tenant uint64, id string) (*types.KnowledgeBase, error) {
	if id == "" || len(id) > 36 {
		return nil, ErrInvalid
	}
	kb, err := s.deps.KBs.GetKnowledgeBaseByIDAndTenant(ctx, id, tenant)
	if err != nil || kb == nil || kb.IsTemporary || kb.TenantID != tenant || kb.ID != id ||
		(kb.Type != "" && kb.Type != types.KnowledgeBaseTypeDocument && kb.Type != types.KnowledgeBaseTypeFAQ) {
		return nil, ErrMissing
	}
	return kb, nil
}

// Fingerprint hashes structured configuration for reproducibility checks.
func Fingerprint(value any) string {
	raw, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	hash := sha256.Sum256(raw)
	return hex.EncodeToString(hash[:])
}

// TraceKey derives a tenant-specific HMAC key or disables online capture.
func TraceKey(tenant uint64) []byte {
	key := os.Getenv("WEKNORA_QUALITY_FINGERPRINT_KEY")
	if len(key) < 32 {
		return nil
	}
	m := hmac.New(sha256.New, []byte(key))
	m.Write([]byte(strconv.FormatUint(tenant, 10)))
	return m.Sum(nil)
}

func isolated(ctx context.Context) context.Context {
	sink := logrus.New()
	sink.SetOutput(io.Discard)
	ctx = context.WithValue(ctx, types.LoggerContextKey, logrus.NewEntry(sink))
	ctx = context.WithValue(ctx, types.PrivateEvaluationContextKey, true)
	return types.WithMemoryDisabled(ctx)
}
