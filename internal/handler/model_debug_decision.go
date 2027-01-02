package handler

import (
	"context"
	stderrors "errors"
	"fmt"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/models/api/dashscopedecision"
	modelruntime "github.com/Tencent/WeKnora/internal/models/runtime"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
)

type decisionDebugOptions struct {
	Instructions string            `json:"instructions"`
	Intents      map[string]string `json:"intents"`
}

func debugDecision(
	ctx context.Context, c *gin.Context, model *types.Model, input string, opts *decisionDebugOptions,
	started time.Time, request, observations gin.H,
) {
	if opts == nil || strings.TrimSpace(input) == "" || strings.TrimSpace(opts.Instructions) == "" || len(opts.Intents) < 2 {
		_ = c.Error(errors.NewBadRequestError("decision debug requires text, instructions, and at least two intents"))
		return
	}
	for name := range opts.Intents {
		if strings.TrimSpace(name) == "" {
			_ = c.Error(errors.NewBadRequestError("decision intent names must not be blank"))
			return
		}
	}

	params := model.Parameters
	resolved, err := modelruntime.Resolve(modelruntime.Ref{
		Provider: params.Provider, Model: model.Name, ModelType: model.Type,
		BaseURL: params.BaseURL, Extra: params.ExtraConfig, Override: params.Spec,
	})
	if err != nil {
		writeModelDebugResult(c, started, request, nil, err, observations)
		return
	}
	endpoint, err := resolved.Endpoint(model.Type, modelruntime.Connection{
		ModelID: model.ID, Credentials: api.Credentials{APIKey: params.APIKey},
		Headers: params.CustomHeaders, Extra: params.ExtraConfig,
	})
	if err != nil {
		writeModelDebugResult(c, started, request, nil, err, observations)
		return
	}

	ctx, cancel := api.WithLLMTimeout(ctx, api.DefaultChatTimeout)
	defer cancel()
	result, err := dashscopedecision.New(endpoint).Classify(ctx, input, opts.Instructions, opts.Intents)
	if err != nil {
		// Provider errors may echo request content. Expose only a stable reason.
		var httpErr *api.HTTPError
		switch {
		case stderrors.As(err, &httpErr):
			err = fmt.Errorf("System One returned HTTP %d", httpErr.StatusCode)
		case stderrors.Is(err, context.DeadlineExceeded):
			err = fmt.Errorf("System One request timed out")
		default:
			err = fmt.Errorf("System One decision failed")
		}
		writeModelDebugResult(c, started, request, nil, err, observations)
		return
	}
	writeModelDebugResult(c, started, request, result, nil, observations)
}
