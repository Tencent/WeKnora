package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

type finalizePreflightBodies struct {
	durableFinalizePages
	reads int
	err   error
}

func (p *finalizePreflightBodies) GetPageBySlug(context.Context, string, string) (*types.WikiPage, error) {
	p.reads++
	return nil, p.err
}

func TestWikiFinalizeProofPreflightDoesNotReadBodiesBeforeAuthority(t *testing.T) {
	for _, scenario := range []struct {
		name, model string
		proof       bool
		wantBody    int
		wantProof   bool
	}{
		{name: "proof still required", model: "model", proof: true, wantProof: true},
		{name: "missing model still refused", proof: true},
		{name: "ordinary body refusal retained", model: "model", wantBody: 1},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			bodyRefused := errors.New("protected body must not be used as a marker probe")
			pages := &finalizePreflightBodies{err: bodyRefused}
			pending := &folderPrunePendingRepoStub{}
			// Large affected sets must not cause a serialized body-read pass
			// before the batch's actual source authority has been established.
			for i := range 1000 {
				data, err := json.Marshal(wikiFinalizeRow{Slug: fmt.Sprintf("concept/item-%d", i)})
				require.NoError(t, err)
				pending.rows = append(pending.rows, &types.TaskPendingOp{
					ID: int64(i + 1), Op: wikiFinalizeOpSlug, Payload: data,
				})
			}
			model := &retiredFinalizeModel{}
			svc := &wikiIngestService{
				pendingRepo: pending, wikiService: pages,
				kbService:    &durableFinalizeKB{model: scenario.model},
				modelService: &durableFinalizeModels{model: model},
				knowledgeSvc: &knowledgeService{config: &config.Config{
					PersonalMCP: &config.PersonalMCPConfig{Enabled: scenario.proof},
				}},
			}
			err := svc.ProcessWikiFinalize(context.Background(), asynq.NewTask(types.TypeWikiFinalize,
				[]byte(`{"tenant_id":1,"knowledge_base_id":"kb"}`)))
			require.Error(t, err)
			require.Equal(t, scenario.wantBody, pages.reads)
			if scenario.wantProof {
				// This adapter cannot issue a generation proof. Skipping the
				// redundant marker lookup must still fail before model dispatch.
				require.ErrorIs(t, err, repository.ErrWikiMCPUnverified)
			} else if scenario.proof {
				require.Contains(t, err.Error(), "synthesis model unavailable")
			} else {
				require.ErrorIs(t, err, bodyRefused)
			}
			require.Empty(t, pending.deletedRowIDs)
			require.Zero(t, model.calls)
			require.Zero(t, pages.updates)
			require.Len(t, pending.rows, 1000)
		})
	}
}
