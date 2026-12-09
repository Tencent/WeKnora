package service

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	secutils "github.com/Tencent/WeKnora/internal/utils"
	"gorm.io/gorm"
)

const defaultResourceGrantTTL = 2 * time.Hour

// ErrResourceNotFound indicates a resource:// handle does not resolve to an
// active stored resource (either never existed or already marked deleted).
var ErrResourceNotFound = errors.New("resource not found")

type resourceCatalog struct {
	repo          interfaces.ResourceRepository
	storage       interfaces.StorageBackendRepository
	globalStorage *types.StorageBackend
	grantKBLookup func(context.Context, string) (*types.KnowledgeBase, error)
}

// NewResourceCatalog creates the stable resource-reference domain service.
func NewResourceCatalog(repo interfaces.ResourceRepository) interfaces.ResourceCatalog {
	return &resourceCatalog{repo: repo}
}

// SetResourceGrantKBLookup wires public capability checks before serving requests.
func (s *resourceCatalog) SetResourceGrantKBLookup(lookup func(context.Context, string) (*types.KnowledgeBase, error)) {
	s.grantKBLookup = lookup
}

func randomResourceToken() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func resourceLocationHash(path string) string {
	sum := sha256.Sum256([]byte(path))
	return hex.EncodeToString(sum[:])
}

func (s *resourceCatalog) Register(
	ctx context.Context,
	tenantID uint64,
	physicalPath string,
	meta interfaces.ResourceRegistration,
) (string, error) {
	physicalPath = strings.TrimSpace(physicalPath)
	if tenantID == 0 || physicalPath == "" {
		return "", fmt.Errorf("resource registration requires tenant and physical path")
	}
	if _, ok := types.ParseResourcePath(physicalPath); ok {
		return physicalPath, nil
	}
	locationHash := resourceLocationHash(physicalPath)
	existing, err := s.repo.GetByTenantLocation(ctx, tenantID, locationHash)
	if err != nil {
		return "", err
	}
	if existing != nil {
		if existing.StorageBackendID == "" && meta.StorageBackendID != "" {
			if _, err := s.repo.BindStorageBackend(ctx, existing.ID, meta.StorageBackendID); err != nil {
				return "", err
			}
		}
		return types.BuildResourcePath(existing.Handle), nil
	}

	backendID, inner, scoped := types.ParseStorageBackendPath(physicalPath)
	providerPath := physicalPath
	if scoped {
		providerPath = inner
	}
	if backendID == "" {
		backendID = meta.StorageBackendID
	}
	provider := types.ParseProviderScheme(providerPath)
	if provider == "" {
		return "", fmt.Errorf("resource physical path has unsupported provider scheme")
	}
	lifecycle := types.ResourceLifecyclePersistent
	if meta.Temporary {
		lifecycle = types.ResourceLifecycleTemporary
	}
	for attempt := 0; attempt < 4; attempt++ {
		handle, tokenErr := randomResourceToken()
		if tokenErr != nil {
			return "", tokenErr
		}
		resource := &types.StoredResource{
			Handle:           handle,
			TenantID:         tenantID,
			StorageBackendID: backendID,
			Provider:         provider,
			PhysicalPath:     physicalPath,
			LocationHash:     locationHash,
			Kind:             meta.Kind,
			MimeType:         meta.MimeType,
			OriginalName:     meta.OriginalName,
			Size:             meta.Size,
			ContentHash:      meta.ContentHash,
			Lifecycle:        lifecycle,
		}
		if err := s.repo.Create(ctx, resource); err == nil {
			return types.BuildResourcePath(handle), nil
		} else if !strings.Contains(strings.ToLower(err.Error()), "unique") {
			return "", err
		}
		existing, lookupErr := s.repo.GetByTenantLocation(ctx, tenantID, locationHash)
		if lookupErr == nil && existing != nil {
			if existing.StorageBackendID == "" && backendID != "" {
				if _, err := s.repo.BindStorageBackend(ctx, existing.ID, backendID); err != nil {
					return "", err
				}
			}
			return types.BuildResourcePath(existing.Handle), nil
		}
	}
	return "", fmt.Errorf("failed to allocate unique resource handle")
}

