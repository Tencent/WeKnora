package native

import (
	"context"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/documentacl/externalsync"
	"github.com/Tencent/WeKnora/internal/documentacl/policy"
	"github.com/Tencent/WeKnora/internal/documentacl/store"
	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

// ReferenceConnectorType identifies the reference ACL manifest connector in the native registry.
const ReferenceConnectorType = "acl_reference"

type referenceSourceKey struct{}

type referenceInventoryError struct{ error }

func (e *referenceInventoryError) Unwrap() error { return e.error }

type referenceSource struct {
	tenant int64
	kb     string
	id     string
}

// WithReferenceSource records a server-loaded data source after native task
// authorization. Connector settings do not carry the tenant or source scope.
func WithReferenceSource(ctx context.Context, source *types.DataSource) context.Context {
	if source == nil || source.Type != ReferenceConnectorType || source.TenantID == 0 ||
		source.TenantID > math.MaxInt32 ||
		source.KnowledgeBaseID == "" || source.ID == "" {
		return ctx
	}
	return context.WithValue(
		ctx,
		referenceSourceKey{},
		referenceSource{tenant: int64(source.TenantID), kb: source.KnowledgeBaseID, id: source.ID},
	)
}

// ReferenceConnector imports documents and ACLs from a server-configured reference manifest.
type ReferenceConnector struct {
	manifestPath string
	repository   *store.Store
	audit        AuditFactory
}

var _ datasource.StreamingConnector = (*ReferenceConnector)(nil)

// NewReferenceConnector binds the reference connector to its trusted manifest path.
func NewReferenceConnector(path string) *ReferenceConnector {
	return &ReferenceConnector{manifestPath: path}
}

// WithImportPersistence enables the atomic external policy creation plan.
func (c *ReferenceConnector) WithImportPersistence(db *gorm.DB, audit AuditFactory) *ReferenceConnector {
	return &ReferenceConnector{manifestPath: c.manifestPath, repository: store.New(db), audit: audit}
}

// PrepareImport binds the exact manifest document to the creation transaction.
// The caller must pass scope from the authorized, persisted data source.
func (c *ReferenceConnector) PrepareImport(ctx context.Context, item *types.FetchedItem) (context.Context, error) {
	scope, ok := ctx.Value(referenceSourceKey{}).(referenceSource)
	if !ok || c.audit == nil || item == nil || item.URL != "" || len(item.Content) == 0 {
		return nil, errors.New("reference import lacks a trusted creation plan")
	}
	documents, err := externalsync.ReferenceDocuments(c.manifestPath, scope.tenant, scope.kb, scope.id)
	if err != nil {
		return nil, err
	}
	for _, document := range documents {
		if document.ExternalID != item.ExternalID || document.FileName != item.FileName ||
			document.Content != string(item.Content) {
			continue
		}
		audit := NewExternalAuditWriter(ctx, scope.kb, "connector", "", "", c.audit)
		return PrepareInitialExternalACL(ctx, uint64(scope.tenant), scope.kb, scope.id, document.ExternalID,
			document.Namespace, "datasource:"+scope.id, audit)
	}
	return nil, errors.New("reference import item changed before creation")
}

// RefreshImported synchronizes permissions for an already committed document.
// The binding must agree with the trusted import plan before any write.
func (c *ReferenceConnector) RefreshImported(
	ctx context.Context,
	documentID string,
	item *types.FetchedItem,
	sameContent bool,
) error {
	plan, ok := ctx.Value(initialExternalACLKey{}).(initialExternalACL)
	if !ok || c.repository == nil || item == nil || plan.update.ExternalDocumentID != item.ExternalID {
		return store.ErrInvalid
	}
	target, err := c.repository.ExternalTarget(ctx, plan.update.TenantID, plan.update.KnowledgeBaseID, documentID)
	if err != nil {
		return err
	}
	if target.SourceID != plan.update.SourceID || target.ExternalDocumentID != item.ExternalID ||
		target.IdentityNamespace != plan.update.IdentityNamespace {
		return store.ErrPolicyInconsistent
	}
	provider := externalsync.ReferenceProviderForContent(c.manifestPath, item.FileName, string(item.Content))
	if !sameContent {
		provider = func(context.Context, store.ExternalTarget) (externalsync.Result, error) {
			return externalsync.Result{}, errors.New("reference content changed after initial import")
		}
	}
	syncer := externalsync.New(c.repository, provider, plan.audit)
	return syncer.Sync(ctx, externalsync.Request{
		TenantID: target.TenantID, KnowledgeBaseID: target.KnowledgeBaseID,
		KnowledgeID: target.KnowledgeID, Actor: plan.update.Actor,
	})
}

// Type returns the native connector registry identifier.
func (*ReferenceConnector) Type() string { return ReferenceConnectorType }

// Validate requires a configured manifest and a live request context.
func (c *ReferenceConnector) Validate(ctx context.Context, config *types.DataSourceConfig) error {
	if config == nil || c.manifestPath == "" || len(config.Credentials) != 0 || len(config.Settings) != 0 {
		return datasource.ErrInvalidConfig
	}
	return ctx.Err()
}

// ListResources lists the reference documents bound to the configured source.
func (c *ReferenceConnector) ListResources(
	ctx context.Context,
	config *types.DataSourceConfig,
	parentID string,
) ([]types.Resource, error) {
	items, err := c.FetchAll(ctx, config, nil)
	if err != nil {
		return nil, err
	}
	resources := make([]types.Resource, 0, len(items))
	if parentID == "" {
		for _, item := range items {
			resources = append(
				resources,
				types.Resource{ExternalID: item.ExternalID, Name: item.Title, Type: "document"},
			)
		}
	}
	return resources, nil
}

// ResolveResourceAncestors validates the selected documents in a flat inventory with no ancestors.
func (c *ReferenceConnector) ResolveResourceAncestors(
	ctx context.Context,
	config *types.DataSourceConfig,
	resourceIDs []string,
) ([]string, error) {
	_, err := c.FetchAll(ctx, config, resourceIDs)
	return nil, err
}

// FetchAll returns the configured reference documents, limited to the requested resources.
func (c *ReferenceConnector) FetchAll(
	ctx context.Context,
	config *types.DataSourceConfig,
	resourceIDs []string,
) ([]types.FetchedItem, error) {
	documents, err := c.readInventory(ctx, config)
	if err != nil {
		return nil, err
	}
	return referenceFetchedItems(documents, resourceIDs)
}

func (c *ReferenceConnector) readInventory(
	ctx context.Context,
	config *types.DataSourceConfig,
) ([]externalsync.ReferenceDocument, error) {
	if err := c.Validate(ctx, config); err != nil {
		return nil, err
	}
	scope, ok := ctx.Value(referenceSourceKey{}).(referenceSource)
	if !ok {
		return nil, errors.New("reference connector requires an authorized data source")
	}
	documents, err := externalsync.ReferenceDocuments(c.manifestPath, scope.tenant, scope.kb, scope.id)
	if err != nil {
		return nil, &referenceInventoryError{err}
	}
	return documents, ctx.Err()
}

func referenceFetchedItems(
	documents []externalsync.ReferenceDocument,
	resourceIDs []string,
) ([]types.FetchedItem, error) {
	selected := make(map[string]struct{}, len(resourceIDs))
	for _, id := range resourceIDs {
		selected[id] = struct{}{}
	}
	items := make([]types.FetchedItem, 0, len(documents))
	for _, document := range documents {
		if _, match := selected[document.ExternalID]; len(resourceIDs) > 0 && !match {
			continue
		}
		delete(selected, document.ExternalID)
		contentType := "text/plain"
		if strings.EqualFold(filepath.Ext(document.FileName), ".md") {
			contentType = "text/markdown"
		}
		items = append(items, types.FetchedItem{
			ExternalID: document.ExternalID, SourceResourceID: document.ExternalID, Title: document.FileName,
			FileName: document.FileName, Content: []byte(
				document.Content,
			), ContentType: contentType, RetryOnFailure: true,
		})
	}
	if len(selected) > 0 {
		return nil, errors.New("selected reference document is outside the source inventory")
	}
	return items, nil
}

// FetchIncremental replays the bounded inventory so ACL-only changes are
// visible even when the source document content has no new revision.
func (c *ReferenceConnector) FetchIncremental(
	ctx context.Context,
	config *types.DataSourceConfig,
	_ *types.SyncCursor,
) ([]types.FetchedItem, *types.SyncCursor, error) {
	if config == nil {
		return nil, nil, datasource.ErrInvalidConfig
	}
	items, err := c.FetchAll(ctx, config, config.ResourceIDs)
	return items, nil, err
}

// FetchStream yields reference documents using the same inventory as FetchAll.
func (c *ReferenceConnector) FetchStream(
	ctx context.Context,
	config *types.DataSourceConfig,
	_ *types.SyncCursor,
	handler datasource.StreamHandler,
) (*types.SyncCursor, error) {
	scope, scoped := ctx.Value(referenceSourceKey{}).(referenceSource)
	var targets []store.ExternalTarget
	if scoped && c.repository != nil {
		var err error
		targets, err = c.repository.ExternalTargetsForSource(ctx, scope.tenant, scope.kb, scope.id)
		if err != nil {
			return nil, err
		}
	}
	documents, err := c.readInventory(ctx, config)
	if err != nil {
		var inventoryErr *referenceInventoryError
		if errors.As(err, &inventoryErr) && len(targets) > 0 {
			err = errors.Join(err, c.recordInventoryFailure(ctx, scope, targets))
		}
		return nil, err
	}
	if len(targets) > 0 {
		// Compare against the complete trusted inventory before applying the
		// data source's resource selection to the items emitted below.
		present := make(map[string]struct{}, len(documents))
		for _, document := range documents {
			present[document.ExternalID] = struct{}{}
		}
		var missing []store.ExternalTarget
		for _, target := range targets {
			if _, exists := present[target.ExternalDocumentID]; !exists {
				missing = append(missing, target)
			}
		}
		if len(missing) > 0 {
			if err := c.recordInventoryFailure(ctx, scope, missing); err != nil {
				return nil, err
			}
		}
	}
	items, err := referenceFetchedItems(documents, config.ResourceIDs)
	if err != nil {
		return nil, err
	}
	for _, item := range items {
		if err := handler.Emit(ctx, item); err != nil {
			return nil, err
		}
	}
	return nil, ctx.Err()
}

func (c *ReferenceConnector) recordInventoryFailure(
	ctx context.Context,
	scope referenceSource,
	targets []store.ExternalTarget,
) error {
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	audit := NewExternalAuditWriter(recordCtx, scope.kb, "connector", "", "", c.audit)
	var recordErr error
	for _, target := range targets {
		_, err := c.repository.UpdateExternal(recordCtx, store.ExternalUpdate{
			TenantID: target.TenantID, KnowledgeBaseID: target.KnowledgeBaseID, KnowledgeID: target.KnowledgeID,
			SourceID: target.SourceID, ExternalDocumentID: target.ExternalDocumentID,
			IdentityNamespace: target.IdentityNamespace,
			Actor:             "datasource:" + scope.id, ExpectedVersion: target.Version, Status: policy.Status(
				"error",
			),
		}, audit)
		if err != nil && !errors.Is(err, store.ErrConflict) && !errors.Is(err, store.ErrNotFound) {
			recordErr = errors.Join(
				recordErr,
				fmt.Errorf("record reference inventory failure for %s: %w", target.KnowledgeID, err),
			)
		}
	}
	return recordErr
}
