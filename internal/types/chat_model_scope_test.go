package types

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestChatModelScopePreservesCallerAndClone(t *testing.T) {
	ctx := context.WithValue(t.Context(), TenantIDContextKey, uint64(2))
	caller := CallerFromContext(ctx)
	cm := (&ChatManage{PipelineRequest: PipelineRequest{
		ChatModelID: "owner-model", ChatModelTenantID: 1, TenantID: 2,
	}}).Clone()
	modelCtx := cm.ChatModelContext(ctx)
	require.Equal(t, uint64(1), MustTenantIDFromContext(modelCtx))
	require.Equal(t, caller, CallerFromContext(modelCtx))
	require.Equal(t, uint64(2), MustTenantIDFromContext(ctx))
	require.Equal(t, uint64(2), cm.TenantID)
}

func TestChatModelOwnerCannotBeSuppliedThroughJSON(t *testing.T) {
	ctx := context.WithValue(t.Context(), TenantIDContextKey, uint64(2))
	var request PipelineRequest
	require.NoError(t, json.Unmarshal([]byte(`{"chat_model_id":"requested","chat_model_tenant_id":1}`), &request))
	require.Zero(t, request.ChatModelTenantID)
	require.Equal(t, uint64(2), MustTenantIDFromContext(request.ChatModelContext(ctx)))
	request.ChatModelTenantID = 1
	wire, err := json.Marshal(request)
	require.NoError(t, err)
	require.NotContains(t, string(wire), "chat_model_tenant_id")
}