// ReuseByContentHash implements interfaces.ResourceCatalog. It is the
// content-addressed counterpart of Register's location lookup: two extractions
// of one image from different pages land on different physical paths, so only
// the bytes can tell that they are the same stored object.
//
// A blank hash, a zero tenant or an unknown payload all report "no reusable
// resource" rather than an error, so the caller can fall through to its normal
// write path. A missing tenant guard here would let one tenant's bytes satisfy
// another tenant's lookup, which is why the tenant is part of the query.
func (s *resourceCatalog) ReuseByContentHash(
	ctx context.Context,
	tenantID uint64,
	contentHash string,
) (string, bool, error) {
	contentHash = strings.TrimSpace(contentHash)
	if tenantID == 0 || contentHash == "" {
		return "", false, nil
	}
	existing, err := s.repo.GetActiveByContentHash(ctx, tenantID, contentHash)
	if err != nil {
		return "", false, err
	}
	if existing == nil {
		return "", false, nil
	}
	// A temporary row is scratch storage: nothing keeps its bytes alive once
	// its owner finishes, so aliasing a long-lived reference onto it would let
	// that cleanup delete a payload the reusable caller still serves. Only
	// persistent resources are reusable.
	if existing.Lifecycle != types.ResourceLifecyclePersistent {
		return "", false, nil
	}
	return types.BuildResourcePath(existing.Handle), true, nil
}

func (s *resourceCatalog) Resolve(ctx context.Context, reference string) (*types.StoredResource, error) {
	handle, ok := types.ParseResourcePath(reference)
	if !ok {
		return nil, fmt.Errorf("invalid resource reference")
	}
	resource, err := s.repo.GetByHandle(ctx, handle)
	if err != nil {
		return nil, err
	}
	if resource == nil {
		return nil, ErrResourceNotFound
	}
	return resource, nil
}

func (s *resourceCatalog) ResolvePath(ctx context.Context, value string) (string, *types.StoredResource, error) {
	if _, ok := types.ParseResourcePath(value); !ok {
		return value, nil, nil
	}
	resource, err := s.Resolve(ctx, value)
	if err != nil {
		return "", nil, err
	}
	return resource.PhysicalPath, resource, nil
}

func (s *resourceCatalog) Bind(ctx context.Context, reference, ownerType, ownerID, relation string) error {
	resource, err := s.Resolve(ctx, reference)
	if err != nil {
		return err
	}
	if strings.TrimSpace(ownerType) == "" || strings.TrimSpace(ownerID) == "" {
		return fmt.Errorf("resource binding requires owner type and id")
	}
	if relation == "" {
		relation = "attachment"
	}
	return s.repo.CreateBinding(ctx, &types.ResourceBinding{
		ResourceID: resource.ID,
		TenantID:   resource.TenantID,
		OwnerType:  ownerType,
		OwnerID:    ownerID,
		Relation:   relation,
	})
}

func (s *resourceCatalog) IsReferencedByKnowledgeBase(
	ctx context.Context, tenantID uint64, kbID, reference string,
) (bool, error) {
	origins, err := s.GetMessageFileBindings(ctx, tenantID, reference, "")
	return err == nil && slices.Contains(origins.KnowledgeBaseIDs, kbID), err
}

// IsReferencedByTenantKnowledgeBase is the KB-agnostic form of
// IsReferencedByKnowledgeBase: the reference must be a registered resource of
// the tenant and a live document of some KB in it.
func (s *resourceCatalog) IsReferencedByTenantKnowledgeBase(
	ctx context.Context,
	tenantID uint64,
	reference string,
) (bool, error) {
	_, resource, err := s.exactResourceLocation(ctx, tenantID, reference)
	if err != nil || resource == nil {
		return false, err
	}
	return s.repo.IsReferencedByTenantKnowledgeBase(ctx, tenantID, resource.ID)
}

