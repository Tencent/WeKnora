package native

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"slices"

	"github.com/Tencent/WeKnora/internal/types"
)

// ErrDerivedContentUnavailable reports that a knowledge base's derived content cannot be released.
var ErrDerivedContentUnavailable = errors.New("derived content unavailable for restricted knowledge base")

// DerivedChecker decides whether a caller can use derived data from a knowledge base.
type DerivedChecker interface {
	CheckDerived(context.Context, string) (bool, error)
}

// DerivedPolicyReader provides the policy scope used to check knowledge base derivatives.
type DerivedPolicyReader interface {
	KnowledgeBaseUnrestrictedForTransfer(context.Context, int64, string) (bool, error)
}

// DerivedKnowledgeBaseCheck checks derived content that cannot be filtered by source document.
type DerivedKnowledgeBaseCheck struct {
	bases    KnowledgeBaseReader
	policies DerivedPolicyReader
}

// NewDerivedKnowledgeBaseCheck pairs native knowledge base ownership with the derived-content policy check.
func NewDerivedKnowledgeBaseCheck(bases KnowledgeBaseReader, policies DerivedPolicyReader) *DerivedKnowledgeBaseCheck {
	return &DerivedKnowledgeBaseCheck{bases: bases, policies: policies}
}

// CheckDerived adds only the V1 derived-content restriction. The wrapped
// native tool remains responsible for the caller's native KB authorization.
func (c *DerivedKnowledgeBaseCheck) CheckDerived(ctx context.Context, id string) (bool, error) {
	if c == nil || c.bases == nil || c.policies == nil || ctx == nil || id == "" {
		return false, ErrRetrievalUnavailable
	}
	kb, err := c.bases.GetKnowledgeBaseByIDOnly(ctx, id)
	if err != nil {
		return false, err
	}
	if kb == nil || kb.ID != id || kb.TenantID == 0 || kb.TenantID > math.MaxInt32 || kb.DeletedAt.Valid {
		return false, ErrRetrievalUnavailable
	}
	allowed, err := c.policies.KnowledgeBaseUnrestrictedForTransfer(ctx, int64(kb.TenantID), id)
	if err != nil {
		return false, err
	}
	return allowed, nil
}

type derivedTool struct {
	types.Tool
	ids     []string
	checker DerivedChecker
}

// NewDerivedTool wraps a tool so access is checked before execution and before returning results.
func NewDerivedTool(inner types.Tool, kbIDs []string, checker DerivedChecker) types.Tool {
	return &derivedTool{Tool: inner, ids: slices.Clone(kbIDs), checker: checker}
}

func (t *derivedTool) verify(ctx context.Context) error {
	if t == nil || t.Tool == nil || t.checker == nil || len(t.ids) == 0 {
		return ErrRetrievalUnavailable
	}
	for _, id := range t.ids {
		if id == "" {
			return ErrRetrievalUnavailable
		}
		allowed, err := t.checker.CheckDerived(ctx, id)
		if err != nil {
			return err
		}
		if !allowed {
			return ErrDerivedContentUnavailable
		}
	}
	return nil
}

func (t *derivedTool) Execute(ctx context.Context, args json.RawMessage) (*types.ToolResult, error) {
	if err := t.verify(ctx); err != nil {
		return nil, err
	}
	result, err := t.Tool.Execute(ctx, args)
	if err != nil {
		return nil, err
	}
	if err := t.verify(ctx); err != nil {
		return nil, err
	}
	return result, nil
}

func (t *derivedTool) Cleanup(ctx context.Context) {
	if t != nil && t.Tool != nil {
		if inner, ok := t.Tool.(types.Cleanable); ok {
			inner.Cleanup(ctx)
		}
	}
}
