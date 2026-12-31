package repository

import (
	"context"
	"errors"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// mcpServiceRepository implements the MCPServiceRepository interface
type mcpServiceRepository struct {
	db *gorm.DB
}

// NewMCPServiceRepository creates a new MCP service repository
func NewMCPServiceRepository(db *gorm.DB) interfaces.MCPServiceRepository {
	return &mcpServiceRepository{db: db}
}

// Create creates a new MCP service
func (r *mcpServiceRepository) Create(ctx context.Context, service *types.MCPService) error {
	return r.db.WithContext(ctx).Create(service).Error
}

// GetByID retrieves an MCP service by ID and tenant ID
// Builtin MCP services are visible to all tenants
func (r *mcpServiceRepository) GetByID(ctx context.Context, tenantID uint64, id string) (*types.MCPService, error) {
	var service types.MCPService
	err := r.db.WithContext(ctx).
		Where("id = ?", id).
		Where("tenant_id = ? OR is_builtin = true", tenantID).
		First(&service).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}

	return &service, nil
}

// List retrieves all MCP services for a tenant
// Includes builtin MCP services visible to all tenants
func (r *mcpServiceRepository) List(ctx context.Context, tenantID uint64) ([]*types.MCPService, error) {
	var services []*types.MCPService
	err := r.db.WithContext(ctx).
		Where("tenant_id = ? OR is_builtin = true", tenantID).
		Order("created_at DESC").
		Find(&services).Error
	if err != nil {
		return nil, err
	}

	return services, nil
}

// ListEnabled retrieves all enabled MCP services for a tenant
// Includes enabled builtin MCP services visible to all tenants
func (r *mcpServiceRepository) ListEnabled(ctx context.Context, tenantID uint64) ([]*types.MCPService, error) {
	var services []*types.MCPService
	err := r.db.WithContext(ctx).
		Where("(tenant_id = ? OR is_builtin = true) AND enabled = ?", tenantID, true).
		Order("created_at DESC").
		Find(&services).Error
	if err != nil {
		return nil, err
	}

	return services, nil
}

// ListByIDs retrieves MCP services by multiple IDs for a tenant
// Includes builtin MCP services visible to all tenants
func (r *mcpServiceRepository) ListByIDs(
	ctx context.Context,
	tenantID uint64,
	ids []string,
) ([]*types.MCPService, error) {
	if len(ids) == 0 {
		return []*types.MCPService{}, nil
	}

	var services []*types.MCPService
	err := r.db.WithContext(ctx).
		Where("(tenant_id = ? OR is_builtin = true) AND id IN ?", tenantID, ids).
		Find(&services).Error
	if err != nil {
		return nil, err
	}

	return services, nil
}

// Update updates an MCP service
func (r *mcpServiceRepository) Update(ctx context.Context, service *types.MCPService) error {
	// Build update map with only non-zero fields (except enabled which should always be updated if set)
	updateMap := make(map[string]interface{})

	// Always include enabled field if it's being updated (service layer ensures it's set correctly)
	updateMap["enabled"] = service.Enabled

	if service.Name != "" {
		updateMap["name"] = service.Name
	}
	// Description can be empty, so we check if it's different from existing
	// For now, we'll always update it if provided
	updateMap["description"] = service.Description
	updateMap["usage_instructions"] = service.UsageInstructions

	if service.TransportType != "" {
		updateMap["transport_type"] = service.TransportType
	}
	if service.URL != nil {
		updateMap["url"] = *service.URL
	}
	if service.StdioConfig != nil {
		updateMap["stdio_config"] = service.StdioConfig
	}
	if service.EnvVars != nil {
		updateMap["env_vars"] = service.EnvVars
	}
	if service.Headers != nil {
		updateMap["headers"] = service.Headers
	}
	if service.AuthConfig != nil {
		updateMap["auth_config"] = service.AuthConfig
	}
	if service.AdvancedConfig != nil {
		updateMap["advanced_config"] = service.AdvancedConfig
	}

	var updatedAt time.Time
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var current types.MCPService
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("id", "url", "transport_type", "auth_config", "headers", "updated_at").
			Where("id = ? AND tenant_id = ?", service.ID, service.TenantID).First(&current).Error
		if err != nil {
			return err
		}
		// The service layer merges partial edits into the row it read. An
		// unrelated edit must not restore a concurrently revoked mapping.
		if !current.UpdatedAt.Equal(service.UpdatedAt) {
			return types.ErrMCPServiceChanged
		}
		moved := service.TransportType != "" && current.TransportType != service.TransportType
		if service.URL != nil && (current.URL == nil || *current.URL != *service.URL) {
			moved = true
		}
		if moved {
			if err := checkMCPEndpointMove(tx, &current, service); err != nil {
				return err
			}
		} else if service.AuthConfig != nil &&
			current.AuthConfig.OAuthMetadataURL() != service.AuthConfig.OAuthMetadataURL() {
			// Unlike the partial PUT, auth_config is replaced as a whole here.
			// Clearing a pin also changes the issuer (back to discovery).
			if current.AuthConfig.HasOAuthIdentity() {
				return types.ErrMCPOAuthEndpointMove
			}
			if err := checkStoredOAuthGrants(tx, service); err != nil {
				return err
			}
		}
		updatedAt = time.Now().UTC().Truncate(time.Microsecond)
		if !updatedAt.After(current.UpdatedAt) {
			updatedAt = current.UpdatedAt.Add(time.Microsecond)
		}
		updateMap["updated_at"] = updatedAt
		return tx.Model(&types.MCPService{}).
			Where("id = ? AND tenant_id = ?", service.ID, service.TenantID).Updates(updateMap).Error
	})
	if err == nil {
		service.UpdatedAt = updatedAt
	}
	return err
}

// Check the current row under the update lock. A stale credential edit may
// otherwise restore the old address and credentials after another caller moves it.
func checkMCPEndpointMove(tx *gorm.DB, current, next *types.MCPService) error {
	if current.AuthConfig.HasOAuthIdentity() || next.AuthConfig.IsOAuth() {
		return types.ErrMCPOAuthEndpointMove
	}
	// Nil maps and configs are omitted by Updates and could retain old values.
	auth := next.AuthConfig
	if (next.Headers == nil && len(current.Headers) != 0) || len(next.Headers) > 0 ||
		(current.AuthConfig != nil && auth == nil) ||
		(auth != nil && (auth.APIKey != "" || auth.Token != "" || auth.ClientSecret != "" ||
			len(auth.CustomHeaders) != 0 || len(auth.DynamicHeaders) != 0)) {
		return errors.New("reload the MCP service before updating credentials")
	}
	return checkStoredOAuthGrants(tx, next)
}

func checkStoredOAuthGrants(tx *gorm.DB, next *types.MCPService) error {
	// Changing the visible auth mode does not revoke prior users' OAuth grants.
	for _, model := range []any{&types.MCPOAuthClient{}, &types.MCPOAuthToken{}} {
		var count int64
		if err := tx.Model(model).Where("tenant_id = ? AND service_id = ?", next.TenantID, next.ID).
			Count(&count).Error; err != nil {
			return err
		}
		if count != 0 {
			return types.ErrMCPOAuthEndpointMove
		}
	}
	return nil
}

// Delete deletes an MCP service (soft delete)
func (r *mcpServiceRepository) Delete(ctx context.Context, tenantID uint64, id string) error {
	return r.db.WithContext(ctx).
		Where("id = ? AND tenant_id = ?", id, tenantID).
		Delete(&types.MCPService{}).Error
}