func (s *resourceCatalog) IsKnowledgeOriginalInKB(ctx context.Context, tenantID uint64, kbID, reference string) (bool, error) {
	physical, resource, err := s.exactResourceLocation(ctx, tenantID, reference)
	if err != nil {
		return false, err
	}
	ids, err := s.exactKnowledgeOriginalOrigins(ctx, tenantID, physical, resource)
	return slices.Contains(ids, kbID), err
}

// exactResourceLocation resolves a handle or a registered physical spelling,
// preserving unregistered physical paths for exact original lookup.
func (s *resourceCatalog) exactResourceLocation(
	ctx context.Context, tenantID uint64, reference string,
) (string, *types.StoredResource, error) {
	physical, resource, err := s.ResolvePath(ctx, reference)
	if err != nil {
		return "", nil, err
	}
	if resource == nil {
		resource, err = s.repo.GetByTenantLocation(ctx, tenantID, resourceLocationHash(physical))
		if err != nil {
			return "", nil, err
		}
	}
	if resource != nil && (resource.TenantID != tenantID || resource.PhysicalPath != physical) {
		return "", nil, nil
	}
	return physical, resource, nil
}

func (s *resourceCatalog) exactKnowledgeOriginalOrigins(
	ctx context.Context, tenantID uint64, physical string, resource *types.StoredResource,
) ([]string, error) {
	lookup, ok := s.repo.(interfaces.KnowledgeOriginalRepository)
	if !ok {
		return nil, nil
	}
	if backendID, _ := types.WrappedLocalOriginal(physical, tenantID); backendID != "" &&
		resource != nil && resource.StorageBackendID != "" && resource.StorageBackendID != backendID {
		return nil, nil
	}
	return lookup.FindVerifiedKnowledgeOriginalKBIDs(ctx, tenantID, physical, knowledgeOriginalReferences(physical, resource))
}

func knowledgeOriginalReferences(physical string, resource *types.StoredResource) []string {
	references := []string{physical}
	if resource != nil && resourceLocationHash(physical) == resource.LocationHash {
		references = append(references, types.BuildResourcePath(resource.Handle))
	}
	return references
}

func (s *resourceCatalog) lookupKnowledgeOriginals(ctx context.Context, tenantID uint64, references []string) ([]string, error) {
	lookup, ok := s.repo.(interfaces.KnowledgeOriginalRepository)
	if !ok {
		return nil, nil
	}
	return lookup.FindKnowledgeOriginalKBIDs(ctx, tenantID, references)
}

// GetMessageFileBindings merges explicit bindings with live, exact originals.
// A registered handle without a document binding can still identify an
// original, but only through its verified physical location or exact handle.
func (s *resourceCatalog) GetMessageFileBindings(
	ctx context.Context, tenantID uint64, reference, messageID string,
) (*types.MessageFileBindings, error) {
	physical, resource, err := s.exactResourceLocation(ctx, tenantID, reference)
	if err != nil {
		return nil, err
	}
	bindings := &types.MessageFileBindings{}
	if resource != nil {
		bindings, err = s.repo.GetMessageFileBindings(ctx, tenantID, resource.ID, messageID)
		if err != nil {
			return nil, err
		}
		if bindings == nil {
			return nil, errors.New("cannot verify resource bindings")
		}
	}
	ids, err := s.exactKnowledgeOriginalOrigins(ctx, tenantID, physical, resource)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		if !slices.Contains(bindings.KnowledgeBaseIDs, id) {
			bindings.KnowledgeBaseIDs = append(bindings.KnowledgeBaseIDs, id)
		}
	}
	return bindings, nil
}

// GetResourceOriginKBIDs checks live document bindings for a handle or physical
// path. Alternative storage spellings can veto public delivery, but do not
// establish the exact binding required by the scoped file APIs.
func (s *resourceCatalog) GetResourceOriginKBIDs(ctx context.Context, tenantID uint64, reference string) ([]string, error) {
	physical, resource, err := s.ResolvePath(ctx, reference)
	if err != nil {
		return nil, err
	}
	return s.resourceOriginKBIDs(ctx, tenantID, physical, resource)
}

