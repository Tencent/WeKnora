package types

import "context"

// ModelActivity carries server-resolved attribution only. It never grants access
// to a resource or changes the execution tenant.
type ModelActivity struct {
	KBOwner      uint64       `json:"kb_owner,omitempty" gorm:"-" swaggerignore:"true"`
	Origin       *ModelOrigin `json:"origin,omitempty" gorm:"-" swaggerignore:"true"`
	Source       string       `json:"source,omitempty"`
	ChannelID    string       `json:"channel_id,omitempty"`
	AgentID      string       `json:"agent_id,omitempty"`
	KBID         string       `json:"kb_id,omitempty" gorm:"column:kb_id"`
	DocumentID   string       `json:"document_id,omitempty"`
	DataSourceID string       `json:"data_source_id,omitempty"`
	TaskID       string       `json:"task_id,omitempty"`
	AutomationID string       `json:"automation_id,omitempty"`
}

// ModelActivityFromContext returns the resolved source and resource IDs.
func ModelActivityFromContext(ctx context.Context) ModelActivity {
	a, _ := ctx.Value(ModelActivityContextKey).(ModelActivity)
	return a
}

// WithModelActivity attaches an immutable activity snapshot to ctx.
func WithModelActivity(ctx context.Context, a ModelActivity) context.Context {
	return context.WithValue(ctx, ModelActivityContextKey, a)
}

// WithModelAgent records the selected agent while preserving the original channel.
func WithModelAgent(ctx context.Context, agent *CustomAgent) context.Context {
	if agent == nil {
		return ctx
	}
	a := ModelActivityFromContext(ctx)
	a.AgentID = agent.ID
	return WithModelActivity(ctx, a)
}

// ModelOrigin captures billing metadata across a job boundary. Never install
// these values as a worker's authenticated caller or API-key capabilities.
type ModelOrigin struct {
	TenantID  uint64 `json:"tenant_id"`
	Principal string `json:"principal,omitempty"`
	APIKeyID  uint64 `json:"api_key_id,omitempty"`
	SessionID string `json:"session_id,omitempty"`
}

// ModelActivityForTask preserves the originating identity across child jobs,
// independently of optional tracing. Cross-workspace jobs need only the marker.
func ModelActivityForTask(ctx context.Context) ModelActivity {
	activity := ModelActivityFromContext(ctx)
	if activity.Origin != nil {
		return activity
	}
	tenant := CallerFromContext(ctx).TenantID
	if session, ok := SessionTenantIDFromContext(ctx); ok && session != 0 && session != tenant {
		activity.Source = "shared"
		return activity
	}
	if tenant == 0 {
		return activity
	}
	if execution, ok := TenantIDFromContext(ctx); ok && execution != tenant {
		activity.Source = "shared"
		return activity
	}
	origin := ModelOrigin{TenantID: tenant}
	if p, ok := PrincipalFromContext(ctx); ok {
		origin.Principal = p.StorageID()
	}
	origin.APIKeyID = TaskInitiatorFromContext(ctx).APIKeyID
	origin.SessionID, _ = SessionIDFromContext(ctx)
	if origin.Principal != "" || origin.APIKeyID != 0 || origin.SessionID != "" {
		activity.Origin = &origin
	}
	return activity
}
