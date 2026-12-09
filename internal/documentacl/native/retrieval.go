package native

import (
	"context"
	"errors"

	"github.com/Tencent/WeKnora/internal/documentacl/retrieval"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// ErrRetrievalUnavailable reports that a retrieval request cannot be safely scoped.
var ErrRetrievalUnavailable = errors.New("document ACL retrieval is unavailable")

// RetrievalAuthorization implementations must check native knowledge-base
// access and key scope before calculating document ACLs. Check must recheck
// both native and document authorization at the time of result use.
type RetrievalAuthorization interface {
	Scope(context.Context, string) ([]string, error)
	Check(context.Context, string, string) (bool, error)
}

// GuardedEngine applies the caller's document ACL to a native retrieval engine.
type GuardedEngine struct {
	interfaces.RetrieveEngineService
	authorization RetrievalAuthorization
}

// NewGuardedEngine wraps an engine with pre-retrieval scoping and a result recheck.
func NewGuardedEngine(engine interfaces.RetrieveEngineService, authorization RetrievalAuthorization) *GuardedEngine {
	return &GuardedEngine{RetrieveEngineService: engine, authorization: authorization}
}

// Retrieve scopes PostgreSQL results before ranking. Other engines are
// eligible only when every requested knowledge base inherits native access.
func (g *GuardedEngine) Retrieve(ctx context.Context, params types.RetrieveParams) ([]*types.RetrieveResult, error) {
	if g == nil || g.RetrieveEngineService == nil || g.authorization == nil {
		return nil, ErrRetrievalUnavailable
	}
	if len(params.KnowledgeBaseIDs) == 0 {
		resolver, ok := g.authorization.(interface {
			ResolveKnowledgeBases(context.Context, []string) ([]string, error)
		})
		if !ok || len(params.KnowledgeIDs) == 0 {
			return nil, ErrRetrievalUnavailable
		}
		bases, err := resolver.ResolveKnowledgeBases(ctx, params.KnowledgeIDs)
		if err != nil {
			return nil, err
		}
		if len(bases) == 0 {
			return nil, ErrRetrievalUnavailable
		}
		params.KnowledgeBaseIDs = bases
	}
	if g.EngineType() != types.PostgresRetrieverEngineType {
		return g.retrieveUnrestricted(ctx, params)
	}
	relational, ok := g.authorization.(interface {
		PostgresPredicate(context.Context, []string) (retrieval.PostgresPredicate, error)
	})
	if !ok {
		return nil, ErrRetrievalUnavailable
	}
	return g.retrieveWithPredicate(ctx, params, relational.PostgresPredicate)
}

func (g *GuardedEngine) retrieveWithPredicate(ctx context.Context, params types.RetrieveParams,
	build func(context.Context, []string) (retrieval.PostgresPredicate, error),
) ([]*types.RetrieveResult, error) {
	return g.retrieveWithRecheck(
		ctx,
		params,
		func(ctx context.Context, p types.RetrieveParams) ([]*types.RetrieveResult, error) {
			predicate, err := build(ctx, p.KnowledgeBaseIDs)
			if err != nil {
				return nil, err
			}
			return g.RetrieveEngineService.Retrieve(retrieval.WithPostgresPredicate(ctx, predicate), p)
		},
	)
}

func (g *GuardedEngine) retrieveUnrestricted(
	ctx context.Context,
	params types.RetrieveParams,
) ([]*types.RetrieveResult, error) {
	checker, ok := g.authorization.(interface {
		CheckUnrestrictedRetrieval(context.Context, string) (bool, error)
	})
	if !ok {
		return nil, ErrRetrievalUnavailable
	}
	check := func() error {
		for _, kb := range params.KnowledgeBaseIDs {
			allowed, err := checker.CheckUnrestrictedRetrieval(ctx, kb)
			if err != nil {
				return err
			}
			if !allowed {
				return ErrRetrievalUnavailable
			}
		}
		return nil
	}
	if err := check(); err != nil {
		return nil, err
	}
	sets, err := g.retrieveWithRecheck(ctx, params, g.RetrieveEngineService.Retrieve)
	if err != nil {
		return nil, err
	}
	if err := check(); err != nil {
		return nil, err
	}
	return sets, nil
}

func (g *GuardedEngine) retrieveWithRecheck(ctx context.Context, params types.RetrieveParams,
	retrieve func(context.Context, types.RetrieveParams) ([]*types.RetrieveResult, error),
) ([]*types.RetrieveResult, error) {
	bases := make(map[string]bool)
	unique := make([]string, 0, len(params.KnowledgeBaseIDs))
	for _, kb := range params.KnowledgeBaseIDs {
		if kb == "" {
			return nil, ErrRetrievalUnavailable
		}
		if !bases[kb] {
			bases[kb] = true
			unique = append(unique, kb)
		}
	}
	requested := make(map[string]bool)
	for _, id := range params.KnowledgeIDs {
		if id == "" {
			return nil, ErrRetrievalUnavailable
		}
		requested[id] = true
	}
	params.KnowledgeBaseIDs = unique
	sets, err := retrieve(ctx, params)
	if err != nil {
		return nil, err
	}
	byBase := make(map[string][]string)
	seen := make(map[[2]string]bool)
	for _, set := range sets {
		if set == nil || set.Error != nil {
			return nil, ErrRetrievalUnavailable
		}
		for _, hit := range set.Results {
			if hit == nil || hit.KnowledgeID == "" || !bases[hit.KnowledgeBaseID] ||
				(len(requested) > 0 && !requested[hit.KnowledgeID]) {
				return nil, ErrRetrievalUnavailable
			}
			key := [2]string{hit.KnowledgeBaseID, hit.KnowledgeID}
			if !seen[key] {
				byBase[hit.KnowledgeBaseID] = append(byBase[hit.KnowledgeBaseID], hit.KnowledgeID)
				seen[key] = true
			}
		}
	}
	recheck := func(ctx context.Context, kb string, ids []string) (map[string]bool, error) {
		return recheckIndividually(ctx, g.authorization, kb, ids)
	}
	if batch, ok := g.authorization.(interface {
		recheckDocuments(context.Context, string, []string) (map[string]bool, error)
	}); ok {
		recheck = batch.recheckDocuments
	}
	allowed := make(map[string]map[string]bool, len(byBase))
	for kb, ids := range byBase {
		documents, err := recheck(ctx, kb, ids)
		if err != nil {
			return nil, err
		}
		allowed[kb] = documents
	}
	output := make([]*types.RetrieveResult, 0, len(sets))
	for _, set := range sets {
		copySet := *set
		copySet.Results = nil
		for _, hit := range set.Results {
			if allowed[hit.KnowledgeBaseID][hit.KnowledgeID] {
				copySet.Results = append(copySet.Results, hit)
			}
		}
		output = append(output, &copySet)
	}
	return output, nil
}

func recheckIndividually(
	ctx context.Context,
	authorization RetrievalAuthorization,
	kb string,
	ids []string,
) (map[string]bool, error) {
	result := make(map[string]bool, len(ids))
	for _, id := range ids {
		allowed, err := authorization.Check(ctx, kb, id)
		if err != nil {
			return nil, err
		}
		if allowed {
			result[id] = true
		}
	}
	return result, nil
}