func (s *resourceCatalog) resourceOriginKBIDs(ctx context.Context, tenantID uint64, physical string, resource *types.StoredResource) ([]string, error) {
	seenResources := make(map[string]bool)
	seenKBs := make(map[string]bool)
	var kbIDs []string
	addKBs := func(ids []string) {
		for _, id := range ids {
			if !seenKBs[id] {
				seenKBs[id] = true
				kbIDs = append(kbIDs, id)
			}
		}
	}
	add := func(row *types.StoredResource) error {
		if row == nil || seenResources[row.ID] {
			return nil
		}
		if row.TenantID != tenantID {
			return errors.New("resource workspace mismatch")
		}
		seenResources[row.ID] = true
		origins, err := s.repo.GetMessageFileBindings(ctx, tenantID, row.ID, "")
		if err != nil {
			return err
		}
		if origins == nil {
			return errors.New("cannot verify public resource ownership")
		}
		addKBs(origins.KnowledgeBaseIDs)
		backendID, _ := types.WrappedLocalOriginal(row.PhysicalPath, tenantID)
		if backendID != "" || secutils.IsLocalKnowledgeOriginal(row.PhysicalPath, tenantID) {
			ids, err := s.lookupKnowledgeOriginals(ctx, tenantID, knowledgeOriginalReferences(row.PhysicalPath, row))
			if err != nil {
				return err
			}
			addKBs(ids)
		}
		return nil
	}
	if err := add(resource); err != nil {
		return nil, err
	}

	// Both local physical spellings can open the same historical original.
	// Also resolve registered handles at those exact locations for vetoes.
	var paths []string
	if owner, aliases := secutils.LocalKnowledgeOriginalAliases(physical); owner == tenantID && owner != 0 {
		if lookup, ok := s.repo.(interfaces.KnowledgeOriginalRepository); ok && types.LocalOriginalDocumentID(aliases[0], tenantID) != "" {
			backends, err := lookup.LocalOriginalBackendIDs(ctx, tenantID)
			if err != nil {
				return nil, err
			}
			for _, id := range backends {
				aliases = append(aliases, types.BuildStorageBackendPath(id, aliases[0]))
			}
		}
		ids, err := s.lookupKnowledgeOriginals(ctx, tenantID, aliases)
		if err != nil {
			return nil, err
		}
		addKBs(ids)
		paths = append(paths, aliases...)
	}
	if resource == nil && !slices.Contains(paths, physical) {
		paths = append(paths, physical)
	}
	if _, inner, scoped := types.ParseStorageBackendPath(physical); scoped {
		paths = append(paths, inner)
	} else if resource != nil && resource.StorageBackendID != "" {
		paths = append(paths, types.BuildStorageBackendPath(resource.StorageBackendID, physical))
	} else if s.storage != nil {
		backends, err := s.storage.List(ctx, tenantID)
		if err != nil {
			return nil, err
		}
		provider := types.ParseProviderScheme(physical)
		for _, backend := range backends {
			if backend != nil && backend.Provider == provider {
				paths = append(paths, types.BuildStorageBackendPath(backend.ID, physical))
			}
		}
	}
	slices.Sort(paths)
	for _, path := range slices.Compact(paths) {
		row, err := s.repo.GetByTenantLocation(ctx, tenantID, resourceLocationHash(path))
		if err != nil {
			return nil, err
		}
		if err := add(row); err != nil {
			return nil, err
		}
	}
	return kbIDs, nil
}

// Release implements interfaces.ResourceCatalog.
//
// Unbinding and counting are deliberately not a single transaction. A racing
// bind that lands between them makes the count too high, which keeps a live
// file — the safe direction. The opposite ordering could delete bytes another
// owner had just claimed.
func (s *resourceCatalog) Release(
	ctx context.Context, reference, ownerType, ownerID string,
) (int64, error) {
	if strings.TrimSpace(ownerType) == "" || strings.TrimSpace(ownerID) == "" {
		return -1, fmt.Errorf("resource release requires owner type and id")
	}
	if _, ok := types.ParseResourcePath(reference); !ok {
		// A raw provider path predates the catalog and has no bindings to
		// account for; the caller keeps its previous delete behaviour.
		return -1, nil
	}
	resource, err := s.Resolve(ctx, reference)
	if err != nil {
		return -1, err
	}
	if err := s.repo.DeleteBinding(ctx, resource.ID, ownerType, ownerID); err != nil {
		return -1, err
	}
	return s.repo.CountBindings(ctx, resource.ID)
}

