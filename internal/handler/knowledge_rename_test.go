package handler

import (
	"context"
	"net/http"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type renameRecordingKnowledge struct {
	mutationAdmissionKnowledge
	updated *types.Knowledge
}

func (s *renameRecordingKnowledge) UpdateKnowledge(_ context.Context, k *types.Knowledge) error {
	clone := *k
	s.updated = &clone
	return nil
}

func TestUpdateKnowledgeTitleRequest(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		wantStatus int
		wantCalled bool
		wantTitle  string
	}{
		{
			name: "rename", body: `{"title":"Q3 财报"}`,
			wantStatus: http.StatusOK, wantCalled: true, wantTitle: "Q3 财报",
		},
		{name: "empty title is rejected", body: `{"title":""}`, wantStatus: http.StatusBadRequest},
		{name: "blank title is rejected", body: `{"title":"   "}`, wantStatus: http.StatusBadRequest},
		{
			name: "omitted title keeps the name", body: `{"description":"summary"}`,
			wantStatus: http.StatusOK, wantCalled: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			kg := &renameRecordingKnowledge{mutationAdmissionKnowledge: mutationAdmissionKnowledge{
				rows: []*types.Knowledge{admissionKnowledge(false)},
			}}
			h := &KnowledgeHandler{kgService: kg}
			r := documentHandlerRouter()
			r.PUT("/:id", h.UpdateKnowledge)

			w := mutationRequest(r, http.MethodPut, "/doc", tt.body)
			require.Equal(t, tt.wantStatus, w.Code, w.Body.String())
			if !tt.wantCalled {
				require.Nil(t, kg.updated, "service must not be called")
				return
			}
			require.NotNil(t, kg.updated)
			require.Equal(t, tt.wantTitle, kg.updated.Title)
		})
	}
}