func (s *resourceCatalog) ListReferencesByOwner(
	ctx context.Context, ownerType string, ownerIDs ...string,
) ([]string, error) {
	ids := make([]string, 0, len(ownerIDs))
	for _, id := range ownerIDs {
		if strings.TrimSpace(id) != "" {
			ids = append(ids, id)
		}
	}
	if strings.TrimSpace(ownerType) == "" || len(ids) == 0 {
		return nil, nil
	}
	handles, err := s.repo.ListHandlesByOwner(ctx, ownerType, ids, []string{
		types.ResourceRelationAttachment,
		types.ResourceRelationExtractedImage,
	})
	if err != nil {
		return nil, err
	}
	refs := make([]string, 0, len(handles))
	seen := make(map[string]struct{}, len(handles))
	for _, handle := range handles {
		ref := types.BuildResourcePath(handle)
		if _, exists := seen[ref]; exists {
			continue
		}
		seen[ref] = struct{}{}
		refs = append(refs, ref)
	}
	return refs, nil
}

func (s *resourceCatalog) MarkDeleted(ctx context.Context, reference string) error {
	resource, err := s.Resolve(ctx, reference)
	if err != nil {
		return err
	}
	return s.repo.MarkDeleted(ctx, resource.ID)
}

func (s *resourceCatalog) CreateAccessGrant(ctx context.Context, reference string, ttl time.Duration) (string, error) {
	resource, err := s.Resolve(ctx, reference)
	if err != nil {
		return "", err
	}
	if err := s.checkPublicResourceGrant(ctx, resource); err != nil {
		return "", err
	}
	if ttl <= 0 {
		ttl = defaultResourceGrantTTL
	}
	// Opportunistic cleanup keeps high-volume IM rendering from accumulating
	// expired capability rows; failure is non-fatal to the current grant.
	_ = s.repo.DeleteExpiredGrants(ctx, time.Now().UTC())

	// Prefer reusing this resource's live grant. Rendering an answer or
	// re-reading a message history would otherwise insert one row per image per
	// request, which turns a read endpoint into a write-heavy one.
	token, err := s.reuseOrCreateDerivedGrant(ctx, resource.ID, ttl)
	if err != nil {
		return "", err
	}
	if token != "" {
		return token, nil
	}

	// No reusable grant: either this deployment cannot derive tokens, or the
	// derived one is not usable. Mint a fresh random token.
	for attempt := 0; attempt < 4; attempt++ {
		token, tokenErr := randomResourceToken()
		if tokenErr != nil {
			return "", tokenErr
		}
		grant := &types.ResourceAccessGrant{
			TokenHash:   resourceLocationHash(token),
			ResourceID:  resource.ID,
			AccessScope: "read",
			ExpiresAt:   time.Now().UTC().Add(ttl),
		}
		if err := s.repo.CreateGrant(ctx, grant); err == nil {
			return token, nil
		} else if !isUniqueViolation(err) {
			return "", err
		}
	}
	return "", fmt.Errorf("failed to allocate unique resource access token")
}

// reuseOrCreateDerivedGrant returns the token of a live grant for resourceID,
// creating the row on first use within the current window. It returns ("", nil)
// when the caller must fall back to a random token.
//
// The token is derived rather than random so it can be recomputed without ever
// storing it: the table holds only the hash, as before, and the plaintext token
// cannot be reconstructed from a database dump without SYSTEM_AES_KEY.
// Authorization still lives entirely in the row — a revoked or expired grant
// stops resolving even though the token derives to the same value.
func (s *resourceCatalog) reuseOrCreateDerivedGrant(
	ctx context.Context, resourceID string, ttl time.Duration,
) (string, error) {
	token, expiresAt, ok := derivedGrantToken(resourceID, ttl)
	if !ok {
		return "", nil
	}
	tokenHash := resourceLocationHash(token)
	now := time.Now().UTC()

	existing, err := s.repo.GetValidGrant(ctx, tokenHash, now)
	if err != nil {
		return "", err
	}
	if existing != nil {
		if existing.ResourceID != resourceID {
			// A hash collision across resources is practically impossible, but
			// reusing it would hand out access to the wrong file.
			return "", nil
		}
		return token, nil
	}

	err = s.repo.CreateGrant(ctx, &types.ResourceAccessGrant{
		TokenHash:   tokenHash,
		ResourceID:  resourceID,
		AccessScope: "read",
		ExpiresAt:   expiresAt,
	})
	switch {
	case err == nil:
		return token, nil
	case isUniqueViolation(err):
		// Another request may have won the race; a revoked row blocks re-insert.
		winner, lookupErr := s.repo.GetValidGrant(ctx, tokenHash, now)
		if lookupErr != nil {
			return "", lookupErr
		}
		if winner != nil && winner.ResourceID == resourceID {
			return token, nil
		}
		return "", nil
	default:
		return "", err
	}
}

// derivedGrantToken computes the token for resourceID in the current time
// window, together with the expiry a newly created row must carry. The window is
// half the TTL, so a reused grant always has at least ttl/2 of life left and one
// row covers every request in that window.
//
// Returns ok=false when SYSTEM_AES_KEY is not configured, in which case grants
// stay random and per-request as they were.
func derivedGrantToken(resourceID string, ttl time.Duration) (string, time.Time, bool) {
	key := secutils.SystemHMACKey()
	window := ttl / 2
	if key == nil || window <= 0 || resourceID == "" {
		return "", time.Time{}, false
	}
	windowStart := time.Now().UTC().Truncate(window)
	mac := hmac.New(sha256.New, key)
	fmt.Fprintf(mac, "resource_grant:v1:%s:%d", resourceID, windowStart.Unix())
	token := base64.RawURLEncoding.EncodeToString(mac.Sum(nil)[:16])
	return token, windowStart.Add(ttl), true
}

// isUniqueViolation reports whether err is a duplicate-key error. Prefer
// gorm.ErrDuplicatedKey when TranslateError is enabled; fall back to the
// driver message for raw errors.
func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "duplicate") || strings.Contains(msg, "unique constraint")
}

func (s *resourceCatalog) ResolveAccessGrant(ctx context.Context, token string) (*types.StoredResource, error) {
	grant, err := s.repo.GetValidGrant(ctx, resourceLocationHash(strings.TrimSpace(token)), time.Now().UTC())
	if err != nil {
		return nil, err
	}
	if grant == nil {
		return nil, fmt.Errorf("resource access grant is invalid or expired")
	}
	resource, err := s.repo.GetByID(ctx, grant.ResourceID)
	if err != nil {
		return nil, err
	}
	if resource == nil {
		return nil, ErrResourceNotFound
	}
	if err := s.checkPublicResourceGrant(ctx, resource); err != nil {
		return nil, err
	}
	return resource, nil
}

func (s *resourceCatalog) checkPublicResourceGrant(ctx context.Context, resource *types.StoredResource) error {
	kbIDs, err := s.resourceOriginKBIDs(ctx, resource.TenantID, resource.PhysicalPath, resource)
	if err != nil {
		return err
	}
	for _, kbID := range kbIDs {
		if s.grantKBLookup == nil {
			return errors.New("cannot verify public resource ownership")
		}
		kb, err := s.grantKBLookup(ctx, kbID)
		if err != nil {
			return err
		}
		if kb == nil || kb.ID != kbID || kb.TenantID != resource.TenantID || kb.MemberSharingEnabled {
			return errors.New("knowledge base does not permit public resource grants")
		}
	}
	return nil
}
